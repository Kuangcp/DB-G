package plugin

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// InstallOptions 控制本地/下载包安装的校验强度。
type InstallOptions struct {
	// AllowUnsigned 允许没有 checksums.json 的本地开发包；官方下载始终要求校验和。
	AllowUnsigned bool
	// MaxBytes 是解压后总大小上限；0 用默认 512 MiB。
	MaxBytes int64
}

const (
	defaultPackageMaxBytes = 512 << 20
	maxPackageEntries      = 10000
	maxManifestBytes       = 1 << 20
)

// ErrPluginExists 表示同 id/version 已安装；升级应使用新版本号。
var ErrPluginExists = errors.New("plugin: version already installed")

// Installer 把 .dbgp ZIP 安装到 <root>/<id>/<version>/ 并切换 active.json。
type Installer struct {
	Root string
}

// NewInstaller 返回安装在 root 下的安装器；root 不存在时自动创建。
func NewInstaller(root string) *Installer { return &Installer{Root: root} }

// InstallFile 安装一个本地 .dbgp 文件。
func (i *Installer) InstallFile(file string, opts InstallOptions) (Manifest, error) {
	f, err := os.Open(file)
	if err != nil {
		return Manifest{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return Manifest{}, err
	}
	zr, err := zip.NewReader(f, info.Size())
	if err != nil {
		return Manifest{}, fmt.Errorf("plugin: invalid package: %w", err)
	}
	return i.installZip(zr, opts)
}

func (i *Installer) installZip(zr *zip.Reader, opts InstallOptions) (Manifest, error) {
	maxBytes := opts.MaxBytes
	if maxBytes <= 0 {
		maxBytes = defaultPackageMaxBytes
	}
	if len(zr.File) > maxPackageEntries {
		return Manifest{}, fmt.Errorf("plugin: package has too many entries (%d)", len(zr.File))
	}
	if err := os.MkdirAll(i.Root, 0o700); err != nil {
		return Manifest{}, err
	}

	manifest, err := readPackageManifest(zr)
	if err != nil {
		return Manifest{}, err
	}
	if err := validatePackageID(manifest.ID); err != nil {
		return Manifest{}, err
	}
	if err := validatePackageID(manifest.Version); err != nil {
		return Manifest{}, err
	}
	dest := filepath.Join(i.Root, manifest.ID, manifest.Version)
	if _, err := os.Stat(dest); err == nil {
		return Manifest{}, fmt.Errorf("%w: %s@%s", ErrPluginExists, manifest.ID, manifest.Version)
	}

	temp, err := os.MkdirTemp(i.Root, ".install-*")
	if err != nil {
		return Manifest{}, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(temp)
		}
	}()

	var total int64
	seen := map[string]bool{}
	for _, f := range zr.File {
		name, err := safeArchiveName(f.Name)
		if err != nil {
			return Manifest{}, err
		}
		if name == "" || strings.HasSuffix(f.Name, "/") || f.FileInfo().IsDir() {
			continue
		}
		if seen[name] {
			return Manifest{}, fmt.Errorf("plugin: duplicate entry %q", name)
		}
		seen[name] = true
		if f.FileInfo().Mode()&os.ModeSymlink != 0 {
			return Manifest{}, fmt.Errorf("plugin: symlink entry %q", name)
		}
		total += int64(f.UncompressedSize64)
		if total > maxBytes {
			return Manifest{}, fmt.Errorf("plugin: package exceeds %d bytes", maxBytes)
		}
		target := filepath.Join(temp, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return Manifest{}, err
		}
		rc, err := f.Open()
		if err != nil {
			return Manifest{}, err
		}
		mode := f.Mode().Perm()
		if mode == 0 {
			mode = 0o644
		}
		w, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			_ = rc.Close()
			return Manifest{}, err
		}
		_, copyErr := io.Copy(w, io.LimitReader(rc, int64(f.UncompressedSize64)+1))
		closeErr := w.Close()
		_ = rc.Close()
		if copyErr != nil {
			return Manifest{}, copyErr
		}
		if closeErr != nil {
			return Manifest{}, closeErr
		}
	}

	if err := verifyPackageChecksums(temp, seen, opts.AllowUnsigned); err != nil {
		return Manifest{}, err
	}
	manifest.Dir = temp
	if err := manifest.Validate(temp); err != nil {
		return Manifest{}, fmt.Errorf("plugin: manifest: %w", err)
	}
	entry := filepath.Join(temp, filepath.FromSlash(manifest.Entrypoint))
	if err := os.Chmod(entry, 0o755); err != nil {
		return Manifest{}, err
	}

	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return Manifest{}, err
	}
	if err := os.Rename(temp, dest); err != nil {
		return Manifest{}, err
	}
	manifest.Dir = dest
	if err := writeActive(i.Root, manifest.ID, manifest.Version); err != nil {
		_ = os.RemoveAll(dest)
		return Manifest{}, err
	}
	ok = true
	return manifest, nil
}

func readPackageManifest(zr *zip.Reader) (Manifest, error) {
	for _, f := range zr.File {
		name, err := safeArchiveName(f.Name)
		if err != nil {
			return Manifest{}, err
		}
		if name != "manifest.json" {
			continue
		}
		if f.UncompressedSize64 > maxManifestBytes {
			return Manifest{}, errors.New("plugin: manifest too large")
		}
		rc, err := f.Open()
		if err != nil {
			return Manifest{}, err
		}
		data, err := io.ReadAll(io.LimitReader(rc, maxManifestBytes+1))
		_ = rc.Close()
		if err != nil {
			return Manifest{}, err
		}
		if len(data) > maxManifestBytes {
			return Manifest{}, errors.New("plugin: manifest too large")
		}
		var m Manifest
		if err := json.Unmarshal(data, &m); err != nil {
			return Manifest{}, fmt.Errorf("plugin: manifest: %w", err)
		}
		if err := m.Validate(""); err != nil {
			return Manifest{}, fmt.Errorf("plugin: manifest: %w", err)
		}
		return m, nil
	}
	return Manifest{}, errors.New("plugin: package has no manifest.json")
}

func verifyPackageChecksums(dir string, entries map[string]bool, allowUnsigned bool) error {
	data, err := os.ReadFile(filepath.Join(dir, "checksums.json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && allowUnsigned {
			return nil
		}
		if errors.Is(err, os.ErrNotExist) {
			return errors.New("plugin: package has no checksums.json")
		}
		return err
	}
	var sums map[string]string
	if err := json.Unmarshal(data, &sums); err != nil {
		return fmt.Errorf("plugin: checksums.json: %w", err)
	}
	if len(sums) == 0 {
		return errors.New("plugin: checksums.json is empty")
	}
	for name, want := range sums {
		name, err := safeArchiveName(name)
		if err != nil {
			return err
		}
		if name == "" {
			return errors.New("plugin: invalid checksum path")
		}
		if len(want) != 64 {
			return fmt.Errorf("plugin: invalid sha256 for %q", name)
		}
		if !entries[name] {
			return fmt.Errorf("plugin: checksum for missing file %q", name)
		}
		got, err := hashFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			return err
		}
		if !strings.EqualFold(got, want) {
			return fmt.Errorf("plugin: checksum mismatch for %q", name)
		}
	}
	for name := range entries {
		if name == "checksums.json" || name == "signature.json" {
			continue
		}
		if _, ok := sums[name]; !ok {
			return fmt.Errorf("plugin: unchecksummed file %q", name)
		}
	}
	return nil
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func writeActive(root, id, version string) error {
	dir := filepath.Join(root, id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(activeFile{Version: version})
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, "active.json.tmp")
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "active.json"))
}

func safeArchiveName(name string) (string, error) {
	name = strings.ReplaceAll(name, "\\", "/")
	if name == "" || name == "." {
		return "", nil
	}
	if strings.HasPrefix(name, "/") {
		return "", fmt.Errorf("plugin: absolute path %q", name)
	}
	if len(name) >= 2 && name[1] == ':' {
		return "", fmt.Errorf("plugin: drive path %q", name)
	}
	for _, seg := range strings.Split(name, "/") {
		if seg == ".." {
			return "", fmt.Errorf("plugin: path escapes package %q", name)
		}
	}
	clean := path.Clean(name)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("plugin: path escapes package %q", name)
	}
	return clean, nil
}

func validatePackageID(id string) error {
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, `/\`) {
		return fmt.Errorf("plugin: invalid path component %q", id)
	}
	return nil
}

// SetActive 切换已安装版本为 active，不下载也不改版本目录。
func (i *Installer) SetActive(id, version string) (Manifest, error) {
	if err := validatePackageID(id); err != nil {
		return Manifest{}, err
	}
	if err := validatePackageID(version); err != nil {
		return Manifest{}, err
	}
	manifest, err := loadVersionManifest(filepath.Join(i.Root, id), id, version)
	if err != nil {
		return Manifest{}, err
	}
	if err := writeActive(i.Root, id, version); err != nil {
		return Manifest{}, err
	}
	return *manifest, nil
}

// Uninstall 删除一个插件的全部版本；返回是否真的删除了目录。
func (i *Installer) Uninstall(id string) (bool, error) {
	if err := validatePackageID(id); err != nil {
		return false, err
	}
	dir := filepath.Join(i.Root, id)
	if _, err := os.Stat(dir); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if err := os.RemoveAll(dir); err != nil {
		return false, err
	}
	return true, nil
}
