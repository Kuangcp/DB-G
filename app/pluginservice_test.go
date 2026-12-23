package app

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"db-g/engine"
	"db-g/plugin"
	"db-g/toolui"
)

func servicePackage(t *testing.T, dir, id, kind, version string) string {
	t.Helper()
	return writeServicePackage(t, dir, plugin.Manifest{
		ManifestVersion: 2, ID: id, Name: "Service Test", Version: version,
		Protocol: 2, Entrypoint: "bin/plugin",
		Target: plugin.Target{OS: runtime.GOOS, Arch: runtime.GOARCH},
		Kinds: []plugin.KindSpec{{
			Kind: kind, Label: "Service Test", LocalFile: true,
			ObjectTypes: []string{"table"},
		}},
	})
}

func serviceToolPackage(t *testing.T, dir, id, version string) string {
	t.Helper()
	return writeServicePackage(t, dir, plugin.Manifest{
		ManifestVersion: 3, ID: id, Name: "Tool Service Test", Version: version,
		Protocol: 2, Entrypoint: "bin/plugin",
		Target: plugin.Target{OS: runtime.GOOS, Arch: runtime.GOARCH},
		Tools: []toolui.Tool{{
			ID: "string", Label: "String", AutoRun: "convert",
			UI: toolui.Widget{Type: toolui.TypeColumn, Children: []toolui.Widget{
				{Type: toolui.TypeEditor, ID: "input"},
				{Type: toolui.TypeButton, Action: "convert", Label: "Convert"},
			}},
		}},
	})
}

func writeServicePackage(t *testing.T, dir string, m plugin.Manifest) string {
	t.Helper()
	mf, _ := json.Marshal(m)
	files := map[string][]byte{
		"manifest.json": mf,
		"bin/plugin":    []byte("#!/bin/sh\n"),
	}
	sums := map[string]string{}
	for name, data := range files {
		h := sha256.Sum256(data)
		sums[name] = hex.EncodeToString(h[:])
	}
	cs, _ := json.Marshal(sums)
	files["checksums.json"] = cs
	path := filepath.Join(dir, m.ID+"-"+m.Version+".dbgp")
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

func TestPluginServiceLocalInstallUninstall(t *testing.T) {
	dir := t.TempDir()
	kind := "test.svc.localkind"
	pkg := servicePackage(t, dir, "io.test.svc", kind, "1.0.0")
	svc := NewPluginService(dir, "1.0.0")
	if err := svc.Start(); err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	defer engine.RemoveExternal(kind)

	info, err := svc.InstallFile(pkg)
	if err != nil {
		t.Fatal(err)
	}
	if info.ID != "io.test.svc" || info.Version != "1.0.0" || info.Dir == "" {
		t.Fatalf("info = %+v", info)
	}
	if !engine.ExternalRegistered(kind) {
		t.Fatal("installed kind not registered")
	}
	if len(svc.Installed()) != 1 {
		t.Fatalf("installed = %+v", svc.Installed())
	}
	if err := svc.Uninstall("io.test.svc"); err != nil {
		t.Fatal(err)
	}
	if engine.ExternalRegistered(kind) {
		t.Fatal("uninstalled kind still registered")
	}
}

func TestPluginServiceCatalogInstall(t *testing.T) {
	dir := t.TempDir()
	kind := "test.svc.catalogkind"
	pkg := servicePackage(t, dir, "io.test.catalog", kind, "2.0.0")
	data, err := os.ReadFile(pkg)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	cat := plugin.Catalog{
		Version: 1,
		Plugins: []plugin.CatalogPlugin{{
			ID: "io.test.catalog", Name: "Catalog Test",
			Versions: []plugin.CatalogVersion{{
				Version: "2.0.0", Protocol: 2,
				Artifacts: []plugin.CatalogArtifact{{
					OS: runtime.GOOS, Arch: runtime.GOARCH,
					SHA256: hex.EncodeToString(sum[:]), Size: int64(len(data)),
				}},
			}},
		}},
	}
	raw, _ := json.Marshal(cat)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/catalog.json":
			_, _ = w.Write(raw)
		case "/plugin.dbgp":
			_, _ = w.Write(data)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cat.Plugins[0].Versions[0].Artifacts[0].URL = srv.URL + "/plugin.dbgp"
	raw, _ = json.Marshal(cat)

	svc := NewPluginService(dir, "1.0.0")
	svc.AllowHTTP = true
	svc.TrustedKeys = nil // 测试目录未签名
	svc.HTTPClient = srv.Client()
	svc.CatalogURL = srv.URL + "/catalog.json"
	if err := svc.Start(); err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	defer engine.RemoveExternal(kind)
	if _, err := svc.InstallFile(servicePackage(t, dir, "io.test.catalog", kind, "1.0.0")); err != nil {
		t.Fatal(err)
	}

	offers, err := svc.Refresh(context.Background())
	if err != nil || len(offers) != 1 || offers[0].Installed || !offers[0].Update {
		t.Fatalf("offers = %+v, %v", offers, err)
	}
	var progressDone, progressTotal int64
	info, err := svc.InstallOfferProgress(context.Background(), "io.test.catalog", "2.0.0", func(done, total int64) {
		progressDone, progressTotal = done, total
	})
	if err != nil {
		t.Fatal(err)
	}
	if progressTotal != int64(len(data)) || progressDone != int64(len(data)) {
		t.Fatalf("progress = %d/%d, want %d", progressDone, progressTotal, len(data))
	}
	if info.Version != "2.0.0" || info.Dir == "" || len(info.Versions) != 2 || !engine.ExternalRegistered(kind) {
		t.Fatalf("info = %+v registered=%v", info, engine.ExternalRegistered(kind))
	}
	info, err = svc.Activate("io.test.catalog", "1.0.0")
	if err != nil || info.Version != "1.0.0" || len(info.Versions) != 2 {
		t.Fatalf("rollback = %+v, %v", info, err)
	}
	offers, err = svc.Refresh(context.Background())
	if err != nil || len(offers) != 1 || offers[0].Installed || !offers[0].Update {
		t.Fatalf("after rollback offers = %+v, %v", offers, err)
	}
	info, err = svc.InstallOffer(context.Background(), "io.test.catalog", "2.0.0")
	if err != nil || info.Version != "2.0.0" || len(info.Versions) != 2 {
		t.Fatalf("re-update = %+v, %v", info, err)
	}
	offers, err = svc.Refresh(context.Background())
	if err != nil || len(offers) != 1 || !offers[0].Installed || offers[0].Update {
		t.Fatalf("after re-update offers = %+v, %v", offers, err)
	}
}

func TestPluginServiceTools(t *testing.T) {
	dir := t.TempDir()
	svc := NewPluginService(dir, "1.0.0")
	if err := svc.Start(); err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	pkg := serviceToolPackage(t, t.TempDir(), "io.test.tools", "1.0.0")
	info, err := svc.InstallFile(pkg)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Tools) != 1 || info.Tools[0] != "string" {
		t.Fatalf("info tools = %+v", info)
	}
	tools := svc.Tools()
	if len(tools) != 1 || tools[0].PluginID != "io.test.tools" || tools[0].Tool.ID != "string" {
		t.Fatalf("tools = %+v", tools)
	}
	if !tools[0].Tool.HasAction("convert") {
		t.Fatalf("actions = %v", tools[0].Tool.Actions())
	}
	if _, err := svc.RunTool(context.Background(), "io.test.tools", "missing", "convert", nil); err == nil {
		t.Fatal("unknown tool must fail")
	}
	if err := svc.Uninstall("io.test.tools"); err != nil {
		t.Fatal(err)
	}
	if len(svc.Tools()) != 0 {
		t.Fatalf("tools after uninstall = %+v", svc.Tools())
	}
}

func TestPluginPrefsPersist(t *testing.T) {
	dir := t.TempDir()
	svc := NewPluginService(dir, "1.0.0")
	if err := svc.SetCatalogURL("https://example.com/catalog.json"); err != nil {
		t.Fatal(err)
	}
	prefs, warn := LoadPluginPrefs(filepath.Join(dir, "plugins.json"))
	if warn != "" || prefs.CatalogURL != "https://example.com/catalog.json" {
		t.Fatalf("prefs = %+v warn=%q", prefs, warn)
	}
}

func TestPluginServiceActivateVersion(t *testing.T) {
	dir := t.TempDir()
	kind := "test.svc.versionkind"
	svc := NewPluginService(dir, "1.0.0")
	if err := svc.Start(); err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	defer engine.RemoveExternal(kind)

	for _, version := range []string{"1.0.0", "1.1.0"} {
		pkg := servicePackage(t, t.TempDir(), "io.test.versions", kind, version)
		if _, err := svc.InstallFile(pkg); err != nil {
			t.Fatal(err)
		}
	}
	info := svc.Installed()[0]
	if info.Version != "1.1.0" || len(info.Versions) != 2 || !info.Versions[0].Active {
		t.Fatalf("installed = %+v", info)
	}
	info, err := svc.Activate("io.test.versions", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if info.Version != "1.0.0" || len(info.Versions) != 2 {
		t.Fatalf("after rollback = %+v", info)
	}
	for _, v := range info.Versions {
		if v.Version == "1.0.0" && !v.Active {
			t.Fatalf("old version not active: %+v", info.Versions)
		}
		if v.Version == "1.1.0" && v.Active {
			t.Fatalf("new version still active: %+v", info.Versions)
		}
	}
}

func TestPluginServiceOfficialDefaults(t *testing.T) {
	t.Setenv("DBG_PLUGIN_CATALOG", "")
	t.Setenv("DBG_PLUGIN_TRUSTED_KEYS", "")
	svc := NewPluginService(t.TempDir(), "1.0.0")
	defer svc.Close()
	if svc.CatalogURL != plugin.OfficialCatalogURL {
		t.Fatalf("catalog = %q, want official", svc.CatalogURL)
	}
	if len(svc.TrustedKeys) == 0 {
		t.Fatal("official trusted key missing")
	}
}
