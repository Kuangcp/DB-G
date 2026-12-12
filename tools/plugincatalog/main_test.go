package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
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
		ManifestVersion: 1, ID: "io.db-g.duckdb", Name: "DuckDB", Version: "1.0.2",
		Protocol: 1, Entrypoint: "bin/plugin",
		Kinds: []plugin.KindSpec{{Kind: "duckdb", Label: "DuckDB"}},
	}
	cat, err := buildCatalog(m, map[string]string{"linux/amd64": path}, "https://example.test/releases/download/v1.0.0", "", "DB-G", "", priv)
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
	sum := sha256.Sum256(data)
	sig, err := base64.StdEncoding.DecodeString(art.Signature)
	if err != nil {
		t.Fatal(err)
	}
	if !ed25519.Verify(pub, sum[:], sig) {
		t.Fatal("artifact signature does not verify")
	}
}
