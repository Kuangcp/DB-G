package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

// 数据源右键菜单只有关系型驱动才出现整库导出/导入。
func TestSQLFileMenuForSQLite(t *testing.T) {
	a := newSidebarRoot(t)
	if err := a.store.Add(app.ConnProfile{Name: "本地", Kind: "sqlite", Path: seedConnFile(t)}); err != nil {
		t.Fatal(err)
	}
	tt := newRootTester(a, 1400, 800)
	tt.Frame()
	if err := tt.RightClick("本地"); err != nil {
		t.Fatal(err)
	}
	menu := map[string]bool{}
	for _, item := range tt.Menu() {
		menu[item] = true
	}
	if !menu[locales.ConnMenuDump()] || !menu[locales.ConnMenuImport()] {
		t.Fatalf("missing SQL file menu: %v", tt.Menu())
	}
	if err := tt.ChooseMenuItem(locales.ConnMenuDump()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(locales.DumpTitle("本地")) || !tt.HasText(locales.DumpEncrypt()) ||
		!tt.HasText(locales.DumpStart()) {
		t.Fatalf("dump modal missing fields: %v", tt.Texts())
	}
	if err := tt.Click(locales.CommonCancel()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.sqlDump.Open {
		t.Fatal("cancel should close dump modal")
	}
}

func TestSQLImportModalForSQLite(t *testing.T) {
	a := newSidebarRoot(t)
	if err := a.store.Add(app.ConnProfile{Name: "本地", Kind: "sqlite", Path: seedConnFile(t)}); err != nil {
		t.Fatal(err)
	}
	tt := newRootTester(a, 1400, 800)
	tt.Frame()
	if err := tt.RightClick("本地"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem(locales.ConnMenuImport()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(locales.ImportTitle("本地")) || !tt.HasText(locales.ImportWarning()) ||
		!tt.HasText(locales.ImportStart()) {
		t.Fatalf("import modal missing fields: %v", tt.Texts())
	}
	if err := tt.Click(locales.CommonCancel()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.sqlImport.Open {
		t.Fatal("cancel should close import modal")
	}
}

func TestSQLDumpHeadlessWritesFile(t *testing.T) {
	a := newSidebarRoot(t)
	p := app.ConnProfile{Name: "本地", Kind: "sqlite", Path: seedConnFile(t)}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	p = a.store.List()[0]
	a.openSQLDump(p)
	out := filepath.Join(t.TempDir(), "dump.sql")
	a.sqlDump.Path = out
	a.sqlDump.Selected[""] = true
	a.startSQLDump(p)
	if a.sqlDump.Busy {
		t.Fatal("headless dump should finish synchronously")
	}
	if a.sqlDump.StatusErr {
		t.Fatalf("dump failed: %s", a.sqlDump.Status)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "db-g database dump") {
		t.Fatalf("unexpected dump: %q", string(data))
	}
}

func TestSQLImportHeadlessExecutesFile(t *testing.T) {
	a := newSidebarRoot(t)
	dbPath := seedConnFile(t)
	p := app.ConnProfile{Name: "本地", Kind: "sqlite", Path: dbPath}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	p = a.store.List()[0]
	sqlPath := filepath.Join(t.TempDir(), "in.sql")
	if err := os.WriteFile(sqlPath, []byte("CREATE TABLE imported (id INTEGER PRIMARY KEY);\nINSERT INTO imported VALUES (7);\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.openSQLImport(p)
	a.sqlImport.Path = sqlPath
	a.startSQLImport(p)
	if a.sqlImport.Busy {
		t.Fatal("headless import should finish synchronously")
	}
	if a.sqlImport.StatusErr {
		t.Fatalf("import failed: %s", a.sqlImport.Status)
	}
	sess, err := engine.Open(engine.Profile{Kind: "sqlite", DSN: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	if err := sess.Open(t.Context()); err != nil {
		t.Fatal(err)
	}
	res, err := sess.RunStatement(t.Context(), `SELECT id FROM imported`)
	if err != nil || len(res.Rows) != 1 {
		t.Fatalf("imported rows: %+v err=%v", res, err)
	}
}

// 勾选 AES 加密后要在弹窗内立即多出口令输入框；没有口令不能开始导出。
func TestSQLDumpEncryptShowsPassphrase(t *testing.T) {
	a := newSidebarRoot(t)
	if err := a.store.Add(app.ConnProfile{Name: "本地", Kind: "sqlite", Path: seedConnFile(t)}); err != nil {
		t.Fatal(err)
	}
	tt := newRootTester(a, 1400, 800)
	tt.Frame()
	if err := tt.RightClick("本地"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem(locales.ConnMenuDump()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	cb, ok := tt.AccessByRole(ui.RoleCheckBox, locales.DumpEncrypt())
	if !ok {
		t.Fatalf("encrypt checkbox missing: %q", tt.Texts())
	}
	tt.ClickAt(cb.Bounds.X+cb.Bounds.W/2, cb.Bounds.Y+cb.Bounds.H/2)
	tt.Frame()
	if !a.sqlDump.Encrypt {
		t.Fatal("AES checkbox did not set Encrypt")
	}
	if !tt.HasText(locales.DumpPassphrase()) {
		t.Fatalf("passphrase field missing after AES: %q", tt.Texts())
	}
	a.sqlDump.Path = filepath.Join(t.TempDir(), "dump.sql")
	a.sqlDump.Selected[""] = true
	if err := tt.Click(locales.DumpStart()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.sqlDump.Busy {
		t.Fatal("export must not start without passphrase")
	}
	if !tt.HasText(locales.DumpNeedPassphrase()) {
		t.Fatalf("missing passphrase error: %q", tt.Texts())
	}
}
