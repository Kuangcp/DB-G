package plugin

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Catalog 是插件目录 v1。目录本身可附带 URL+".sig" 的 Ed25519 签名。
type Catalog struct {
	Version   int             `json:"version"`
	Generated string          `json:"generated,omitempty"`
	Plugins   []CatalogPlugin `json:"plugins"`
}

// CatalogPlugin 是目录里的一个插件，含多个版本。
type CatalogPlugin struct {
	ID          string           `json:"id"`
	Name        string           `json:"name"`
	Description string           `json:"description,omitempty"`
	Publisher   string           `json:"publisher,omitempty"`
	Homepage    string           `json:"homepage,omitempty"`
	Versions    []CatalogVersion `json:"versions"`
}

// CatalogVersion 是目录里的一个插件版本。
type CatalogVersion struct {
	Version   string            `json:"version"`
	Protocol  int               `json:"protocol"`
	Engines   Engines           `json:"engines,omitempty"`
	Artifacts []CatalogArtifact `json:"artifacts"`
}

// CatalogArtifact 是某平台的 .dbgp 文件。
type CatalogArtifact struct {
	OS        string `json:"os"`
	Arch      string `json:"arch"`
	URL       string `json:"url"`
	SHA256    string `json:"sha256"`
	Size      int64  `json:"size"`
	Signature string `json:"signature,omitempty"` // base64 Ed25519(sha256(artifact))
}

// Validate 检查目录结构；下载前调用。
func (c *Catalog) Validate() error {
	if c.Version != 1 {
		return fmt.Errorf("plugin: unsupported catalog version %d", c.Version)
	}
	seen := map[string]bool{}
	for _, p := range c.Plugins {
		if p.ID == "" || p.Name == "" {
			return errors.New("plugin: catalog entry needs id and name")
		}
		if seen[p.ID] {
			return fmt.Errorf("plugin: duplicate catalog plugin %q", p.ID)
		}
		seen[p.ID] = true
		if len(p.Versions) == 0 {
			return fmt.Errorf("plugin: %s has no versions", p.ID)
		}
		for _, v := range p.Versions {
			if v.Version == "" || v.Protocol <= 0 || len(v.Artifacts) == 0 {
				return fmt.Errorf("plugin: %s has invalid version", p.ID)
			}
			for _, a := range v.Artifacts {
				if a.OS == "" || a.Arch == "" || a.URL == "" {
					return fmt.Errorf("plugin: %s %s has incomplete artifact", p.ID, v.Version)
				}
				if len(a.SHA256) != 64 {
					return fmt.Errorf("plugin: %s %s has invalid sha256", p.ID, v.Version)
				}
				if _, err := hex.DecodeString(a.SHA256); err != nil {
					return fmt.Errorf("plugin: %s %s has invalid sha256", p.ID, v.Version)
				}
				u, err := url.Parse(a.URL)
				if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
					return fmt.Errorf("plugin: %s %s has invalid artifact URL", p.ID, v.Version)
				}
			}
		}
	}
	return nil
}

// Pick 选择某插件在当前平台上的最高兼容版本。
func (c *Catalog) Pick(id, goos, goarch string) (CatalogPlugin, CatalogVersion, CatalogArtifact, bool) {
	for _, p := range c.Plugins {
		if p.ID != id {
			continue
		}
		best := -1
		for i := range p.Versions {
			v := p.Versions[i]
			if _, ok := pickArtifact(v, goos, goarch); !ok {
				continue
			}
			if best < 0 || compareVersion(v.Version, p.Versions[best].Version) > 0 {
				best = i
			}
		}
		if best < 0 {
			return CatalogPlugin{}, CatalogVersion{}, CatalogArtifact{}, false
		}
		art, _ := pickArtifact(p.Versions[best], goos, goarch)
		return p, p.Versions[best], art, true
	}
	return CatalogPlugin{}, CatalogVersion{}, CatalogArtifact{}, false
}

// PickVersion 选择指定版本与平台。
func (c *Catalog) PickVersion(id, version, goos, goarch string) (CatalogPlugin, CatalogVersion, CatalogArtifact, bool) {
	for _, p := range c.Plugins {
		if p.ID != id {
			continue
		}
		for _, v := range p.Versions {
			if v.Version != version {
				continue
			}
			if art, ok := pickArtifact(v, goos, goarch); ok {
				return p, v, art, true
			}
		}
	}
	return CatalogPlugin{}, CatalogVersion{}, CatalogArtifact{}, false
}

func pickArtifact(v CatalogVersion, goos, goarch string) (CatalogArtifact, bool) {
	for _, a := range v.Artifacts {
		if a.OS != goos {
			continue
		}
		if a.Arch == goarch || a.Arch == "universal" {
			return a, true
		}
	}
	return CatalogArtifact{}, false
}

// CatalogClient 拉取目录并下载/校验插件包。
type CatalogClient struct {
	URL              string
	HTTPClient       *http.Client
	TrustedKeys      []ed25519.PublicKey
	AllowHTTP        bool // 仅测试/开发；默认只接受 https
	MaxCatalogBytes  int64
	MaxArtifactBytes int64
}

// NewCatalogClient 返回目录客户端；url 为空时 Fetch 报错。
func NewCatalogClient(rawURL string) *CatalogClient {
	return &CatalogClient{URL: strings.TrimSpace(rawURL)}
}

func (c *CatalogClient) client() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: 60 * time.Second}
}

func (c *CatalogClient) checkURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if u.Scheme == "https" {
		return nil
	}
	if u.Scheme == "http" && c.AllowHTTP {
		return nil
	}
	return fmt.Errorf("plugin: catalog URL must be https: %s", raw)
}

// Fetch 下载并校验目录；有受信公钥时要求 URL+".sig" 的 Ed25519 签名。
func (c *CatalogClient) Fetch(ctx context.Context) (*Catalog, error) {
	if c.URL == "" {
		return nil, errors.New("plugin: catalog URL is empty")
	}
	if err := c.checkURL(c.URL); err != nil {
		return nil, err
	}
	raw, err := c.get(ctx, c.URL, c.maxCatalog())
	if err != nil {
		return nil, err
	}
	if len(c.TrustedKeys) > 0 {
		sig, err := c.get(ctx, c.URL+".sig", 4096)
		if err != nil {
			return nil, fmt.Errorf("plugin: catalog signature: %w", err)
		}
		if err := verifySignature(raw, sig, c.TrustedKeys); err != nil {
			return nil, fmt.Errorf("plugin: catalog signature: %w", err)
		}
	}
	var cat Catalog
	if err := json.Unmarshal(raw, &cat); err != nil {
		return nil, fmt.Errorf("plugin: catalog: %w", err)
	}
	if err := cat.Validate(); err != nil {
		return nil, err
	}
	if len(c.TrustedKeys) > 0 {
		for _, p := range cat.Plugins {
			for _, v := range p.Versions {
				for _, art := range v.Artifacts {
					if art.Signature == "" {
						return nil, fmt.Errorf("plugin: catalog artifact %s %s %s/%s has no signature", p.ID, v.Version, art.OS, art.Arch)
					}
				}
			}
		}
	}
	return &cat, nil
}

// Download 下载 artifact 到 dir 下的临时文件，校验大小/哈希/可选签名。
func (c *CatalogClient) Download(ctx context.Context, art CatalogArtifact, dir string) (string, error) {
	return c.DownloadWithProgress(ctx, art, dir, nil)
}

// DownloadWithProgress 与 Download 相同，另外按约 256 KiB 上报下载字节数。
func (c *CatalogClient) DownloadWithProgress(ctx context.Context, art CatalogArtifact, dir string, progress func(downloaded, total int64)) (string, error) {
	if err := c.checkURL(art.URL); err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	max := c.MaxArtifactBytes
	if max <= 0 {
		max = defaultPackageMaxBytes
	}
	if art.Size > max {
		return "", fmt.Errorf("plugin: artifact is larger than %d bytes", max)
	}
	f, err := os.CreateTemp(dir, "dbgp-*.tmp")
	if err != nil {
		return "", err
	}
	name := f.Name()
	ok := false
	defer func() {
		_ = f.Close()
		if !ok {
			_ = os.Remove(name)
		}
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, art.URL, nil)
	if err != nil {
		return "", err
	}
	resp, err := c.client().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("plugin: download %s: HTTP %s", art.URL, resp.Status)
	}
	limit := max
	if art.Size > 0 && art.Size < limit {
		limit = art.Size
	}
	h := sha256.New()
	total := art.Size
	if total <= 0 && resp.ContentLength > 0 {
		total = resp.ContentLength
	}
	pr := &progressReader{r: io.LimitReader(resp.Body, limit+1), total: total, fn: progress}
	if progress != nil {
		progress(0, total)
	}
	n, err := io.Copy(io.MultiWriter(f, h), pr)
	if err != nil {
		return "", err
	}
	if progress != nil {
		progress(n, total)
	}
	if n > limit {
		return "", errors.New("plugin: artifact exceeds declared/maximum size")
	}
	if art.Size > 0 && n != art.Size {
		return "", fmt.Errorf("plugin: artifact size %d, declared %d", n, art.Size)
	}
	got := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(got, art.SHA256) {
		return "", errors.New("plugin: artifact sha256 mismatch")
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	if len(c.TrustedKeys) > 0 {
		if art.Signature == "" {
			return "", errors.New("plugin: artifact has no signature")
		}
		digest, err := hex.DecodeString(got)
		if err != nil {
			return "", err
		}
		if err := verifySignature(digest, []byte(art.Signature), c.TrustedKeys); err != nil {
			return "", fmt.Errorf("plugin: artifact signature: %w", err)
		}
	}
	ok = true
	return name, nil
}

type progressReader struct {
	r     io.Reader
	done  int64
	total int64
	last  int64
	fn    func(downloaded, total int64)
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.done += int64(n)
	if p.fn != nil && (p.done-p.last >= 256<<10 || err == io.EOF) {
		p.last = p.done
		p.fn(p.done, p.total)
	}
	return n, err
}

func (c *CatalogClient) maxCatalog() int64 {
	if c.MaxCatalogBytes > 0 {
		return c.MaxCatalogBytes
	}
	return 4 << 20
}

func (c *CatalogClient) get(ctx context.Context, rawURL string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: HTTP %s", rawURL, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("GET %s: response exceeds %d bytes", rawURL, limit)
	}
	return data, nil
}

func verifySignature(data, sig []byte, keys []ed25519.PublicKey) error {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sig)))
	if err != nil {
		return fmt.Errorf("base64: %w", err)
	}
	for _, key := range keys {
		if len(key) == ed25519.PublicKeySize && ed25519.Verify(key, data, raw) {
			return nil
		}
	}
	return errors.New("signature does not match any trusted key")
}

// ParseTrustedKeys 解析逗号/空白分隔的 base64 Ed25519 公钥。
func ParseTrustedKeys(raw string) ([]ed25519.PublicKey, error) {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
	out := make([]ed25519.PublicKey, 0, len(fields))
	for _, f := range fields {
		b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(f))
		if err != nil {
			return nil, err
		}
		if len(b) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("plugin: public key must be %d bytes", ed25519.PublicKeySize)
		}
		out = append(out, ed25519.PublicKey(b))
	}
	return out, nil
}
