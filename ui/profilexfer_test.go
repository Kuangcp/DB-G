package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

// 导入文件只做解析，不能碰 root（树/主题）；落地必须在 UI 线程单独一步。
func TestImportProfilesWorkDoesNotTouchUI(t *testing.T) {
	a := newConsoleRoot(t)
	a.tree.setData(map[string]map[engine.ObjectKind][]engine.DBObject{
		"keep": {engine.ObjectTable: {{Name: "t"}}},
	})
	src := filepath.Join(t.TempDir(), "profiles.dbg")
	dbPath := filepath.Join(t.TempDir(), "a.db")
	if err := os.WriteFile(dbPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	want := app.ConnProfile{Name: "导入库", Kind: "sqlite", Path: dbPath}
	if _, err := app.ExportProfiles(src, []app.ConnProfile{want}, nil, "pw"); err != nil {
		t.Fatal(err)
	}

	imp, err := importProfilesFrom(src, a.store.List(), "pw")
	if err != nil {
		t.Fatal(err)
	}
	if len(a.tree.data()) == 0 {
		t.Fatal("parsing profiles must not clear the object tree")
	}
	if len(imp.Conns) != 1 || imp.Skipped != 0 {
		t.Fatalf("added = %d skipped = %d", len(imp.Conns), imp.Skipped)
	}

	if n := a.applyImportedProfiles(imp); n != 1 {
		t.Fatalf("applied = %d", n)
	}
	if len(a.tree.data()) != 0 {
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
func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func TestDBeaverReportNamesUnsupportedAndWarnings(t *testing.T) {
	msg := dbeaverReportText(app.DBeaverReport{
		Added: 2, Duplicates: 1, MissingPassword: 1, Unsupported: 1,
		UnsupportedDetails: []string{"ora：oracle_thin"},
		Warnings:           []string{"pg：SSH/代理未导入"},
	})
	for _, want := range []string{"2", "1", "ora", "oracle_thin", "SSH"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("report %q missing %q", msg, want)
		}
	}
}

func TestDataGripReportNamesUnsupportedSources(t *testing.T) {
	msg := dataGripReportText(app.DataGripReport{
		Added: 2, Consoles: 1, Duplicates: 1, Unsupported: 1,
		UnsupportedDetails: []string{"ora：oracle"},
	})
	for _, want := range []string{"2", "1", "ora", "oracle"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("report %q missing %q", msg, want)
		}
	}
}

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
	if !tt.HasText(locales.ProfileExportButton()) || !tt.HasText(locales.ProfileImportMenu()) {
		t.Fatalf("数据源分区缺少导入/导出入口: %v", tt.Texts())
	}
	tt.Scroll(360, 300, 0, 1000)
	tt.Frame()
	if err := tt.Click(locales.ProfileImportMenu()); err != nil {
		t.Fatal(err)
	}
	menu := tt.Menu()
	if !contains(menu, locales.ImportDBG()) || !contains(menu, locales.ImportDataGrip()) || !contains(menu, locales.ImportDBeaver()) {
		t.Fatalf("导入菜单缺少条目: %v", menu)
	}
	tt.Frame()
	if err := tt.Click(locales.ProfileExportButton()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.Find(locales.BundleExportAction()); !ok {
		t.Fatalf("导出口令弹窗缺失: %v", tt.Texts())
	}
	pass, ok := tt.Find(locales.BundlePassLabel())
	if !ok {
		t.Fatalf("口令输入框缺失: %v", tt.Texts())
	}
	if pass.H > 40 {
		t.Fatalf("口令输入框过高: h=%v", pass.H)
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
	if a.modal.BundlePass.Get() != "pw" {
		t.Fatalf("输入未进入口令框: %q", a.modal.BundlePass.Get())
	}
	if err := tt.Click(locales.BundleExportAction()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText(locales.BundleExportAction()) {
		t.Fatalf("口令确认后弹窗应关闭: %v", tt.Texts())
	}
}

func TestApplyImportedProfilesRestoresTree(t *testing.T) {
	a := newConsoleRoot(t)
	existing, err := a.store.AddFolder("生产", "")
	if err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "tree.db")
	if err := os.WriteFile(dbPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	imp := app.ProfileImport{
		Folders: []app.ConnFolder{
			{ID: "old-root", Name: "生产"},
			{ID: "old-child", Name: "订单", ParentID: "old-root"},
		},
		Conns: []app.ConnProfile{{Name: "订单库", Kind: "sqlite", Path: dbPath, FolderID: "old-child"}},
	}
	if n := a.applyImportedProfiles(imp); n != 1 {
		t.Fatalf("applied = %d", n)
	}
	folders := a.store.Folders()
	if len(folders) != 2 {
		t.Fatalf("folders = %+v", folders)
	}
	var child app.ConnFolder
	for _, f := range folders {
		if f.Name == "订单" {
			child = f
		}
	}
	if child.ID == "" || child.ParentID != existing.ID {
		t.Fatalf("child not under existing root: %+v", child)
	}
	conns := a.store.List()
	if len(conns) != 1 || conns[0].FolderID != child.ID {
		t.Fatalf("connection folder not remapped: %+v", conns)
	}
}
