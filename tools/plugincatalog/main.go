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

type pluginInput struct {
	Manifest  plugin.Manifest
	Artifacts map[string]string // os/arch -> .dbgp path
}

func main() {
	pluginsDir := flag.String("plugins", "plugins", "directory of <plugin>/manifest.json")
	artifactsDir := flag.String("artifacts", "dist/plugins", "directory of <plugin>-<version>-<os>-<arch>.dbgp packages")
	requiredTargets := flag.String("targets", "linux/amd64,windows/amd64,darwin/amd64,darwin/arm64", "comma-separated targets every plugin must provide")
	repo := flag.String("repo", "Kuangcp/DB-G", "GitHub owner/repo")
	tag := flag.String("tag", "", "release tag, e.g. v1.0.3")
	baseURL := flag.String("base-url", "", "artifact base URL (default GitHub release download URL)")
	out := flag.String("out", "dist/plugins/official/plugin-catalog.json", "catalog output path")
	keyText := flag.String("key", "", "base64 Ed25519 private key")
	keyFile := flag.String("key-file", "", "file containing the base64 Ed25519 private key")
	publisher := flag.String("publisher", "DB-G", "catalog plugin publisher")
	homepage := flag.String("homepage", "https://github.com/Kuangcp/DB-G", "catalog plugin homepage")
	flag.Parse()
	if *tag == "" && *baseURL == "" {
		fmt.Fprintln(os.Stderr, "plugincatalog: -tag or -base-url is required")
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
	inputs, err := collectPlugins(*pluginsDir, *artifactsDir, splitTargets(*requiredTargets))
	if err != nil {
		fmt.Fprintln(os.Stderr, "plugincatalog:", err)
		os.Exit(1)
	}
	cat, err := buildCatalog(inputs, *baseURL, *publisher, *homepage, key)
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

func collectPlugins(pluginsDir, artifactsDir string, required []string) ([]pluginInput, error) {
	entries, err := os.ReadDir(pluginsDir)
	if err != nil {
		return nil, err
	}
	artifactEntries, err := os.ReadDir(artifactsDir)
	if err != nil {
		return nil, err
	}
	var artifactNames []string
	for _, e := range artifactEntries {
		if !e.IsDir() {
			artifactNames = append(artifactNames, e.Name())
		}
	}
	var out []pluginInput
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(pluginsDir, e.Name())
		manifestPath := filepath.Join(dir, "manifest.json")
		m, err := readManifest(manifestPath)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", manifestPath, err)
		}
		prefix := e.Name() + "-" + m.Version + "-"
		artifacts := map[string]string{}
		for _, name := range artifactNames {
			if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ".dbgp") {
				continue
			}
			target := strings.TrimSuffix(strings.TrimPrefix(name, prefix), ".dbgp")
			osName, arch, ok := strings.Cut(target, "-")
			if !ok || osName == "" || arch == "" || strings.Contains(arch, "-") {
				return nil, fmt.Errorf("artifact %s: malformed target %q", name, target)
			}
			key := osName + "/" + arch
			if _, dup := artifacts[key]; dup {
				return nil, fmt.Errorf("plugin %s: duplicate artifact for %s", m.ID, key)
			}
			artifacts[key] = filepath.Join(artifactsDir, name)
		}
		if len(artifacts) == 0 {
			return nil, fmt.Errorf("plugin %s: no .dbgp artifacts matching %s* in %s", m.ID, prefix, artifactsDir)
		}
		for _, target := range required {
			if _, ok := artifacts[target]; !ok {
				expected := prefix + strings.ReplaceAll(target, "/", "-") + ".dbgp"
				return nil, fmt.Errorf("plugin %s %s: missing artifact for %s (expected %s)", m.ID, m.Version, target, expected)
			}
		}
		out = append(out, pluginInput{Manifest: m, Artifacts: artifacts})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no plugins found in %s", pluginsDir)
	}
	return out, nil
}

func splitTargets(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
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

func buildCatalog(inputs []pluginInput, baseURL, publisher, homepage string, key ed25519.PrivateKey) (*plugin.Catalog, error) {
	cat := &plugin.Catalog{Version: 1}
	for _, in := range inputs {
		m := in.Manifest
		if m.Protocol <= 0 {
			return nil, fmt.Errorf("plugin %s: manifest protocol must be positive", m.ID)
		}
		version := plugin.CatalogVersion{
			Version:  m.Version,
			Protocol: m.Protocol,
			Engines:  m.Engines,
		}
		targets := make([]string, 0, len(in.Artifacts))
		for target := range in.Artifacts {
			targets = append(targets, target)
		}
		sort.Strings(targets)
		for _, target := range targets {
			path := in.Artifacts[target]
			osName, arch, ok := strings.Cut(target, "/")
			if !ok || osName == "" || arch == "" {
				return nil, fmt.Errorf("plugin %s: artifact key %q must be os/arch", m.ID, target)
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
			return nil, fmt.Errorf("plugin %s: no artifacts", m.ID)
		}
		cat.Plugins = append(cat.Plugins, plugin.CatalogPlugin{
			ID: m.ID, Name: m.Name, Description: m.Description,
			Publisher: publisher, Homepage: homepage,
			Versions: []plugin.CatalogVersion{version},
		})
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
