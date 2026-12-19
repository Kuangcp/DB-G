package ui

import (
	"context"
	"errors"
	"image"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"

	_ "db-g/driver/sqlite"
)

func newSidebarRoot(t *testing.T) *root {
	t.Helper()
	a := newTestRoot()
	a.store = app.LoadStore(filepath.Join(t.TempDir(), "connections.json"))
	a.tree.MetaCache = app.NewMetaCache(filepath.Join(t.TempDir(), "meta"))
	return a
}

func seedConnFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "app.db")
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
	if _, err := s.RunStatement(t.Context(), "CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT)"); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	return path
}

func TestSidebarEmptyHint(t *testing.T) {
	a := newSidebarRoot(t)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if !tt.HasText("新建连接") {
		t.Fatalf("empty hint missing: %q", tt.Texts())
	}
}

func TestSidebarCreateConnFlow(t *testing.T) {
	path := seedConnFile(t)
	a := newSidebarRoot(t)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if err := tt.Click("新建连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.connForm.Open {
		t.Fatal("modal must open")
	}
	a.connForm.Name.Set("本地库")
	a.connForm.Path.Set(path)
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	if a.connForm.Open {
		t.Fatal("modal must close after save")
	}
	if len(a.store.List()) != 1 || a.store.List()[0].Name != "本地库" {
		t.Fatalf("store: %+v", a.store.List())
	}
	tt.Frame()
	if !tt.HasText("本地库") {
		t.Fatalf("conn row not rendered: %q", tt.Texts())
	}
}

func TestSidebarCreateConnOpensDefaultConsole(t *testing.T) {
	path := seedConnFile(t)
	a := newSidebarRoot(t)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if err := tt.Click("新建连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	a.connForm.Name.Set("本地库")
	a.connForm.Path.Set(path)
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	// 建控制台与激活都排在下一帧。
	tt.Frame()

	conns := a.store.List()
	if len(conns) != 1 {
		t.Fatalf("store: %+v", conns)
	}
	recs := a.store.ListConsoles(conns[0].ID)
	if len(recs) != 1 {
		t.Fatalf("new connection must get one default console, got %+v", recs)
	}
	if a.tabs.ActiveConsole != recs[0].ID {
		t.Fatalf("default console must be active: active=%q want=%q", a.tabs.ActiveConsole, recs[0].ID)
	}
	if !a.connected(conns[0].ID) {
		t.Fatal("new connection must be opened automatically")
	}

	// 编辑已有连接不能再多建控制台。
	a.openConnEdit(conns[0])
	a.saveConnForm()
	if got := len(a.store.ListConsoles(conns[0].ID)); got != 1 {
		t.Fatalf("editing connection must not add consoles, got %d", got)
	}

	// 复制连接不套用默认控制台逻辑。
	a.duplicateConn(conns[0])
	list := a.store.List()
	if len(list) != 2 {
		t.Fatalf("duplicate failed: %+v", list)
	}
	for _, p := range list {
		if p.ID == conns[0].ID {
			continue
		}
		if got := len(a.store.ListConsoles(p.ID)); got != 0 {
			t.Fatalf("duplicated connection must not get a console, got %d", got)
		}
	}
}

// 复制数据源要把整份连接档案带过去，尤其是内存里的明文密码：落盘时仍会加密。
func TestDuplicateConnCopiesFullProfile(t *testing.T) {
	a := newSidebarRoot(t)
	src := app.ConnProfile{
		Name: "生产", Kind: "postgres", Host: "194.0.65.5", Port: 5432,
		User: "u_brain", Password: "s3cret-pass", Database: "doctor_brain",
		Params: "sslmode=disable", TLS: true, TLSCA: filepath.Join(t.TempDir(), "ca.pem"), TLSInsecure: true,
		KeySep: "::", QueryTimeout: 12, GuardBlock: true, AIContextStrict: true,
		Tags:    []app.ConnTag{{Label: "prod", Color: "red"}},
		Options: map[string]string{"endpoint": "http://x"},
		Secrets: map[string]string{"token": "secret"},
	}
	if err := a.store.Add(src); err != nil {
		t.Fatal(err)
	}
	conns := a.store.List()
	src = conns[len(conns)-1]
	a.duplicateConn(src)

	var dup app.ConnProfile
	for _, p := range a.store.List() {
		if p.ID != src.ID {
			dup = p
		}
	}
	if dup.ID == "" {
		t.Fatal("duplicate missing")
	}
	want := src
	want.ID, want.Name, want.LastUsedAt = dup.ID, dup.Name, 0
	want.Secrets = nil
	if !reflect.DeepEqual(want, dup) {
		t.Fatalf("duplicate must copy the whole profile:\nwant %+v\n got %+v", want, dup)
	}

	// 重启后密码必须能从 vault 解出来，而不是只剩密文。
	reloaded := app.LoadStore(a.store.Path())
	got, ok := reloaded.Get(dup.ID)
	if !ok || got.Password != src.Password {
		t.Fatalf("duplicated password not persisted: %+v", got)
	}
}

func TestSidebarCreateConnValidation(t *testing.T) {
	a := newSidebarRoot(t)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if err := tt.Click("新建连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	a.connForm.Name.Set("无路径")
	a.connForm.Path.Set(filepath.Join(t.TempDir(), "missing.db"))
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	if !a.connForm.Open || a.connForm.Err == "" {
		t.Fatalf("invalid form must stay open with error: open=%v err=%q", a.connForm.Open, a.connForm.Err)
	}
	if len(a.store.List()) != 0 {
		t.Fatal("invalid form must not persist")
	}
}

func TestOpenConnAndRunEndToEnd(t *testing.T) {
	path := seedConnFile(t)
	a := newSidebarRoot(t)
	p := app.ConnProfile{Name: "本地库", Kind: "sqlite", Path: path}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	stored := a.store.List()[0]
	if err := a.openConn(stored); err != nil {
		t.Fatal(err)
	}
	if !a.connected(stored.ID) {
		t.Fatal("openConn must install a session")
	}
	// 没有控制台时顶栏退回「最近用过的」那个数据源
	if got := a.activeConnName(); got != "本地库" {
		t.Fatalf("activeConnName=%q", got)
	}
	if act, ok := a.store.Active(); !ok || act.ID != stored.ID {
		t.Fatalf("active: %+v %v", act, ok)
	}
	a.setActiveText("SELECT name FROM users")
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	a.setSelection(0, len([]rune("SELECT name FROM users")))
	a.runSQL()
	for range 200 {
		if a.con.Result() != nil || a.con.Err() != "" {
			break
		}
		tt.Frame()
	}
	if a.con.Err() != "" {
		t.Fatalf("exec err: %s", a.con.Err())
	}
	if a.con.Result() == nil {
		t.Fatal("expected result")
	}
}

func TestOpenConnFailureKeepsState(t *testing.T) {
	a := newSidebarRoot(t)
	if err := a.store.Add(app.ConnProfile{Name: "good", Kind: "sqlite", Path: seedConnFile(t)}); err != nil {
		t.Fatal(err)
	}
	good := a.store.List()[0]
	if err := a.openConn(good); err != nil {
		t.Fatal(err)
	}
	bad := app.ConnProfile{Name: "bad", Kind: "sqlite", Path: filepath.Join(t.TempDir(), "gone.db")}
	if err := a.openConn(bad); err == nil {
		t.Fatal("missing file must fail")
	}
	if len(a.toasts.Queue) != 1 {
		t.Fatalf("打开失败应排队一条浮窗提示: %v", a.toasts.Queue)
	}
	if len(a.session.Sessions) != 1 || !a.connected(good.ID) {
		t.Fatalf("failed open must keep previous session: %d", len(a.session.Sessions))
	}
	if got := a.connErrOf(bad.ID); got == "" {
		t.Fatal("失败原因要记在该数据源名下（圆点变红）")
	}
}

func TestRemoveActiveConnClearsSession(t *testing.T) {
	a := newSidebarRoot(t)
	p := app.ConnProfile{Name: "临时", Kind: "sqlite", Path: seedConnFile(t)}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	stored := a.store.List()[0]
	if err := a.openConn(stored); err != nil {
		t.Fatal(err)
	}
	a.removeConn(stored.ID)
	if len(a.session.Sessions) != 0 {
		t.Fatalf("删除连接应关掉会话: %d", len(a.session.Sessions))
	}
	if _, ok := a.store.Get(stored.ID); ok {
		t.Fatal("profile must be removed")
	}
}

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

// 编辑、复制、删除、刷新元数据后侧栏必须立即重建，而不是等下一次别的事件。
func TestSidebarRefreshesAfterConnMutations(t *testing.T) {
	a := newSidebarRoot(t)
	p := addConn(t, a, "原库")
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()

	edited := p
	edited.Name = "改名库"
	a.openConnEdit(edited)
	a.saveConnForm()
	tt.Frame()
	if !tt.HasText("改名库") {
		t.Fatalf("编辑连接后侧栏未刷新: %q", tt.Texts())
	}

	a.duplicateConn(edited)
	tt.Frame()
	dupName := locales.ConnDupName("改名库")
	if !tt.HasText(dupName) {
		t.Fatalf("复制连接后侧栏未刷新: %q", tt.Texts())
	}

	var dup app.ConnProfile
	for _, q := range a.store.List() {
		if q.Name == dupName {
			dup = q
		}
	}
	if dup.ID == "" {
		t.Fatalf("duplicated connection missing")
	}
	a.removeConn(dup.ID)
	tt.Frame()
	if tt.HasText(dupName) {
		t.Fatalf("删除连接后侧栏未刷新: %q", tt.Texts())
	}

	before := a.session.ConnVersion.Get()
	if err := tt.RightClick("改名库"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem(locales.ConnRefreshMeta()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.session.ConnVersion.Get() == before {
		t.Fatal("刷新元数据后必须重建侧栏")
	}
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

func TestSidebarMySQLConnFlow(t *testing.T) {
	a := newSidebarRoot(t)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if err := tt.Click("新建连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("MySQL"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.connForm.Kind != "mysql" {
		t.Fatalf("kind toggle: %q", a.connForm.Kind)
	}
	a.connForm.Name.Set("远程库")
	a.connForm.DB.Set("app")
	a.connForm.Host.Set("10.0.0.1")
	a.connForm.Port.Set("3306")
	a.connForm.User.Set("root")
	a.connForm.Pass.Set("secret")
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	if a.connForm.Open {
		t.Fatalf("save must close modal: %s", a.connForm.Err)
	}
	stored := a.store.List()
	if len(stored) != 1 {
		t.Fatalf("store: %+v", stored)
	}
	p := stored[0]
	if p.Kind != "mysql" || p.Host != "10.0.0.1" || p.Port != 3306 || p.User != "root" || p.Password != "secret" || p.Database != "app" {
		t.Fatalf("stored: %+v", p)
	}
	tt.Frame()
	if err := tt.RightClick("远程库"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("编辑"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.connForm.Open || a.connForm.Kind != "mysql" || a.connForm.Host.Get() != "10.0.0.1" || a.connForm.Port.Get() != "3306" || a.connForm.Pass.Get() != "secret" {
		t.Fatalf("edit refill: kind=%q host=%q port=%q pass=%q", a.connForm.Kind, a.connForm.Host.Get(), a.connForm.Port.Get(), a.connForm.Pass.Get())
	}
}

func TestOpenConnMySQLProfileFields(t *testing.T) {
	var captured engine.Profile
	engine.Register("mysql", engine.DriverMeta{Label: "MySQL"}, func(p engine.Profile) (engine.Session, error) {
		captured = p
		return treeFakeSession{}, nil
	})
	a := newSidebarRoot(t)
	p := app.ConnProfile{
		ID: "m1", Name: "远程", Kind: "mysql",
		Host: "db.local", Port: 3307, User: "u", Password: "pw", Database: "app",
	}
	if err := a.openConn(p); err != nil {
		t.Fatal(err)
	}
	if captured.Kind != "mysql" || captured.Name != "远程" || captured.Host != "db.local" || captured.Port != 3307 ||
		captured.User != "u" || captured.Password != "pw" || captured.Database != "app" {
		t.Fatalf("profile mapping: %+v", captured)
	}
	if !a.connected(p.ID) {
		t.Fatal("openConn must install session")
	}
}

func TestSidebarConsolesListOpenState(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	m := a.consoleMgr()
	if _, err := m.Create(prof.ID, "开着的"); err != nil {
		t.Fatal(err)
	}
	closed, _ := m.Create(prof.ID, "关掉的")
	_ = m.CloseConsole(closed.ID)
	a.tree.setConnExpanded(prof.ID, true)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if !tt.HasText("开着的") || !tt.HasText("关掉的") {
		t.Fatalf("consoles missing: %q", tt.Texts())
	}
}

func TestSidebarReopenClosedConsole(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	m := a.consoleMgr()
	rec, _ := m.Create(prof.ID, "草稿")
	m.SetText(rec.ID, "SELECT 5")
	_ = m.Flush(rec.ID)
	_ = m.CloseConsole(rec.ID)
	a.tree.setConnExpanded(prof.ID, true)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if err := tt.Click("草稿"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !m.IsOpen(rec.ID) {
		t.Fatal("clicking a closed console must reopen it")
	}
	if got := a.activeText(); got != "SELECT 5" {
		t.Fatalf("buffer after reopen: %q", got)
	}
}

func TestSidebarCreateConsoleWithoutConnection(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	if len(a.session.Sessions) != 0 {
		t.Fatal("precondition: not connected")
	}
	a.tree.setConnExpanded(prof.ID, true)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if err := tt.Click("新建控制台"); err != nil {
		t.Fatal("must be clickable without a connection:", err)
	}
	if len(a.consoleMgr().ConsolesOf(prof.ID)) != 1 {
		t.Fatal("console must be created without connecting")
	}
}

func TestRemoveConnDeletesConsoleFiles(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	rec, _ := a.consoleMgr().Create(prof.ID, "c")
	files := app.ConsoleFiles{Dir: a.store.ConsolesDir(), Store: a.store}
	if err := files.Write(rec.ID, "SELECT 1"); err != nil {
		t.Fatal(err)
	}
	a.removeConn(prof.ID)
	if files.Exists(rec.ID) {
		t.Fatal(".sql must be removed with the connection")
	}
	if len(a.consoleMgr().Open()) != 0 {
		t.Fatal("tabs must be gone")
	}
	if a.tabs.ActiveConsole != "" {
		t.Fatalf("active console must clear: %q", a.tabs.ActiveConsole)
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

func TestSidebarRenameConsoleFlow(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	m := a.consoleMgr()
	rec, _ := m.Create(prof.ID, "旧名")
	a.tree.setConnExpanded(prof.ID, true)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if err := tt.RightClick("旧名"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("重命名…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("重命名控制台") {
		t.Fatalf("rename modal missing: %q", tt.Texts())
	}
	a.modal.Text.Set("新名")
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got, _ := a.store.GetConsole(rec.ID); got.Name != "新名" {
		t.Fatalf("renamed: %+v", got)
	}
	if !tt.HasText("新名") || tt.HasText("旧名") {
		t.Fatalf("sidebar/tab not refreshed: %q", tt.Texts())
	}
}

func TestSidebarDeleteConsoleFlow(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	m := a.consoleMgr()
	rec, _ := m.Create(prof.ID, "要删的")
	files := app.ConsoleFiles{Dir: a.store.ConsolesDir(), Store: a.store}
	if err := files.Write(rec.ID, "SELECT 1"); err != nil {
		t.Fatal(err)
	}
	a.tree.setConnExpanded(prof.ID, true)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if err := tt.RightClick("要删的"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("删除…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := a.store.GetConsole(rec.ID); ok {
		t.Fatal("console must be deleted")
	}
	if files.Exists(rec.ID) {
		t.Fatal(".sql must be deleted")
	}
	if a.tabs.ActiveConsole != "" {
		t.Fatalf("active must clear: %q", a.tabs.ActiveConsole)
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

func TestConnFormLeftRightNav(t *testing.T) {
	a := newSidebarRoot(t)
	tt := newRootTester(t, a, 1400, 900)
	tt.Frame()
	if err := tt.Click("新建连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, label := range []string{"SQLite", "MySQL", "PostgreSQL", "ClickHouse"} {
		if !tt.HasText(label) {
			t.Fatalf("kind nav missing %q: %q", label, tt.Texts())
		}
	}
	if err := tt.Click("PostgreSQL"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.connForm.Kind != "postgres" {
		t.Fatalf("kind: %q", a.connForm.Kind)
	}
	if a.connForm.Port.Get() != "5432" {
		t.Fatalf("default port must follow the kind: %q", a.connForm.Port.Get())
	}
	if !tt.HasText("PostgreSQL 连接") {
		t.Fatalf("right pane title missing: %q", tt.Texts())
	}
	// 切到 ClickHouse：端口仍跟随新默认值
	if err := tt.Click("ClickHouse"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.connForm.Port.Get() != "9000" {
		t.Fatalf("clickhouse default port: %q", a.connForm.Port.Get())
	}
}

func TestConnKindIcons(t *testing.T) {
	seen := map[style.Color]bool{}
	for _, m := range connKindMetas() {
		icon := connKindIcon(m.Kind)
		if icon == nil {
			t.Fatalf("icon missing for %q", m.Kind)
		}
		// ui.Icon 按字号定高、按 viewBox 比例定宽：viewBox 不是正方形，这一行图标就窄一截，
		// 侧栏/新建连接里图标后的文字跟着错位。
		if w, h := icon.Size(); w != h {
			t.Fatalf("%q icon viewBox must be square, got %vx%v", m.Kind, w, h)
		}
		col := connKindColor(m.Kind)
		if seen[col] {
			t.Fatalf("duplicate brand color for %q", m.Kind)
		}
		seen[col] = true
	}
	if connKindIcon("oracle") != nil {
		t.Fatal("unknown kind must have no icon")
	}
}

// 新增数据源的 SVG 路径必须真的画出图形（路径写坏时 icon 仍非 nil）。
func TestAliasKindIconsPaint(t *testing.T) {
	labels := map[string]string{
		"mariadb": "MariaDB", "tidb": "TiDB", "timescaledb": "TimescaleDB",
		"neon": "Neon", "supabase": "Supabase", "duckdb": "DuckDB",
	}
	for kind := range labels {
		col := connKindColor(kind)
		icon := connKindIcon(kind)
		tt := newTester(t, func() {
			ui.Column().Style(style.Width(96), style.Height(96), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
				ui.Icon(icon).Style(style.FontSize(64), style.TextColor(col))
			})
		}, 96, 96)
		tt.Frame()
		if !rectHasColor(tt.Image(), ui.Rect{X: 0, Y: 0, W: 96, H: 96}, col) {
			t.Fatalf("%s icon did not paint brand color", kind)
		}
	}
}

// 数据源图标在行内必须等宽，否则图标后的文字在不同类型之间左右跳。
func TestConnKindIconRowsAlign(t *testing.T) {
	metas := connKindMetas()
	tt := newTester(t, func() {
		ui.Column().Style(style.Width(400)).Children(func() {
			for _, m := range metas {
				sideNavRow(m.Label, connKindIcon(m.Kind), connKindColor(m.Kind), false)
			}
		})
	}, 400, 400)
	tt.Frame()
	first, ok := tt.Find(metas[0].Label)
	if !ok {
		t.Fatalf("label %q not found", metas[0].Label)
	}
	want := first.X
	for _, m := range metas[1:] {
		r, ok := tt.Find(m.Label)
		if !ok {
			t.Fatalf("label %q not found", m.Label)
		}
		if r.X != want {
			t.Fatalf("%q label x = %v, want %v (icon widths differ)", m.Label, r.X, want)
		}
	}
}

// rectHasColor 在矩形里找是否有指定颜色（用于确认品牌图标真的画出来了）。
func rectHasColor(img *image.RGBA, r ui.Rect, want style.Color) bool {
	x0, y0 := int(r.X), int(r.Y)
	x1, y1 := int(r.X+r.W), int(r.Y+r.H)
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x1 > img.Bounds().Dx() {
		x1 = img.Bounds().Dx()
	}
	if y1 > img.Bounds().Dy() {
		y1 = img.Bounds().Dy()
	}
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			if c.R == want.R && c.G == want.G && c.B == want.B {
				return true
			}
		}
	}
	return false
}

func rectHasColorNear(img *image.RGBA, r ui.Rect, want style.Color, tol int) bool {
	x0, y0 := max(int(r.X), 0), max(int(r.Y), 0)
	x1, y1 := min(int(r.X+r.W), img.Bounds().Dx()), min(int(r.Y+r.H), img.Bounds().Dy())
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			if math.Abs(float64(c.R)-float64(want.R)) <= float64(tol) && math.Abs(float64(c.G)-float64(want.G)) <= float64(tol) && math.Abs(float64(c.B)-float64(want.B)) <= float64(tol) {
				return true
			}
		}
	}
	return false
}

func TestSidebarFolderTreeAndIndent(t *testing.T) {
	path := seedConnFile(t)
	a := newSidebarRoot(t)
	root, err := a.store.AddFolder("生产", "")
	if err != nil {
		t.Fatal(err)
	}
	sub, err := a.store.AddFolder("订单", root.ID)
	if err != nil {
		t.Fatal(err)
	}
	p := app.ConnProfile{Name: "订单库", Kind: "sqlite", Path: path, FolderID: sub.ID}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	for _, want := range []string{"生产", "订单", "订单库"} {
		if !tt.HasText(want) {
			t.Fatalf("folder tree missing %q: %q", want, tt.Texts())
		}
	}
	rootRect, _ := tt.Find("生产")
	subRect, _ := tt.Find("订单")
	connRect, _ := tt.Find("订单库")
	if !(subRect.X > rootRect.X && connRect.X > subRect.X) {
		t.Fatalf("indent not applied: root=%v sub=%v conn=%v", rootRect, subRect, connRect)
	}
	// 连接名左边应该能看到品牌色图标。
	iconArea := ui.Rect{X: connRect.X - 44, Y: connRect.Y, W: 44, H: connRect.H}
	if !rectHasColor(tt.Image(), iconArea, connKindColor("sqlite")) {
		t.Fatalf("sqlite brand icon not painted in %v", iconArea)
	}

	// 收起根文件夹后，子文件夹和连接都不可见。
	if err := tt.Click("收起 生产"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("订单") || tt.HasText("订单库") {
		t.Fatalf("collapsed folder still shows children: %q", tt.Texts())
	}
	if err := tt.Click("展开 生产"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("订单库") {
		t.Fatalf("expanded folder must show connection: %q", tt.Texts())
	}
}

func TestSidebarFolderCreateRenameDelete(t *testing.T) {
	path := seedConnFile(t)
	a := newSidebarRoot(t)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()

	if err := tt.Click("新建文件夹"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	a.modal.FolderText.Set("生产")
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	folders := a.store.Folders()
	if len(folders) != 1 || folders[0].Name != "生产" {
		t.Fatalf("folder not created: %+v", folders)
	}
	if !tt.HasText("生产") {
		t.Fatalf("folder row missing: %q", tt.Texts())
	}

	// 往文件夹里放一个连接，删除文件夹后连接应留在根级。
	p := app.ConnProfile{Name: "订单库", Kind: "sqlite", Path: path, FolderID: folders[0].ID}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	if err := tt.RightClick("生产"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("重命名…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	a.modal.FolderText.Set("线上")
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := a.store.Folders(); len(got) != 1 || got[0].Name != "线上" {
		t.Fatalf("folder not renamed: %+v", got)
	}

	if err := tt.RightClick("线上"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("删除…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("删除"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(a.store.Folders()) != 0 {
		t.Fatalf("folder not deleted: %+v", a.store.Folders())
	}
	stored := a.store.List()
	if len(stored) != 1 || stored[0].FolderID != "" {
		t.Fatalf("connection must move to root: %+v", stored)
	}
	if !tt.HasText("订单库") {
		t.Fatalf("connection disappeared after folder delete: %q", tt.Texts())
	}
}

func TestSidebarConnFormFolderSelect(t *testing.T) {
	path := seedConnFile(t)
	a := newSidebarRoot(t)
	f, err := a.store.AddFolder("生产", "")
	if err != nil {
		t.Fatal(err)
	}
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if err := tt.Click("新建连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.Find(locales.ConnFormLocation()); !ok {
		t.Fatalf("folder select missing in conn form: %q", tt.Texts())
	}
	a.connForm.Name.Set("订单库")
	a.connForm.Path.Set(path)
	a.connForm.Folder.Set(f.ID)
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	stored := a.store.List()
	if len(stored) != 1 || stored[0].FolderID != f.ID {
		t.Fatalf("connection folder not saved: %+v", stored)
	}
	folderRect, _ := tt.Find("生产")
	connRect, _ := tt.Find("订单库")
	if connRect.X <= folderRect.X {
		t.Fatalf("connection under folder must be indented: folder=%v conn=%v", folderRect, connRect)
	}
}

func TestConnFormFolderSelectChoosesFolder(t *testing.T) {
	a := newSidebarRoot(t)
	root, _ := a.store.AddFolder("生产", "")
	sub, err := a.store.AddFolder("订单", root.ID)
	if err != nil {
		t.Fatal(err)
	}
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if err := tt.Click("新建连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// 打开「位置」下拉，选嵌套文件夹（唯一标签，避免和侧栏的「订单」混淆）。
	if err := tt.Click("根目录"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("生产 / 订单"); err != nil {
		t.Fatalf("choose folder: %v (texts %q)", err, tt.Texts())
	}
	tt.Frame()
	if a.connForm.Folder.Get() != sub.ID {
		t.Fatalf("folder select = %q, want %q", a.connForm.Folder.Get(), sub.ID)
	}
	p, err := a.connFormProfile()
	if err != nil {
		t.Fatal(err)
	}
	if p.FolderID != sub.ID {
		t.Fatalf("profile folder = %q", p.FolderID)
	}
}

// dragRow 按住 Ctrl 从 from 拖到 to 的指定纵向位置（相对文本矩形）。
func dragRowCtrl(tt *testRootTester, from, to ui.Rect, toY float32) {
	tt.HoldModifiers(ui.Ctrl)
	tt.Frame()
	sx, sy := from.X+from.W/2, from.Y+from.H/2
	tx := to.X + to.W/2
	tt.Press(sx, sy)
	// Tester 的 Press 不带修饰键（真实窗口的按下事件会带上 Ctrl）。
	// 按下后重新按住 Ctrl，让下一帧把行接成拖拽源，再移动。
	tt.HoldModifiers(ui.Ctrl)
	tt.Frame()
	for k := 1; k <= 4; k++ {
		f := float32(k) / 4
		tt.Move(sx+(tx-sx)*f, sy+(toY-sy)*f)
	}
	tt.Release(tx, toY)
	tt.Frame()
	tt.HoldModifiers(0)
	tt.Frame()
}

func TestSidebarDragFolderRequiresCtrl(t *testing.T) {
	a := newSidebarRoot(t)
	fa, _ := a.store.AddFolder("A", "")
	fb, _ := a.store.AddFolder("B", "")
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	ra, _ := tt.Find("A")
	rb, _ := tt.Find("B")

	// 不按 Ctrl：普通拖动不应改变结构。
	sx, sy := rb.X+rb.W/2, rb.Y+rb.H/2
	tx, ty := ra.X+ra.W/2, ra.Y+ra.H/2
	tt.Press(sx, sy)
	tt.Move(tx, ty)
	tt.Release(tx, ty)
	tt.Frame()
	if got, _ := folderByID(t, a, fb.ID); got.ParentID != "" {
		t.Fatalf("drag without Ctrl moved folder: %+v", got)
	}

	// 按住 Ctrl 拖到 A 中间：B 移入 A。
	dragRowCtrl(tt, rb, ra, ra.Y+ra.H/2)
	got, _ := folderByID(t, a, fb.ID)
	if got.ParentID != fa.ID {
		t.Fatalf("Ctrl+drag into folder: %+v", got)
	}
}

func folderByID(t *testing.T, a *root, id string) (app.ConnFolder, bool) {
	t.Helper()
	for _, f := range a.store.Folders() {
		if f.ID == id {
			return f, true
		}
	}
	return app.ConnFolder{}, false
}

func TestSidebarDragSortConnections(t *testing.T) {
	dir := t.TempDir()
	a := newSidebarRoot(t)
	mk := func(name, file string) string {
		path := filepath.Join(dir, file)
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		p := app.ConnProfile{Name: name, Kind: "sqlite", Path: path}
		if err := a.store.Add(p); err != nil {
			t.Fatal(err)
		}
		return a.store.List()[len(a.store.List())-1].ID
	}
	mk("Alpha", "a.db")
	beta := mk("Beta", "b.db")
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	ra, _ := tt.Find("Alpha")
	rb, _ := tt.Find("Beta")

	// 拖 Beta 到 Alpha 的上沿：插到前面。
	dragRowCtrl(tt, rb, ra, ra.Y+1)
	list := a.store.List()
	if len(list) != 2 || list[0].ID != beta {
		t.Fatalf("sort connections: %+v", list)
	}
	rb2, _ := tt.Find("Beta")
	ra2, _ := tt.Find("Alpha")
	if rb2.Y >= ra2.Y {
		t.Fatalf("rendered order: Beta.Y=%v Alpha.Y=%v", rb2.Y, ra2.Y)
	}
}

func TestSidebarDragSortFolders(t *testing.T) {
	a := newSidebarRoot(t)
	if _, err := a.store.AddFolder("A", ""); err != nil {
		t.Fatal(err)
	}
	fb, _ := a.store.AddFolder("B", "")
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	ra, _ := tt.Find("A")
	rb, _ := tt.Find("B")
	dragRowCtrl(tt, rb, ra, ra.Y+1)
	folders := a.store.Folders()
	if len(folders) != 2 || folders[0].ID != fb.ID {
		t.Fatalf("sort folders: %+v", folders)
	}
}

func TestSidebarDragFolderCycleRejected(t *testing.T) {
	a := newSidebarRoot(t)
	fa, _ := a.store.AddFolder("A", "")
	fb, err := a.store.AddFolder("B", fa.ID)
	if err != nil {
		t.Fatal(err)
	}
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	ra, _ := tt.Find("A")
	rb, _ := tt.Find("B")
	// 把 A 拖进自己的子文件夹 B：必须拒绝，A 仍在根、B 仍是 A 的子级。
	dragRowCtrl(tt, ra, rb, rb.Y+rb.H/2)
	gotA, _ := folderByID(t, a, fa.ID)
	gotB, _ := folderByID(t, a, fb.ID)
	if gotA.ParentID != "" || gotB.ParentID != fa.ID {
		t.Fatalf("cycle drop changed tree: A=%+v B=%+v", gotA, gotB)
	}
}

func TestSidebarFolderRowClickToggles(t *testing.T) {
	path := seedConnFile(t)
	a := newSidebarRoot(t)
	f, err := a.store.AddFolder("生产", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.store.Add(app.ConnProfile{Name: "订单库", Kind: "sqlite", Path: path, FolderID: f.ID}); err != nil {
		t.Fatal(err)
	}
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if err := tt.Click("生产"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("订单库") {
		t.Fatalf("clicking folder row should collapse it: %q", tt.Texts())
	}
	if err := tt.Click("生产"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("订单库") {
		t.Fatalf("clicking folder row again should expand: %q", tt.Texts())
	}
}

func TestConnPasswordEyeTogglesPlaintext(t *testing.T) {
	a := newSidebarRoot(t)
	a.openNewConnForm("")
	a.connForm.Kind = "mysql"
	a.connForm.Pass.Set("s3cret")
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if a.connForm.ShowPass {
		t.Fatal("密码默认应隐藏")
	}
	eye, ok := tt.Find(locales.ConnFormShowPassword())
	if !ok {
		t.Fatalf("eye button missing: %q", tt.Texts())
	}
	pw, ok := tt.AccessByRole(ui.RoleTextField, locales.ConnFormPassword())
	if !ok {
		t.Fatalf("password field missing: %q", tt.Texts())
	}
	if eye.Y < pw.Bounds.Y || eye.Y+eye.H > pw.Bounds.Y+pw.Bounds.H ||
		eye.X < pw.Bounds.X || eye.X+eye.W > pw.Bounds.X+pw.Bounds.W {
		t.Fatalf("eye not inside password field: eye=%v field=%v", eye, pw.Bounds)
	}
	user, ok := tt.AccessByRole(ui.RoleTextField, locales.ConnFormUser())
	if !ok {
		t.Fatalf("user field missing: %q", tt.Texts())
	}
	// 密码框内部右侧保留眼睛按钮的空间，可访问宽度略小；外框两列等宽。
	if pw.Bounds.W < user.Bounds.W*0.9 || pw.Bounds.W > user.Bounds.W {
		t.Fatalf("user/password widths should match: user=%v password=%v", user.Bounds, pw.Bounds)
	}
	if err := tt.Click(locales.ConnFormShowPassword()); err != nil {
		t.Fatalf("密码框右侧应有显示密码按钮: %v", err)
	}
	tt.Frame()
	if !a.connForm.ShowPass {
		t.Fatal("点击眼睛后应显示明文")
	}
	if err := tt.Click(locales.ConnFormHidePassword()); err != nil {
		t.Fatalf("显示后按钮应变为隐藏密码: %v", err)
	}
	tt.Frame()
	if a.connForm.ShowPass {
		t.Fatal("再次点击后应恢复隐藏")
	}
}

// TLS 是所有网络数据源的通用连接选项；本地 SQLite 不显示。
func TestConnFormTLSFields(t *testing.T) {
	a := newSidebarRoot(t)
	tt := newRootTester(t, a, 1400, 900)
	tt.Frame()
	if err := tt.Click("新建连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText(locales.ConnFormSSL()) {
		t.Fatal("sqlite must not show TLS options")
	}
	if err := tt.Click("PostgreSQL"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.connForm.TLSOpen {
		t.Fatal("TLS section must start collapsed")
	}
	if tt.HasText(locales.ConnFormSSL()) || tt.HasText(locales.ConnFormSSLInsecure()) {
		t.Fatal("collapsed TLS section must hide its fields")
	}
	if !tt.HasText(locales.ConnFormSSLSection()) {
		t.Fatalf("TLS section header missing: %q", tt.Texts())
	}
	if err := tt.Click(locales.ConnFormSSLSection()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, label := range []string{locales.ConnFormSSL(), locales.ConnFormSSLInsecure()} {
		if !tt.HasText(label) {
			t.Fatalf("postgres TLS option missing after expand %q: %q", label, tt.Texts())
		}
	}
	if err := tt.Click("rqlite"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.connForm.Kind != "rqlite" || a.connForm.Port.Get() != "4001" {
		t.Fatalf("rqlite form: kind=%q port=%q", a.connForm.Kind, a.connForm.Port.Get())
	}
	if tt.HasText(locales.ConnFormDatabase()) {
		t.Fatal("rqlite has a single database; DB input must be hidden")
	}
	if !tt.HasText(locales.ConnFormSSL()) {
		t.Fatal("rqlite must show TLS options")
	}
}

func TestConnFormTLSProfile(t *testing.T) {
	a := newSidebarRoot(t)
	a.connForm.Kind = "rqlite"
	a.connForm.Name.Set("dev")
	a.connForm.Host.Set("localhost")
	a.connForm.Port.Set("4001")
	a.connForm.TLS.Set(true)
	a.connForm.TLSCA.Set("/tmp/ca.pem")
	a.connForm.TLSInsecure.Set(true)
	p, err := a.connFormProfile()
	if err != nil {
		t.Fatal(err)
	}
	if !p.TLS || p.TLSCA != "/tmp/ca.pem" || !p.TLSInsecure {
		t.Fatalf("profile TLS: %+v", p)
	}
	ep := engineProfile(p)
	if !ep.TLS || ep.TLSCA != "/tmp/ca.pem" || !ep.TLSInsecure {
		t.Fatalf("engine profile TLS: %+v", ep)
	}
}

// 新建连接的类型顺序：rqlite 紧跟 SQLite，避免排在 ClickHouse 之后。
func TestConnKindOrder(t *testing.T) {
	var kinds []string
	for _, m := range connKindMetas() {
		kinds = append(kinds, m.Kind)
	}
	want := []string{
		"sqlite", "rqlite", "mysql", "mariadb", "tidb",
		"postgres", "timescaledb", "neon", "supabase", "clickhouse",
	}
	if len(kinds) < len(want) {
		t.Fatalf("kinds: %v", kinds)
	}
	for i, k := range want {
		if kinds[i] != k {
			t.Fatalf("kind order = %v, want prefix %v", kinds, want)
		}
	}
}

func TestParamsPlaceholderFamilies(t *testing.T) {
	cases := map[string]string{
		"mysql":       locales.ParamsMySQL(),
		"mariadb":     locales.ParamsMySQL(),
		"tidb":        locales.ParamsMySQL(),
		"postgres":    locales.ParamsPostgres(),
		"timescaledb": locales.ParamsPostgres(),
		"neon":        locales.ParamsPostgres(),
		"supabase":    locales.ParamsPostgres(),
		"clickhouse":  locales.ParamsClickHouse(),
		"rqlite":      locales.ParamsRqlite(),
		"redis":       locales.ParamsRedis(),
	}
	for kind, want := range cases {
		if got := paramsPlaceholder(kind); got != want {
			t.Errorf("paramsPlaceholder(%q) = %q, want %q", kind, got, want)
		}
	}
}

func TestSidebarFolderModalEnterSaves(t *testing.T) {
	a := newSidebarRoot(t)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()

	if err := tt.Click("新建文件夹"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	a.modal.FolderText.Set("生产")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := a.store.Folders(); len(got) != 1 || got[0].Name != "生产" {
		t.Fatalf("Enter must create folder: %+v", got)
	}
	if a.modal.FolderKind != "" {
		t.Fatalf("Enter must close the folder modal: %q", a.modal.FolderKind)
	}

	// 空名字按 Enter 只报错，弹窗不关。
	if err := tt.Click("新建文件夹"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	a.modal.FolderText.Set("  ")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.modal.FolderKind != "new" || a.modal.FolderErr == "" {
		t.Fatalf("empty name: kind=%q err=%q", a.modal.FolderKind, a.modal.FolderErr)
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	// 重命名也遵循同一个 Enter 惯例。
	if err := tt.RightClick("生产"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("重命名…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	a.modal.FolderText.Set("线上")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := a.store.Folders(); len(got) != 1 || got[0].Name != "线上" {
		t.Fatalf("Enter must rename folder: %+v", got)
	}
}

func TestSidebarConnDotClearsScrollbar(t *testing.T) {
	a := newSidebarRoot(t)
	path := seedConnFile(t)
	var first app.ConnProfile
	for i := range 20 {
		p := app.ConnProfile{Name: "conn-" + string(rune('a'+i)), Kind: "sqlite", Path: path}
		if err := a.store.Add(p); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = a.store.List()[0]
		}
	}
	if err := a.openConn(first); err != nil {
		t.Fatal(err)
	}
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	dot, ok := tt.Find("●")
	if !ok {
		t.Fatalf("connection dot missing: %q", tt.Texts())
	}
	if limit := a.sidebarWidth.Get() - sidebarScrollbarWidth; dot.X+dot.W > limit {
		t.Fatalf("connection dot overlaps scrollbar: dot right=%v sidebar=%v", dot.X+dot.W, a.sidebarWidth.Get())
	}
}

func TestConnFormSaveButtonStaysInsideWindow(t *testing.T) {
	a := newSidebarRoot(t)
	tt := newRootTester(t, a, 1280, 800)
	tt.Frame()
	if err := tt.Click("新建连接"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("PostgreSQL"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	check := func() {
		t.Helper()
		save, ok := tt.Find(locales.CommonSave())
		if !ok {
			t.Fatalf("save button missing: %q", tt.Texts())
		}
		if save.Y < 0 || save.Y+save.H > 800 {
			t.Fatalf("save button outside window: y=%v h=%v", save.Y, save.H)
		}
	}
	check()
	if err := tt.Click(locales.ConnFormSSLSection()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	check()
}

func TestSidebarFolderCollapsePersists(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "connections.json")
	a := newRootWithStore(storePath)
	f, err := a.store.AddFolder("生产", "")
	if err != nil {
		t.Fatal(err)
	}
	a.toggleFolder(f.ID)
	if got := a.store.CollapsedFolders(); len(got) != 1 || got[0] != f.ID {
		t.Fatalf("collapse not saved: %v", got)
	}
	b := newRootWithStore(storePath)
	if !b.tree.FolderCollapsed[f.ID] {
		t.Fatal("collapse state not restored after reload")
	}
	b.toggleFolder(f.ID)
	c := newRootWithStore(storePath)
	if c.tree.FolderCollapsed[f.ID] {
		t.Fatal("expand state not restored after reload")
	}
}

// 「位置」下拉与名称输入框同一行，且在名称左侧：省下一行垂直空间。
func TestConnFormLocationBesideName(t *testing.T) {
	a := newSidebarRoot(t)
	if _, err := a.store.AddFolder("生产", ""); err != nil {
		t.Fatal(err)
	}
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if err := tt.Click("新建连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// 位置选择器只是控件（不再画「位置」文字），按无障碍标签找。
	loc, ok := tt.AccessByRole(ui.RolePopUpButton, locales.ConnFormLocation())
	if !ok {
		t.Fatalf("找不到位置选择器: %v", tt.Texts())
	}
	name, ok := tt.AccessByRole(ui.RoleTextField, locales.ConnFormName())
	if !ok {
		t.Fatalf("找不到名称输入框: %v", tt.Texts())
	}
	if dy := loc.Bounds.Y - name.Bounds.Y; dy < -8 || dy > 8 {
		t.Fatalf("位置应与名称同一行: loc.y=%v name.y=%v", loc.Bounds.Y, name.Bounds.Y)
	}
	if loc.Bounds.X+loc.Bounds.W > name.Bounds.X {
		t.Fatalf("位置应在名称左侧: loc=[%v,%v] name.x=%v",
			loc.Bounds.X, loc.Bounds.X+loc.Bounds.W, name.Bounds.X)
	}
	// 表单列的左缘：其他输入框的 X。选择器贴着左缘，说明前面没有「位置」文字。
	colLeft := float32(1 << 30)
	for _, info := range tt.AccessAll() {
		if (info.Role == ui.RoleTextField || info.Role == ui.RoleComboBox) && info.Bounds.X < colLeft {
			colLeft = info.Bounds.X
		}
	}
	if diff := loc.Bounds.X - colLeft; diff < -1 || diff > 1 {
		t.Fatalf("「位置」文字应已移除，选择器应贴着左缘: loc.x=%v column.x=%v", loc.Bounds.X, colLeft)
	}
}

// TLS 展开的内容要整体右缩进，和标题（箭头+文字）对齐，视觉上归属这一组。
func TestConnFormTLSContentIndented(t *testing.T) {
	a := newSidebarRoot(t)
	tt := newRootTester(t, a, 1400, 900)
	tt.Frame()
	if err := tt.Click("新建连接"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("PostgreSQL"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	header, ok := tt.Find(locales.ConnFormSSLSection())
	if !ok {
		t.Fatalf("TLS header missing: %q", tt.Texts())
	}
	if err := tt.Click(locales.ConnFormSSLSection()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tls, ok := tt.Find(locales.ConnFormSSL())
	if !ok {
		t.Fatalf("TLS checkbox missing: %q", tt.Texts())
	}
	caX := float32(-1)
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleTextField && info.Placeholder == locales.ConnFormSSLCAPlaceholder() {
			caX = info.Bounds.X
		}
	}
	if caX < 0 {
		t.Fatalf("CA input missing: %q", tt.Texts())
	}
	if tls.X <= header.X {
		t.Fatalf("TLS 勾选框应缩进到标题右侧: header.x=%v tls.x=%v", header.X, tls.X)
	}
	if caX <= header.X {
		t.Fatalf("CA 输入框应缩进到标题右侧: header.x=%v ca.x=%v", header.X, caX)
	}
	// 与表单最左输入框比：缩进后明显更靠右。
	colLeft := float32(1 << 30)
	for _, info := range tt.AccessAll() {
		if (info.Role == ui.RoleTextField || info.Role == ui.RoleComboBox) && info.Bounds.X < colLeft {
			colLeft = info.Bounds.X
		}
	}
	if caX-colLeft < 4 {
		t.Fatalf("TLS 内容应比表单左缘缩进: ca.x=%v column.x=%v", caX, colLeft)
	}
}

func TestConnFormFolderSelectShowsChoice(t *testing.T) {
	a := newSidebarRoot(t)
	parent, err := a.store.AddFolder("父", "")
	if err != nil {
		t.Fatal(err)
	}
	child, err := a.store.AddFolder("子", parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if err := tt.Click("新建连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	loc, ok := tt.AccessByRole(ui.RolePopUpButton, locales.ConnFormLocation())
	if !ok {
		t.Fatalf("location select missing: %q", tt.Texts())
	}
	tt.ClickAt(loc.Bounds.X+loc.Bounds.W/2, loc.Bounds.Y+loc.Bounds.H/2)
	tt.Frame()
	if err := tt.Click("父 / 子"); err != nil {
		t.Fatalf("folder option: %v (%q)", err, tt.Texts())
	}
	tt.Frame()
	if a.connForm.Folder.Get() != child.ID {
		t.Fatalf("folder = %q, want %q", a.connForm.Folder.Get(), child.ID)
	}
	if !tt.HasText("父 / 子") {
		t.Fatalf("trigger still shows old location: %q", tt.Texts())
	}
}

func TestConnEditModalOpens(t *testing.T) {
	a := newSidebarRoot(t)
	p := seedConsoleConn(t, a, "订单库")
	a.openConnEdit(p)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if !a.connForm.OpenSig.Peek() {
		t.Fatal("edit modal signal not set")
	}
	want := locales.ConnFormTitle(kindLabel(p.Kind))
	if !tt.HasText(want) {
		t.Fatalf("edit modal missing %q: %q", want, tt.Texts())
	}
}

func TestDuckDBIconRegistered(t *testing.T) {
	icon := connKindIcon("duckdb")
	if icon == nil {
		t.Fatal("duckdb icon missing")
	}
	if w, h := icon.Size(); w != h {
		t.Fatalf("duckdb icon viewBox must be square, got %vx%v", w, h)
	}
	if connKindColor("duckdb") == connKindColor("clickhouse") {
		t.Fatal("duckdb brand color must differ from clickhouse")
	}
}
