package ui

import (
	"os"
	"path/filepath"
	"testing"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

// 导入文件只做解析，不能碰 root（树/主题）；落地必须在 UI 线程单独一步。
func TestImportProfilesWorkDoesNotTouchUI(t *testing.T) {
	a := newConsoleRoot(t)
	a.tree.Data = map[string]map[engine.ObjectKind][]engine.DBObject{
		"keep": {engine.ObjectTable: {{Name: "t"}}},
	}
	src := filepath.Join(t.TempDir(), "profiles.dbg")
	dbPath := filepath.Join(t.TempDir(), "a.db")
	if err := os.WriteFile(dbPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	want := app.ConnProfile{Name: "导入库", Kind: "sqlite", Path: dbPath}
	if _, err := app.ExportProfiles(src, []app.ConnProfile{want}, "pw"); err != nil {
		t.Fatal(err)
	}

	added, skipped, err := importProfilesFrom(src, a.store.List(), "pw")
	if err != nil {
		t.Fatal(err)
	}
	if len(a.tree.Data) == 0 {
		t.Fatal("parsing profiles must not clear the object tree")
	}
	if len(added) != 1 || skipped != 0 {
		t.Fatalf("added = %d skipped = %d", len(added), skipped)
	}

	if n := a.applyImportedProfiles(added); n != 1 {
		t.Fatalf("applied = %d", n)
	}
	if len(a.tree.Data) != 0 {
		t.Fatal("applying imports must reload the tree")
	}
	if got := len(a.store.List()); got != 1 {
		t.Fatalf("store conns = %d", got)
	}
}

func TestImportThemeWorkDoesNotTouchUI(t *testing.T) {
	a := newConsoleRoot(t)
	before := a.settings.ThemePrefs
	src := filepath.Join(t.TempDir(), "theme.json")
	want := app.ThemePrefs{Mode: "light", Accent: "#7c3aed", Density: "roomy", Radius: 4, FontSize: 15}
	if err := app.ExportThemePrefs(src, want); err != nil {
		t.Fatal(err)
	}

	prefs, warn, err := importThemeFile(src)
	if err != nil || len(warn) != 0 {
		t.Fatalf("import: warn=%v err=%v", warn, err)
	}
	if a.settings.ThemePrefs != before {
		t.Fatal("parsing a theme must not apply it")
	}

	a.applyImportedTheme(prefs, warn)
	if a.settings.ThemePrefs != prefs {
		t.Fatalf("applied theme = %+v, want %+v", a.settings.ThemePrefs, prefs)
	}
}

// 设置里「数据源」分区的导出/导入改名成 DB-G，并且都先要 AES 口令。
func TestSettingsBundlePassphrasePrompt(t *testing.T) {
	a := newConsoleRoot(t)
	dbPath := filepath.Join(t.TempDir(), "a.db")
	if err := os.WriteFile(dbPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.store.Add(app.ConnProfile{Name: "本地", Kind: "sqlite", Path: dbPath}); err != nil {
		t.Fatal(err)
	}
	tt := openSettingsSection(t, a, locales.SettingsWorkspace())
	if !tt.HasText(locales.ProfileExportButton()) || !tt.HasText(locales.ProfileImportButton()) {
		t.Fatalf("数据源分区缺少导入/导出入口: %v", tt.Texts())
	}
	if err := tt.Click(locales.ProfileExportButton()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.Find(locales.BundleExportAction()); !ok {
		t.Fatalf("导出口令弹窗缺失: %v", tt.Texts())
	}
	// 空口令不放行，弹窗留在原地。
	if err := tt.Click(locales.BundleExportAction()); err != nil {
		t.Fatalf("%v: %v", err, tt.Texts())
	}
	tt.Frame()
	if !tt.HasText(locales.BundlePassEmpty()) || !tt.HasText(locales.BundleExportAction()) {
		t.Fatalf("空口令应报错并保留弹窗: %v", tt.Texts())
	}
	tt.Type("pw")
	if a.modal.BundlePass != "pw" {
		t.Fatalf("输入未进入口令框: %q", a.modal.BundlePass)
	}
	if err := tt.Click(locales.BundleExportAction()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText(locales.BundleExportAction()) {
		t.Fatalf("口令确认后弹窗应关闭: %v", tt.Texts())
	}
}
