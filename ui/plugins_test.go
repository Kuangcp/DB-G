package ui

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
	"db-g/plugin"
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

func TestPluginCenterCancelCatalogLoad(t *testing.T) {
	a := newTestRoot()
	svc := app.NewPluginService(t.TempDir(), "1.0.0")
	defer svc.Close()
	a.SetPluginService(svc)
	a.settings.PluginURL.Set("https://example.com/catalog.json")
	var queued []func()
	a.session.BgRun = func(work, done func()) {
		queued = append(queued, func() { work(); done() })
	}
	a.refreshPluginCatalog()
	if !a.settings.PluginBusy || a.settings.PluginCancel == nil {
		t.Fatalf("catalog load not started: busy=%v cancel=%v", a.settings.PluginBusy, a.settings.PluginCancel != nil)
	}
	tt := newTester(t, a.pluginCenterSection, 760, 600)
	tt.Frame()
	if !tt.HasText(locales.PluginsCancelLoad()) {
		t.Fatalf("cancel loading button missing: %q", tt.Texts())
	}
	if err := tt.Click(locales.PluginsCancelLoad()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.settings.PluginBusy || a.settings.PluginCancel != nil {
		t.Fatalf("cancel did not clear busy state: busy=%v cancel=%v", a.settings.PluginBusy, a.settings.PluginCancel != nil)
	}
	if a.settings.PluginStatusErr || a.settings.PluginStatus != locales.PluginsCanceled() {
		t.Fatalf("cancel status = %q err=%v", a.settings.PluginStatus, a.settings.PluginStatusErr)
	}
	if !tt.HasText(locales.PluginsImport()) {
		t.Fatalf("import button missing after cancel: %q", tt.Texts())
	}
	if len(queued) != 1 {
		t.Fatalf("queued work = %d", len(queued))
	}
	queued[0]() // 旧请求完成也不能覆盖取消状态
	if a.settings.PluginBusy || a.settings.PluginStatus != locales.PluginsCanceled() {
		t.Fatalf("stale catalog result applied: busy=%v status=%q", a.settings.PluginBusy, a.settings.PluginStatus)
	}
}

func TestPluginCenterImportCancelsCatalogLoad(t *testing.T) {
	a := newTestRoot()
	svc := app.NewPluginService(t.TempDir(), "1.0.0")
	defer svc.Close()
	a.SetPluginService(svc)
	a.settings.PluginURL.Set("https://example.com/catalog.json")
	var queued []func()
	a.session.BgRun = func(work, done func()) {
		queued = append(queued, func() { work(); done() })
	}
	a.refreshPluginCatalog()
	tt := newTester(t, a.pluginCenterSection, 760, 600)
	tt.Frame()
	if err := tt.Click(locales.PluginsImport()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.settings.PluginBusy || a.settings.PluginCancel != nil {
		t.Fatalf("import click did not cancel catalog load: busy=%v cancel=%v", a.settings.PluginBusy, a.settings.PluginCancel != nil)
	}
	if a.settings.PluginStatusErr {
		t.Fatalf("cancel status err = %v", a.settings.PluginStatusErr)
	}
	if len(queued) == 1 {
		queued[0]()
	}
	if a.settings.PluginBusy {
		t.Fatal("stale catalog result re-enabled busy")
	}
}

func TestPluginInstallRefocusesSettings(t *testing.T) {
	config := t.TempDir()
	const id, kind = "io.test.ui.focus", "test.ui.focus"
	svc := app.NewPluginService(config, "1.0.0")
	svc.CatalogURL = ""
	if err := svc.Start(); err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	defer engine.RemoveExternal(kind)
	a := newTestRoot()
	a.SetPluginService(svc)
	f := &fakeSettingsWin{}
	a.settings.Win = f
	pkg := uiPluginPackage(t, t.TempDir(), id, kind, "1.0.0")
	a.installPluginPath(pkg)
	if !a.settings.PluginLoaded && a.settings.PluginStatus == "" {
		t.Fatalf("install produced no status")
	}
	if f.focuses == 0 {
		t.Fatal("installing a plugin from settings must refocus the settings window")
	}
	a.FocusWindow()
	if f.focuses < 2 {
		t.Fatal("FocusWindow must focus the open settings window instead of the main window")
	}
}

func TestPluginCenterRequiresCatalogURL(t *testing.T) {
	a := newTestRoot()
	svc := app.NewPluginService(t.TempDir(), "1.0.0")
	defer svc.Close()
	svc.CatalogURL = ""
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
	svc.CatalogURL = ""
	a.SetPluginService(svc)
	tt := openSettingsSection(t, a, locales.SettingsPlugins())
	if !tt.HasText(locales.PluginsTitle()) || !tt.HasText(locales.PluginsImport()) {
		t.Fatalf("plugin settings section missing: %q", tt.Texts())
	}
}

func TestPluginAutoUpdateCheck(t *testing.T) {
	config := t.TempDir()
	const id, kind = "io.test.ui.updates", "test.ui.updates"
	svc := app.NewPluginService(config, "1.0.0")
	svc.AllowHTTP = true
	svc.TrustedKeys = nil // 测试目录未签名
	if err := svc.Start(); err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	defer engine.RemoveExternal(kind)

	pkg := uiPluginPackage(t, t.TempDir(), id, kind, "1.0.0")
	if _, err := svc.InstallFile(pkg); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(pkg)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	cat := plugin.Catalog{Version: 1, Plugins: []plugin.CatalogPlugin{{
		ID: id, Name: "UI updates",
		Versions: []plugin.CatalogVersion{{
			Version: "1.0.1", Protocol: 2,
			Artifacts: []plugin.CatalogArtifact{{
				OS: runtime.GOOS, Arch: runtime.GOARCH,
				SHA256: hex.EncodeToString(sum[:]), Size: int64(len(data)),
			}},
		}},
	}}}
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/catalog.json":
			requests.Add(1)
			_ = json.NewEncoder(w).Encode(cat)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cat.Plugins[0].Versions[0].Artifacts[0].URL = srv.URL + "/plugin.dbgp"
	svc.HTTPClient = srv.Client()
	svc.CatalogURL = srv.URL + "/catalog.json"

	a := newTestRoot()
	a.SetPluginService(svc)
	a.startPluginUpdateCheck()
	if !a.settings.PluginLoaded || a.settings.PluginUpdateCount != 1 {
		t.Fatalf("update state loaded=%v count=%d offers=%+v", a.settings.PluginLoaded, a.settings.PluginUpdateCount, a.settings.PluginOffers)
	}
	if got := pluginsSectionLabel(a); got != locales.SettingsPluginsWithUpdates(1) {
		t.Fatalf("settings label = %q", got)
	}
	if requests.Load() != 1 {
		t.Fatalf("catalog requests = %d, want 1", requests.Load())
	}
	a.startPluginUpdateCheck()
	if requests.Load() != 1 {
		t.Fatalf("second call fetched again: %d", requests.Load())
	}
}

func uiPluginPackage(t *testing.T, dir, id, kind, version string) string {
	t.Helper()
	m := plugin.Manifest{
		ManifestVersion: 2, ID: id, Name: "UI plugin", Version: version,
		Protocol: 2, Entrypoint: "bin/plugin",
		Target: plugin.Target{OS: runtime.GOOS, Arch: runtime.GOARCH},
		Kinds: []plugin.KindSpec{{
			Kind: kind, Label: "UI plugin", LocalFile: true,
			ObjectTypes: []string{"table"},
		}},
	}
	mf, _ := json.Marshal(m)
	files := map[string][]byte{"manifest.json": mf, "bin/plugin": []byte("#!/bin/sh\n")}
	sums := map[string]string{}
	for name, data := range files {
		h := sha256.Sum256(data)
		sums[name] = hex.EncodeToString(h[:])
	}
	cs, _ := json.Marshal(sums)
	files["checksums.json"] = cs
	path := filepath.Join(dir, id+"-"+version+".dbgp")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, data := range files {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate}
		h.SetMode(0o644)
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(data)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPluginCenterRollbackVersion(t *testing.T) {
	config := t.TempDir()
	const id, kind = "io.test.ui.rollback", "test.ui.rollback"
	svc := app.NewPluginService(config, "1.0.0")
	svc.CatalogURL = ""
	if err := svc.Start(); err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	defer engine.RemoveExternal(kind)
	for _, version := range []string{"1.0.0", "1.1.0"} {
		if _, err := svc.InstallFile(uiPluginPackage(t, t.TempDir(), id, kind, version)); err != nil {
			t.Fatal(err)
		}
	}
	a := newTestRoot()
	a.SetPluginService(svc)
	tt := openSettingsSection(t, a, locales.SettingsPlugins())
	label := locales.PluginsSwitchVersion("1.0.0")
	if !tt.HasText(label) {
		t.Fatalf("switch button missing: %q", tt.Texts())
	}
	tt.Click(label)
	info := svc.Installed()[0]
	if info.Version != "1.0.0" {
		t.Fatalf("active version = %s, want 1.0.0", info.Version)
	}
	tt.Frame()
	if !tt.HasText(locales.PluginsActivatedOk(info.Name, "1.0.0")) {
		t.Fatalf("activation status missing: %q", tt.Texts())
	}
}
