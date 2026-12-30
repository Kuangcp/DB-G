package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"db-g/app"
	"db-g/engine"
)

type treeFakeSession struct {
	err  error
	objs []engine.DBObject
}

func (f treeFakeSession) Open(context.Context) error { return nil }
func (f treeFakeSession) Close() error               { return nil }
func (f treeFakeSession) Cancel() bool               { return false }
func (f treeFakeSession) Caps() engine.Capabilities  { return engine.CapObjects }
func (f treeFakeSession) RunStatement(context.Context, string) (*engine.QueryResult, error) {
	return &engine.QueryResult{}, nil
}
func (f treeFakeSession) ObjectsIn(_ context.Context, _ string, kind engine.ObjectKind) ([]engine.DBObject, error) {
	if f.err != nil {
		return nil, f.err
	}
	var out []engine.DBObject
	for _, o := range f.objs {
		if o.Kind == kind {
			out = append(out, o)
		}
	}
	return out, nil
}

func TestObjectTreeRendersLeaves(t *testing.T) {
	a := newSidebarRoot(t)
	p := app.ConnProfile{Name: "lib", Kind: "sqlite", Path: seedConnFile(t)}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	stored := a.store.List()[0]
	a.testSetSession(stored.ID, treeFakeSession{objs: []engine.DBObject{
		{Kind: engine.ObjectTable, Name: "users"},
	}})
	openTreeConnForTest(t, a, stored)
	openTreeKindForTest(t, a, stored, "", engine.ObjectTable)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if !tt.HasText("users") {
		t.Fatalf("leaf missing: %q", tt.Texts())
	}
	if !tt.HasText("表 (1)") {
		t.Fatalf("group count missing: %q", tt.Texts())
	}
}

func TestObjectTreeConsolesAndKindsAreSiblings(t *testing.T) {
	a := newSidebarRoot(t)
	p := app.ConnProfile{Name: "lib", Kind: "sqlite", Path: seedConnFile(t)}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	stored := a.store.List()[0]
	a.testSetSession(stored.ID, treeFakeSession{objs: []engine.DBObject{
		{Kind: engine.ObjectTable, Name: "users"},
	}})
	if _, err := a.consoleMgr().Create(stored.ID, "查询"); err != nil {
		t.Fatal(err)
	}
	openTreeConnForTest(t, a, stored)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	// 控制台与表/视图分组是数据源下的同级项，不再套「数据库」虚拟文件夹。
	if !tt.HasText("控制台") || !tt.HasText("查询") || !tt.HasText("表 (1)") {
		t.Fatalf("console/table groups missing: %q", tt.Texts())
	}
	consoleRow, ok := tt.Find("控制台")
	if !ok {
		t.Fatalf("console group missing: %q", tt.Texts())
	}
	tableRow, ok := tt.Find("表 (1)")
	if !ok {
		t.Fatalf("table group missing: %q", tt.Texts())
	}
	if consoleRow.X != tableRow.X {
		t.Fatalf("console and table groups should be siblings: console x=%v table x=%v", consoleRow.X, tableRow.X)
	}
	if err := tt.Click("收起 控制台"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("查询") {
		t.Fatalf("collapsed console group still shows rows: %q", tt.Texts())
	}
	if !tt.HasText("表 (1)") {
		t.Fatalf("collapsing consoles must not hide tables: %q", tt.Texts())
	}
	if err := tt.Click("展开 控制台"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("查询") {
		t.Fatalf("console group did not reopen: %q", tt.Texts())
	}
}

func TestObjectTreeErrorLine(t *testing.T) {
	a := newSidebarRoot(t)
	p := app.ConnProfile{Name: "lib", Kind: "sqlite", Path: seedConnFile(t)}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	stored := a.store.List()[0]
	a.testSetSession(stored.ID, treeFakeSession{err: errors.New("枚举失败")})
	openTreeConnForTest(t, a, stored)
	openTreeKindForTest(t, a, stored, "", engine.ObjectTable)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if !tt.HasText("枚举失败") {
		t.Fatalf("error line missing: %q", tt.Texts())
	}
}

func TestReloadTreeClearsCache(t *testing.T) {
	a := newSidebarRoot(t)
	a.tree.setData(map[string]map[engine.ObjectKind][]engine.DBObject{"x": {}})
	a.tree.Err = map[string]string{"x|table": "boom"}
	a.reloadTree()
	if a.tree.data() != nil || len(a.tree.Err) != 0 {
		t.Fatalf("reloadTree must clear cache: %v %v", a.tree.data(), a.tree.Err)
	}
}

func TestExpandInactiveAutoConnects(t *testing.T) {
	a := newSidebarRoot(t)
	p := app.ConnProfile{Name: "auto", Kind: "sqlite", Path: seedConnFile(t)}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	stored := a.store.List()[0]
	a.tree.setConnExpanded(stored.ID, true)
	a.expandConn(stored)
	if !a.connected(stored.ID) {
		t.Fatalf("expand of inactive conn must connect: %d sessions", len(a.session.Sessions))
	}
}

func TestObjectTreeAfterReloadNoPanic(t *testing.T) {
	a := newSidebarRoot(t)
	p := app.ConnProfile{Name: "lib", Kind: "sqlite", Path: seedConnFile(t)}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	stored := a.store.List()[0]
	a.testSetSession(stored.ID, treeFakeSession{err: errors.New("枚举失败")})
	a.reloadTree()
	a.loadGroupsIn(stored, "")
	if got := a.tree.Err[stored.ID]; got != "枚举失败" {
		t.Fatalf("treeErr = %q", got)
	}
}

func TestObjectTreeWithoutSessionDrawsNothing(t *testing.T) {
	a := newSidebarRoot(t)
	p := app.ConnProfile{Name: "other", Kind: "sqlite", Path: seedConnFile(t)}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	stored := a.store.List()[0]
	a.reloadTree()
	a.loadGroupsIn(stored, "")
	if got := a.tree.Err[stored.ID]; got != "" {
		t.Fatalf("没连上不该写错误行（点已经是灰的）: %q", got)
	}
	if _, ok := a.tree.data()[stored.ID]; ok {
		t.Fatal("must not cache another connection's objects")
	}
}

func seedConnFileWithTable(t *testing.T, name, table string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	s, err := engine.Open(engine.Profile{Kind: "sqlite", Name: "seed", DSN: path})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Open(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RunStatement(t.Context(), "CREATE TABLE "+table+" (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	return path
}

func TestDuplicateNameConnsIsolated(t *testing.T) {
	a := newSidebarRoot(t)
	pathA := seedConnFileWithTable(t, "a.db", "alpha")
	pathB := seedConnFileWithTable(t, "b.db", "beta")
	if err := a.store.Add(app.ConnProfile{Name: "db", Kind: "sqlite", Path: pathA}); err != nil {
		t.Fatal(err)
	}
	if err := a.store.Add(app.ConnProfile{Name: "db", Kind: "sqlite", Path: pathB}); err != nil {
		t.Fatal(err)
	}
	pa, pb := a.store.List()[0], a.store.List()[1]
	if pa.ID == pb.ID || pa.Name != pb.Name {
		t.Fatalf("setup: %+v %+v", pa, pb)
	}
	if err := a.openConn(pa); err != nil {
		t.Fatal(err)
	}
	a.reloadTree()
	a.loadGroupsIn(pa, "")
	if objs := a.tree.data()[pa.ID][engine.ObjectTable]; len(objs) != 1 || objs[0].Name != "alpha" {
		t.Fatalf("A cache: %+v", objs)
	}
	a.loadGroupsIn(pb, "")
	if got := a.tree.Err[pb.ID]; got != "" {
		t.Fatalf("B 没连上时不该写错误行（圆点是灰的）: %q", got)
	}
	if _, ok := a.tree.data()[pb.ID]; ok {
		t.Fatal("must not cache A's objects under B's ID")
	}
	a.tree.setConnExpanded(pb.ID, true)
	a.expandConn(pb)
	if !a.connected(pb.ID) || !a.connected(pa.ID) {
		t.Fatal("expand must connect B, and A must stay connected")
	}
	a.reloadTree()
	a.loadGroupsIn(pb, "")
	if err := a.tree.Err[pb.ID]; err != "" {
		t.Fatalf("B load after reconnect: %q", err)
	}
	if objs := a.tree.data()[pb.ID][engine.ObjectTable]; len(objs) != 1 || objs[0].Name != "beta" {
		t.Fatalf("B cache must be B's objects: %+v", objs)
	}
	if _, ok := a.tree.data()[pa.ID]; ok {
		t.Fatal("must not overwrite A's cache while loading B")
	}
}

func TestFailedOpenSetsTreeErrAndRemoveClears(t *testing.T) {
	a := newSidebarRoot(t)
	goodPath := seedConnFile(t)
	badPath := filepath.Join(t.TempDir(), "willvanish.db")
	if err := os.WriteFile(badPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.store.Add(app.ConnProfile{Name: "good", Kind: "sqlite", Path: goodPath}); err != nil {
		t.Fatal(err)
	}
	if err := a.store.Add(app.ConnProfile{Name: "bad", Kind: "sqlite", Path: badPath}); err != nil {
		t.Fatal(err)
	}
	good, bad := a.store.List()[0], a.store.List()[1]
	if err := a.openConn(good); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(badPath); err != nil {
		t.Fatal(err)
	}
	if err := a.openConn(bad); err == nil {
		t.Fatal("missing file must fail")
	}
	if a.connErrOf(bad.ID) == "" {
		t.Fatal("失败原因要记在数据源名下")
	}
	if !a.connected(good.ID) {
		t.Fatal("failed open must keep previous session")
	}
	a.removeConn(bad.ID)
	if a.connErrOf(bad.ID) != "" {
		t.Fatalf("remove of failed profile must clear residue: %q", a.connErrOf(bad.ID))
	}
	if _, ok := a.store.Get(bad.ID); ok {
		t.Fatal("bad profile must be removed")
	}
	if !a.connected(good.ID) {
		t.Fatal("good session must survive removing bad profile")
	}
}

func TestExpandRetryClearsStickyTreeErr(t *testing.T) {
	a := newSidebarRoot(t)
	path := filepath.Join(t.TempDir(), "retry.db")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.store.Add(app.ConnProfile{Name: "retry", Kind: "sqlite", Path: path}); err != nil {
		t.Fatal(err)
	}
	p := a.store.List()[0]
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	a.toggleExpandConn(p)
	if !a.tree.connExpanded(p.ID) {
		t.Fatal("toggle must expand")
	}
	// 连不上时不留错误行（树里不再写「未连接」），改为圆点变红 + 记失败原因
	if got := a.connErrOf(p.ID); got == "" {
		t.Fatal("failed expand must record the failure for the red dot")
	}
	if got := a.tree.Err[p.ID]; got != "" {
		t.Fatalf("failed expand must not write a tree error line: %q", got)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	s, err := engine.Open(engine.Profile{Kind: "sqlite", Name: "retry", DSN: path})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Open(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RunStatement(t.Context(), "CREATE TABLE recovered (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	a.toggleExpandConn(p)
	if a.tree.connExpanded(p.ID) {
		t.Fatal("second toggle must collapse")
	}
	a.toggleExpandConn(p)
	if a.tree.Err[p.ID] != "" {
		t.Fatalf("re-expand must clear sticky treeErr, got %q", a.tree.Err[p.ID])
	}
	if !a.connected(p.ID) {
		t.Fatalf("retry must open: %d sessions", len(a.session.Sessions))
	}
	a.reloadTree()
	a.loadGroupsIn(p, "")
	if got := a.tree.data()[p.ID][engine.ObjectTable]; len(got) != 1 || got[0].Name != "recovered" {
		t.Fatalf("recovered objects: %+v err=%q", got, a.tree.Err[p.ID])
	}
}

func TestTreeVersionTracksConsoleModelOnly(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	m := a.consoleMgr()
	rec, err := m.Create(prof.ID, "旧名")
	if err != nil {
		t.Fatal(err)
	}
	a.tabsChanged()
	tv := a.tabs.TreeVersion.Peek()
	// 普通标签状态变化（未改控制台列表/成员/资源标签）不应推进树版本。
	a.tabsChanged()
	if a.tabs.TreeVersion.Peek() != tv {
		t.Fatal("unchanged console model must not bump tree version")
	}
	if err := m.Rename(rec.ID, "新名"); err != nil {
		t.Fatal(err)
	}
	a.tabsChanged()
	if a.tabs.TreeVersion.Peek() == tv {
		t.Fatal("renaming a console must bump tree version")
	}
	tv = a.tabs.TreeVersion.Peek()
	if err := m.DeleteConsole(rec.ID); err != nil {
		t.Fatal(err)
	}
	a.tabsChanged()
	if a.tabs.TreeVersion.Peek() == tv {
		t.Fatal("deleting a console must bump tree version")
	}
}

type treeSchemaFake struct{ treeFakeSession }

func (f treeSchemaFake) Schemas(ctx context.Context) ([]string, error) {
	return []string{"app", "public"}, nil
}

func (f treeSchemaFake) ObjectsIn(ctx context.Context, schema string, kind engine.ObjectKind) ([]engine.DBObject, error) {
	if kind != engine.ObjectTable {
		return nil, nil
	}
	return []engine.DBObject{{Kind: kind, Name: schema + "_t", Schema: schema}}, nil
}

func TestSchemaTreeRendersSchemasThenObjects(t *testing.T) {
	a := newSidebarRoot(t)
	p := app.ConnProfile{Name: "pg", Kind: "postgres", Host: "h", Port: 5432}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	stored := a.store.List()[0]
	a.testSetSession(stored.ID, treeSchemaFake{})
	openTreeConnForTest(t, a, stored)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	for _, want := range []string{"app", "public"} {
		if !tt.HasText(want) {
			t.Fatalf("schema %q missing: %q", want, tt.Texts())
		}
	}
	// 具体数据库节点与控制台同级：不再有中间一层「数据库」虚拟文件夹。
	consoleRect, ok := tt.Find("控制台")
	if !ok {
		t.Fatalf("console group missing: %q", tt.Texts())
	}
	schemaRect, ok := tt.Find("app")
	if !ok {
		t.Fatalf("schema row missing: %q", tt.Texts())
	}
	if consoleRect.X != schemaRect.X {
		t.Fatalf("console and schema should be siblings: console x=%v schema x=%v", consoleRect.X, schemaRect.X)
	}
	// 展开 app schema → 出现它的表（测试里直接置展开态，再走两帧让懒加载完成）
	openTreeSchemaForTest(t, a, stored, "app")
	a.tabsChanged()
	tt.Frame()
	openTreeKindForTest(t, a, stored, "app", engine.ObjectTable)
	a.tabsChanged()
	tt.Frame()
	tt.Frame()
	if !tt.HasText("app_t") {
		t.Fatalf("object under schema missing: %q", tt.Texts())
	}
}

func TestQualifiedPreviewName(t *testing.T) {
	got := qualifiedName("postgres", engine.DBObject{Kind: engine.ObjectTable, Name: "t", Schema: "app"})
	if got != `"app"."t"` {
		t.Fatalf("qualified: %q", got)
	}
	if got := qualifiedName("sqlite", engine.DBObject{Name: "t"}); got != `"t"` {
		t.Fatalf("unqualified: %q", got)
	}
}
