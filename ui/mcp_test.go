package ui

import (
	"path/filepath"
	"testing"

	"db-g/app"
	"db-g/locales"
	mcpserver "db-g/mcp"
)

func TestMCPSettingsLifecycle(t *testing.T) {
	a := newConsoleRoot(t)
	dir := t.TempDir()
	a.history = app.OpenHistory(filepath.Join(dir, "history"))
	vault, err := app.LoadVault(a.store.Path())
	if err != nil {
		t.Fatal(err)
	}
	a.ai.Vault = vault
	a.mcp.PrefsPath = filepath.Join(dir, "mcp.json")
	a.mcp.Prefs = app.DefaultMCPPrefs()
	a.mcp.Prefs.Token = "test-token"
	a.mcp.Prefs.Port = 0
	a.mcp.Manager = mcpserver.NewManager(a.store, a.history, "test")
	t.Cleanup(a.mcp.Manager.Close)

	tt := openSettingsSection(t, a, locales.SettingsMCP())
	for _, want := range []string{locales.McpTitle(), locales.McpGuiOnly(), locales.McpEnable()} {
		if !tt.HasText(want) {
			t.Fatalf("MCP section missing %q: %q", want, tt.Texts())
		}
	}
	if err := tt.Click(locales.McpEnable()); err != nil {
		t.Fatalf("enable MCP: %v", err)
	}
	if !a.mcp.Prefs.Enabled {
		t.Fatal("MCP preference must be enabled")
	}
	if st := a.mcp.Manager.Status(); !st.Running || st.URL == "" {
		t.Fatalf("MCP did not start: %+v", st)
	}
	if prefs, warn := app.LoadMCPPrefs(a.mcp.PrefsPath, vault); warn != "" || !prefs.Enabled {
		t.Fatalf("persisted prefs = %+v warn=%q", prefs, warn)
	}

	tt.Frame()
	if err := tt.Click(locales.McpEnable()); err != nil {
		t.Fatalf("disable MCP: %v", err)
	}
	if a.mcp.Prefs.Enabled {
		t.Fatal("MCP preference must be disabled")
	}
	if st := a.mcp.Manager.Status(); st.Running {
		t.Fatalf("MCP still running: %+v", st)
	}
}
