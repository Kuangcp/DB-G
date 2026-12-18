package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"db-g/plugin"
)

func TestBuildCatalogSignsArtifacts(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "duckdb-1.0.2-linux-amd64.dbgp")
	data := []byte("plugin package")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	m := plugin.Manifest{
		ManifestVersion: 2, ID: "io.db-g.duckdb", Name: "DuckDB", Description: "DuckDB analytical database", Version: "1.0.2",
		Protocol: 2, Entrypoint: "bin/plugin",
		Kinds: []plugin.KindSpec{{Kind: "duckdb", Label: "DuckDB"}},
	}
	cat, err := buildCatalog([]pluginInput{{Manifest: m, Artifacts: map[string]string{"linux/amd64": path}}}, "https://example.test/releases/download/v1.0.0", "DB-G", "", priv)
	if err != nil {
		t.Fatal(err)
	}
	if err := cat.Validate(); err != nil {
		t.Fatal(err)
	}
	art := cat.Plugins[0].Versions[0].Artifacts[0]
	if art.URL != "https://example.test/releases/download/v1.0.0/"+filepath.Base(path) {
		t.Fatalf("url = %q", art.URL)
	}
	if art.Size != int64(len(data)) || art.SHA256 == "" || art.Signature == "" {
		t.Fatalf("artifact = %+v", art)
	}
	if cat.Plugins[0].Description != m.Description {
		t.Fatalf("description = %q", cat.Plugins[0].Description)
	}
	sum := sha256.Sum256(data)
	sig, err := base64.StdEncoding.DecodeString(art.Signature)
	if err != nil {
		t.Fatal(err)
	}
	if !ed25519.Verify(pub, sum[:], sig) {
		t.Fatal("artifact signature does not verify")
	}
}

func TestBuildCatalogIncludesAllPlugins(t *testing.T) {
	dir := t.TempDir()
	pluginsDir := filepath.Join(dir, "plugins")
	artifactsDir := filepath.Join(dir, "artifacts")
	if err := os.MkdirAll(pluginsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(artifactsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	specs := []struct {
		dir, id, name, version, description string
	}{
		{"duckdb", "io.db-g.duckdb", "DuckDB", "1.1.0", "DuckDB analytical database"},
		{"etcd", "io.db-g.etcd", "etcd", "1.2.0", "etcd browser"},
	}
	for _, spec := range specs {
		pdir := filepath.Join(pluginsDir, spec.dir)
		if err := os.MkdirAll(pdir, 0o755); err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(plugin.Manifest{
			ManifestVersion: 2, ID: spec.id, Name: spec.name, Description: spec.description,
			Version: spec.version, Protocol: 2, Entrypoint: "bin/plugin",
			Kinds: []plugin.KindSpec{{Kind: spec.dir, Label: spec.name}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pdir, "manifest.json"), raw, 0o644); err != nil {
			t.Fatal(err)
		}
		for _, target := range []string{"linux-amd64", "windows-amd64", "darwin-amd64", "darwin-arm64"} {
			name := spec.dir + "-" + spec.version + "-" + target + ".dbgp"
			if err := os.WriteFile(filepath.Join(artifactsDir, name), []byte(name), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	inputs, err := collectPlugins(pluginsDir, artifactsDir, splitTargets("linux/amd64,windows/amd64,darwin/amd64,darwin/arm64"))
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) != len(specs) {
		t.Fatalf("collected %d plugins, want %d", len(inputs), len(specs))
	}
	cat, err := buildCatalog(inputs, "https://example.test/releases/download/v1.1.0", "DB-G", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := cat.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(cat.Plugins) != len(specs) {
		t.Fatalf("catalog has %d plugins, want %d", len(cat.Plugins), len(specs))
	}
	for i, spec := range specs {
		p := cat.Plugins[i]
		if p.ID != spec.id || p.Name != spec.name || p.Description != spec.description {
			t.Fatalf("plugin[%d] = %+v", i, p)
		}
		if got := len(p.Versions[0].Artifacts); got != 4 {
			t.Fatalf("%s artifacts = %d, want 4", p.ID, got)
		}
	}
	missing := filepath.Join(artifactsDir, "etcd-1.2.0-darwin-arm64.dbgp")
	if err := os.Remove(missing); err != nil {
		t.Fatal(err)
	}
	if _, err := collectPlugins(pluginsDir, artifactsDir, splitTargets("linux/amd64,windows/amd64,darwin/amd64,darwin/arm64")); err == nil {
		t.Fatal("collectPlugins must reject a plugin missing a required target")
	}
}
