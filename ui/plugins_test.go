package ui

import (
	"testing"

	"db-g/app"
	"db-g/locales"
)

func TestPluginCenterSection(t *testing.T) {
	a := newTestRoot()
	svc := app.NewPluginService(t.TempDir(), "1.0.0")
	defer svc.Close()
	a.SetPluginService(svc)
	a.settings.PluginURL.Set("https://example.com/catalog.json")
	a.settings.PluginLoaded = true
	a.settings.PluginOffers = []app.PluginOffer{{
		ID: "io.db-g.duckdb", Name: "DuckDB", Version: "1.0.0",
		Target: "linux/amd64", Size: 12 << 20,
		Description: "Analytical database",
	}}
	tt := newTester(t, a.pluginCenterSection, 760, 600)
	tt.Frame()
	if !tt.HasText(locales.PluginsTitle()) || !tt.HasText("DuckDB") {
		t.Fatalf("plugin center content missing: %q", tt.Texts())
	}
	if !tt.HasText(locales.PluginsInstall()) {
		t.Fatalf("install button missing: %q", tt.Texts())
	}
	if !tt.HasText(locales.PluginsNoneInstalled()) {
		t.Fatalf("empty installed hint missing: %q", tt.Texts())
	}
}

func TestPluginCenterRequiresCatalogURL(t *testing.T) {
	a := newTestRoot()
	svc := app.NewPluginService(t.TempDir(), "1.0.0")
	defer svc.Close()
	a.SetPluginService(svc)
	a.refreshPluginCatalog()
	if !a.settings.PluginStatusErr || a.settings.PluginStatus == "" {
		t.Fatalf("empty URL must show an error: %+v", a.settings.PluginStatus)
	}
}

func TestPluginCenterSettingsNav(t *testing.T) {
	a := newTestRoot()
	svc := app.NewPluginService(t.TempDir(), "1.0.0")
	defer svc.Close()
	a.SetPluginService(svc)
	tt := openSettingsSection(t, a, locales.SettingsPlugins())
	if !tt.HasText(locales.PluginsTitle()) || !tt.HasText(locales.PluginsImport()) {
		t.Fatalf("plugin settings section missing: %q", tt.Texts())
	}
}
