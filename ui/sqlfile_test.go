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
	tt := newRootTester(t, a, 1400, 800)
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
	tt := newRootTester(t, a, 1400, 800)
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
	a.sqlDump.Path.Set(out)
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
	a.sqlImport.Path.Set(sqlPath)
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
	tt := newRootTester(t, a, 1400, 800)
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
	if !a.sqlDump.Encrypt.Get() {
		t.Fatal("AES checkbox did not set Encrypt")
	}
	if !tt.HasText(locales.DumpPassphrase()) {
		t.Fatalf("passphrase field missing after AES: %q", tt.Texts())
	}
	pf, ok := tt.AccessByRole(ui.RoleTextField, locales.DumpPassphrase())
	if !ok || !pf.Password {
		t.Fatalf("passphrase field not password: %+v ok=%v", pf, ok)
	}
	if err := tt.Click(locales.ConnFormShowPassword()); err != nil {
		t.Fatalf("show passphrase: %v", err)
	}
	tt.Frame()
	if pf, ok := tt.AccessByRole(ui.RoleTextField, locales.DumpPassphrase()); !ok || pf.Password {
		t.Fatalf("passphrase not shown: %+v ok=%v", pf, ok)
	}
	if !a.sqlDump.ShowPass {
		t.Fatal("ShowPass must be set")
	}
	if err := tt.Click(locales.ConnFormHidePassword()); err != nil {
		t.Fatalf("hide passphrase: %v", err)
	}
	tt.Frame()
	if pf, ok := tt.AccessByRole(ui.RoleTextField, locales.DumpPassphrase()); !ok || !pf.Password {
		t.Fatalf("passphrase not hidden again: %+v ok=%v", pf, ok)
	}
	a.sqlDump.Path.Set(filepath.Join(t.TempDir(), "dump.sql"))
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

// 选择「仅结构」后必须只导出结构，不能偷偷带数据。
func TestSQLDumpStructureOnly(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "data.db")
	if err := os.WriteFile(dbPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	sess, err := engine.Open(engine.Profile{Kind: "sqlite", Name: "seed", DSN: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	if err := sess.Open(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := sess.RunStatement(t.Context(), "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT)"); err != nil {
		t.Fatal(err)
	}
	if _, err := sess.RunStatement(t.Context(), "INSERT INTO t (id, name) VALUES (1, 'secret-row')"); err != nil {
		t.Fatal(err)
	}
	_ = sess.Close()

	a := newSidebarRoot(t)
	if err := a.store.Add(app.ConnProfile{Name: "本地", Kind: "sqlite", Path: dbPath}); err != nil {
		t.Fatal(err)
	}
	p := a.store.List()[0]
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if err := tt.RightClick("本地"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem(locales.ConnMenuDump()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	seg, ok := tt.AccessByRole(ui.RoleRadio, locales.DumpModeStructure())
	if !ok {
		t.Fatalf("structure segment missing: %q", tt.Texts())
	}
	tt.ClickAt(seg.Bounds.X+seg.Bounds.W/2, seg.Bounds.Y+seg.Bounds.H/2)
	tt.Frame()
	if a.sqlDump.ModeSig == nil || a.sqlDump.ModeSig.Peek() != int(app.DumpStructure) {
		t.Fatalf("mode signal = %v", a.sqlDump.ModeSig)
	}
	out := filepath.Join(t.TempDir(), "structure.sql")
	a.sqlDump.Path.Set(out)
	a.sqlDump.Selected[""] = true
	a.startSQLDump(p)
	if a.sqlDump.Busy || a.sqlDump.StatusErr {
		t.Fatalf("dump: busy=%v status=%q", a.sqlDump.Busy, a.sqlDump.Status)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "secret-row") || strings.Contains(strings.ToUpper(string(data)), "INSERT INTO") {
		t.Fatalf("structure-only dump leaked data:\n%s", data)
	}
	if !strings.Contains(strings.ToUpper(string(data)), "CREATE TABLE") {
		t.Fatalf("structure missing:\n%s", data)
	}
}

// 导出文件默认放在用户主目录。
func TestSQLDumpDefaultPathInHome(t *testing.T) {
	a := newSidebarRoot(t)
	p := app.ConnProfile{Name: "本地", Kind: "sqlite", Path: seedConnFile(t)}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	p = a.store.List()[0]
	a.openSQLDump(p)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	if got := filepath.Dir(a.sqlDump.Path.Get()); got != home {
		t.Fatalf("dump dir = %q, want %q", got, home)
	}
}
