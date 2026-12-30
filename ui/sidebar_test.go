package ui

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"db-g/app"
	_ "db-g/driver/sqlite"
	"db-g/engine"
	"db-g/locales"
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
