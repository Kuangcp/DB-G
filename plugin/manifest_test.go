package plugin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"db-g/engine"
)

func validManifest(id, version string) Manifest {
	return Manifest{
		ManifestVersion: ManifestVersion,
		ID:              id,
		Name:            "Test " + id,
		Version:         version,
		Protocol:        1,
		Entrypoint:      "bin/plugin",
		Target:          Target{OS: runtime.GOOS, Arch: runtime.GOARCH},
		Kinds: []KindSpec{{
			Kind:        id,
			Label:       "Test",
			Order:       900,
			Quote:       "double",
			LocalFile:   true,
			ObjectTypes: []string{"table", "view", "sequence"},
			Caps:        []string{"fetch-more", "server-info"},
		}},
	}
}

func writePlugin(t *testing.T, root, id, version string, m Manifest) string {
	t.Helper()
	dir := filepath.Join(root, id, version)
	entry := filepath.Join(dir, m.Entrypoint)
	if err := os.MkdirAll(filepath.Dir(entry), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entry, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestManifestValidateAndMeta(t *testing.T) {
	root := t.TempDir()
	m := validManifest("testkind", "1.2.3")
	dir := writePlugin(t, root, m.ID, m.Version, m)
	got := m
	got.Dir = dir
	if err := got.Validate(dir); err != nil {
		t.Fatal(err)
	}
	meta, err := got.Kinds[0].Meta()
	if err != nil {
		t.Fatal(err)
	}
	if meta.Kind != "testkind" || meta.Label != "Test" || !meta.LocalFile {
		t.Fatalf("meta = %+v", meta)
	}
	if len(meta.ObjectTypes) != 3 || meta.ObjectTypes[2].Kind != engine.ObjectSequence {
		t.Fatalf("object types = %+v", meta.ObjectTypes)
	}
	if meta.QuoteIdent("a\"b") != `"a""b"` {
		t.Fatalf("quote = %q", meta.QuoteIdent("a\"b"))
	}
	caps, serverInfo, stream, err := got.Kinds[0].Capabilities()
	if err != nil {
		t.Fatal(err)
	}
	if caps != engine.CapFetchMore || !serverInfo || stream {
		t.Fatalf("caps = %v serverInfo=%v stream=%v", caps, serverInfo, stream)
	}
}

func TestManifestRejectsUnsupportedAndUnsafe(t *testing.T) {
	m := validManifest("k", "1.0.0")
	m.Entrypoint = "../escape"
	if err := m.Validate(m.Dir); err == nil {
		t.Fatal("escaping entrypoint must fail")
	}

	m = validManifest("k", "1.0.0")
	m.Kinds[0].Caps = []string{"objects"}
	if err := m.Validate(""); err == nil {
		t.Fatal("unimplemented capability must fail")
	}

	m = validManifest("k", "1.0.0")
	m.Kinds[0].Profile = "bogus"
	if err := m.Validate(""); err == nil {
		t.Fatal("unknown profile must fail")
	}

	m = validManifest("k", "1.0.0")
	m.Kinds[0].Profile = "relational"
	m.Kinds[0].Caps = []string{"objects", "columns", "indexes", "explain"}
	if err := m.Validate(""); err == nil || !strings.Contains(err.Error(), "explain") {
		t.Fatalf("explain without explain profile must fail: %v", err)
	}

	m = validManifest("k", "1.0.0")
	m.Kinds[0].Profile = "relational-explain-stream-tx"
	m.Kinds[0].Caps = []string{"editable-result"}
	if err := m.Validate(""); err != nil {
		t.Fatalf("tx profile must accept editable-result: %v", err)
	}

	m = validManifest("k", "1.0.0")
	m.Kinds[0].Profile = "relational-explain-stream"
	m.Kinds[0].Caps = []string{"editable-result"}
	if err := m.Validate(""); err == nil {
		t.Fatal("editable-result without tx profile must fail")
	}

	m = validManifest("k", "1.0.0")
	m.Kinds[0].Caps = []string{"bogus"}
	if err := m.Validate(""); err == nil {
		t.Fatal("unknown capability must fail")
	}

	m = validManifest("k", "1.0.0")
	m.Protocol = 2
	if err := m.Validate(""); err == nil {
		t.Fatal("protocol mismatch must fail")
	}
}

func TestManifestEntrypointSymlinkRejected(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink setup is not portable on Windows")
	}
	root := t.TempDir()
	m := validManifest("k", "1.0.0")
	dir := filepath.Join(root, m.ID, m.Version)
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "real")
	if err := os.WriteFile(target, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "bin", "plugin")); err != nil {
		t.Skipf("symlink: %v", err)
	}
	m.Dir = dir
	if err := m.Validate(dir); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("err = %v", err)
	}
}

func TestStoreSelectsVersion(t *testing.T) {
	root := t.TempDir()
	writePlugin(t, root, "p1", "1.0.0", validManifest("p1", "1.0.0"))
	writePlugin(t, root, "p1", "1.10.0", validManifest("p1", "1.10.0"))
	if err := os.WriteFile(filepath.Join(root, "p1", "active.json"), []byte(`{"version":"1.0.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	list, warnings := NewStore(root).Load()
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if len(list) != 1 || list[0].Version != "1.0.0" {
		t.Fatalf("active version = %+v", list)
	}
	if err := os.Remove(filepath.Join(root, "p1", "active.json")); err != nil {
		t.Fatal(err)
	}
	list, warnings = NewStore(root).Load()
	if len(warnings) != 0 || len(list) != 1 || list[0].Version != "1.10.0" {
		t.Fatalf("highest version = %+v, warnings=%v", list, warnings)
	}
}

func TestStoreSkipsBrokenPlugin(t *testing.T) {
	root := t.TempDir()
	writePlugin(t, root, "good", "1.0.0", validManifest("good", "1.0.0"))
	bad := filepath.Join(root, "bad", "1.0.0")
	if err := os.MkdirAll(bad, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bad, "manifest.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	list, warnings := NewStore(root).Load()
	if len(list) != 1 || list[0].ID != "good" {
		t.Fatalf("list = %+v", list)
	}
	if len(warnings) != 1 {
		t.Fatalf("warnings = %v", warnings)
	}
}

func TestManifestCoreVersion(t *testing.T) {
	m := validManifest("k", "1.0.0")
	m.Engines.DBG = ">=1.2.0"
	if err := m.CheckCoreVersion("1.1.9"); err == nil {
		t.Fatal("old core must fail")
	}
	if err := m.CheckCoreVersion("1.2.0"); err != nil {
		t.Fatal(err)
	}
	if err := m.CheckCoreVersion("dev"); err != nil {
		t.Fatalf("dev build must skip version gate: %v", err)
	}
	if err := m.CheckCoreVersion("dev-abc123"); err != nil {
		t.Fatalf("dev-revision build must skip version gate: %v", err)
	}
	m.Engines.DBG = "^1.2"
	if err := m.CheckCoreVersion("1.3.0"); err == nil {
		t.Fatal("unsupported range syntax must fail")
	}
}
