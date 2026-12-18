// Command plugincatalog builds and signs the official plugin catalog from
// packaged .dbgp artifacts.
//
// Artifact URLs point at GitHub Release assets. Each artifact gets a
// signature over its SHA-256 digest, and the catalog itself gets a detached
// <catalog>.sig containing the Ed25519 signature over the exact JSON bytes.
package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"db-g/plugin"
)

type artifactFlag map[string]string

func (a artifactFlag) String() string { return "" }

func (a artifactFlag) Set(v string) error {
	key, path, ok := strings.Cut(v, "=")
	if !ok || key == "" || path == "" {
		return fmt.Errorf("artifact must be os/arch=path")
	}
	a[key] = path
	return nil
}

func main() {
	manifestPath := flag.String("manifest", "plugins/duckdb/manifest.json", "plugin manifest.json")
	repo := flag.String("repo", "Kuangcp/DB-G", "GitHub owner/repo")
	tag := flag.String("tag", "", "release tag, e.g. v1.0.3")
	baseURL := flag.String("base-url", "", "artifact base URL (default GitHub release download URL)")
	out := flag.String("out", "dist/plugins/official/plugin-catalog.json", "catalog output path")
	keyText := flag.String("key", "", "base64 Ed25519 private key")
	keyFile := flag.String("key-file", "", "file containing the base64 Ed25519 private key")
	description := flag.String("description", "", "catalog plugin description")
	publisher := flag.String("publisher", "DB-G", "catalog plugin publisher")
	homepage := flag.String("homepage", "https://github.com/Kuangcp/DB-G", "catalog plugin homepage")
	var artifacts artifactFlag = map[string]string{}
	flag.Var(artifacts, "artifact", "os/arch=path (repeatable)")
	flag.Parse()
	if *tag == "" && *baseURL == "" {
		fmt.Fprintln(os.Stderr, "plugincatalog: -tag or -base-url is required")
		os.Exit(2)
	}
	if len(artifacts) == 0 {
		fmt.Fprintln(os.Stderr, "plugincatalog: at least one -artifact is required")
		os.Exit(2)
	}
	var key ed25519.PrivateKey
	if *keyText != "" || *keyFile != "" {
		var err error
		key, err = readKey(*keyText, *keyFile)
		if err != nil {
			fmt.Fprintln(os.Stderr, "plugincatalog:", err)
			os.Exit(1)
		}
	}
	if *baseURL == "" {
		*baseURL = fmt.Sprintf("https://github.com/%s/releases/download/%s", *repo, *tag)
	}
	m, err := readManifest(*manifestPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "plugincatalog:", err)
		os.Exit(1)
	}
	cat, err := buildCatalog(m, artifacts, *baseURL, *description, *publisher, *homepage, key)
	if err != nil {
		fmt.Fprintln(os.Stderr, "plugincatalog:", err)
		os.Exit(1)
	}
	raw, err := json.MarshalIndent(cat, "", "  ")
	if err != nil {
		fmt.Fprintln(os.Stderr, "plugincatalog:", err)
		os.Exit(1)
	}
	raw = append(raw, '\n')
	if err := os.MkdirAll(filepath.Dir(*out), 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "plugincatalog:", err)
		os.Exit(1)
	}
	if err := os.WriteFile(*out, raw, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "plugincatalog:", err)
		os.Exit(1)
	}
	if key != nil {
		sig := ed25519.Sign(key, raw)
		sigPath := *out + ".sig"
		if err := os.WriteFile(sigPath, []byte(base64.StdEncoding.EncodeToString(sig)+"\n"), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "plugincatalog:", err)
			os.Exit(1)
		}
	}
	fmt.Println(*out)
}

func readManifest(path string) (plugin.Manifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return plugin.Manifest{}, err
	}
	var m plugin.Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return plugin.Manifest{}, err
	}
	if err := m.Validate(""); err != nil {
		return plugin.Manifest{}, err
	}
	return m, nil
}

func buildCatalog(m plugin.Manifest, artifacts map[string]string, baseURL, description, publisher, homepage string, key ed25519.PrivateKey) (*plugin.Catalog, error) {
	if m.Protocol <= 0 {
		return nil, fmt.Errorf("manifest protocol must be positive")
	}
	version := plugin.CatalogVersion{
		Version:  m.Version,
		Protocol: m.Protocol,
		Engines:  m.Engines,
	}
	targets := make([]string, 0, len(artifacts))
	for target := range artifacts {
		targets = append(targets, target)
	}
	sort.Strings(targets)
	for _, target := range targets {
		path := artifacts[target]
		osName, arch, ok := strings.Cut(target, "/")
		if !ok || osName == "" || arch == "" {
			return nil, fmt.Errorf("artifact key %q must be os/arch", target)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		sum := sha256.Sum256(data)
		art := plugin.CatalogArtifact{
			OS: osName, Arch: arch,
			URL:    strings.TrimRight(baseURL, "/") + "/" + filepath.Base(path),
			SHA256: hex.EncodeToString(sum[:]),
			Size:   int64(len(data)),
		}
		if key != nil {
			art.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(key, sum[:]))
		}
		version.Artifacts = append(version.Artifacts, art)
	}
	if len(version.Artifacts) == 0 {
		return nil, fmt.Errorf("no artifacts")
	}
	cat := &plugin.Catalog{
		Version: 1,
		Plugins: []plugin.CatalogPlugin{{
			ID: m.ID, Name: m.Name, Description: description,
			Publisher: publisher, Homepage: homepage,
			Versions: []plugin.CatalogVersion{version},
		}},
	}
	if err := cat.Validate(); err != nil {
		return nil, err
	}
	return cat, nil
}

func readKey(text, path string) (ed25519.PrivateKey, error) {
	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		text = string(b)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text))
	if err != nil {
		return nil, fmt.Errorf("private key is not base64: %w", err)
	}
	switch len(raw) {
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(raw), nil
	case ed25519.PrivateKeySize:
		return ed25519.PrivateKey(raw), nil
	default:
		return nil, fmt.Errorf("private key is %d bytes, want %d or %d", len(raw), ed25519.SeedSize, ed25519.PrivateKeySize)
	}
}
