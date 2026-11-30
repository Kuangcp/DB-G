package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// addSidebarConn 往测试连接库里加一个 SQLite 连接并返回落盘后的档案。
func addSidebarConn(t *testing.T, a *root, name, folderID string) app.ConnProfile {
	t.Helper()
	p := app.ConnProfile{Name: name, Kind: "sqlite", Path: seedConnFile(t), FolderID: folderID}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	for _, got := range a.store.List() {
		if got.Name == name {
			return got
		}
	}
	t.Fatalf("connection %q not stored", name)
	return app.ConnProfile{}
}

func TestBatchSelectRowsAndDelete(t *testing.T) {
	a := newSidebarRoot(t)
	p1 := addSidebarConn(t, a, "prod-a", "")
	addSidebarConn(t, a, "prod-b", "")
	addSidebarConn(t, a, "staging", "")
	// 一个控制台随连接一起消失，确认框要把它算进去。
	if _, err := a.store.CreateConsole(p1.ID, "old"); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(rootView(a), 1400, 800)
	tt.Frame()
	if err := tt.Click(locales.SidebarBatchSelect()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.tree.Selecting {
		t.Fatal("batch selection mode should be on")
	}
	// 直接点行首复选框也能勾选/取消，不会同时触发整行点击。
	if err := tt.Click(locales.ConnSelect("staging")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := len(a.tree.SelectedConns); got != 1 {
		t.Fatalf("checkbox click selected %d, want 1", got)
	}
	if err := tt.Click(locales.ConnSelect("staging")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := len(a.tree.SelectedConns); got != 0 {
		t.Fatalf("second checkbox click selected %d, want 0", got)
	}
	for _, name := range []string{"prod-a", "prod-b"} {
		if err := tt.Click(name); err != nil {
			t.Fatal(err)
		}
	}
	tt.Frame()
	if got := len(a.tree.SelectedConns); got != 2 {
		t.Fatalf("selected %d, want 2", got)
	}
	if !tt.HasText(locales.SidebarSelectedCount(2)) {
		t.Fatalf("selection count missing: %q", tt.Texts())
	}
	if a.connected(p1.ID) {
		t.Fatal("clicking a row in selection mode must not connect")
	}
	if err := tt.Click(locales.SidebarBatchDelete()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.tree.BatchDeleteOpen {
		t.Fatal("batch delete confirmation should be open")
	}
	if !tt.HasText(locales.ConnBatchDeleteConsoles(1)) {
		t.Fatalf("console warning missing: %q", tt.Texts())
	}
	if err := tt.Click(locales.ConnBatchDeleteButton(2)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	list := a.store.List()
	if len(list) != 1 || list[0].Name != "staging" {
		t.Fatalf("wrong remaining connections: %+v", list)
	}
	if len(a.store.ListConsoles(p1.ID)) != 0 {
		t.Fatal("deleted connection's console must be gone")
	}
	if a.tree.Selecting || len(a.tree.SelectedConns) != 0 {
		t.Fatalf("selection mode should end after delete: selecting=%v sel=%v",
			a.tree.Selecting, a.tree.SelectedConns)
	}
}

func TestBatchSelectFolderTriState(t *testing.T) {
	a := newSidebarRoot(t)
	folder, err := a.store.AddFolder("旧项目", "")
	if err != nil {
		t.Fatal(err)
	}
	addSidebarConn(t, a, "inner-a", folder.ID)
	addSidebarConn(t, a, "inner-b", folder.ID)
	addSidebarConn(t, a, "root-conn", "")
	tt := ui.NewTester(rootView(a), 1400, 800)
	tt.Frame()
	if err := tt.Click(locales.SidebarBatchSelect()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("旧项目"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := len(a.tree.SelectedConns); got != 2 {
		t.Fatalf("folder click selected %d, want its 2 descendants", got)
	}
	idx := a.treeIndex()
	if state := a.folderCheckState(idx, folder.ID); state != ui.CheckOn {
		t.Fatalf("folder state = %v, want checked", state)
	}
	if err := tt.Click("旧项目"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := len(a.tree.SelectedConns); got != 0 {
		t.Fatalf("second folder click selected %d, want 0", got)
	}
}

func TestBatchSelectSearchAllAndEscape(t *testing.T) {
	a := newSidebarRoot(t)
	addSidebarConn(t, a, "prod-a", "")
	addSidebarConn(t, a, "prod-b", "")
	addSidebarConn(t, a, "staging", "")
	a.tree.ObjSearch = "prod"
	tt := ui.NewTester(rootView(a), 1400, 800)
	tt.Frame()
	if err := tt.Click(locales.SidebarBatchSelect()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(locales.SidebarSelectAll()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := len(a.tree.SelectedConns); got != 2 {
		t.Fatalf("select all selected %d, want only the 2 matches", got)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.tree.Selecting {
		t.Fatal("Esc should exit batch selection")
	}
}

func TestBatchSelectDeleteKeepsSelectionOnCancel(t *testing.T) {
	a := newSidebarRoot(t)
	addSidebarConn(t, a, "prod-a", "")
	tt := ui.NewTester(rootView(a), 1400, 800)
	tt.Frame()
	if err := tt.Click(locales.SidebarBatchSelect()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("prod-a"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(locales.SidebarBatchDelete()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(locales.CommonCancel()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.tree.BatchDeleteOpen {
		t.Fatal("cancel must close the confirmation")
	}
	if !a.tree.Selecting || len(a.tree.SelectedConns) != 1 {
		t.Fatalf("cancel must keep the selection: %v %v", a.tree.Selecting, a.tree.SelectedConns)
	}
	if len(a.store.List()) != 1 {
		t.Fatal("cancel must not delete anything")
	}
}
