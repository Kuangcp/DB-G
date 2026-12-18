package app

import (
	"path/filepath"
	"testing"
)

func TestMCPPrefsRoundTripAndToken(t *testing.T) {
	dir := t.TempDir()
	vault, err := LoadVault(filepath.Join(dir, "connections.json"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "mcp.json")
	in := MCPPrefs{Enabled: true, Port: 18888, Allow: []string{"a", "a", "b"}, Token: "secret-token"}
	if err := SaveMCPPrefs(path, vault, in); err != nil {
		t.Fatal(err)
	}
	out, warn := LoadMCPPrefs(path, vault)
	if warn != "" {
		t.Fatal(warn)
	}
	if !out.Enabled || out.Port != 18888 || out.Token != "secret-token" {
		t.Fatalf("out = %+v", out)
	}
	if len(out.Allow) != 2 || out.Allow[0] != "a" || out.Allow[1] != "b" {
		t.Fatalf("allow = %v", out.Allow)
	}
	if out.TokenEnc == "" {
		t.Fatal("token must be encrypted on disk")
	}
}

func TestMCPPrefsDefaultsAndNormalize(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mcp.json")
	prefs, warn := LoadMCPPrefs(path, nil)
	if warn != "" || prefs.Enabled || prefs.Port != DefaultMCPPort {
		t.Fatalf("prefs = %+v warn=%q", prefs, warn)
	}
	if got := NormalizeMCPPrefs(MCPPrefs{Port: 1}); got.Port != DefaultMCPPort {
		t.Fatalf("port = %d", got.Port)
	}
}
