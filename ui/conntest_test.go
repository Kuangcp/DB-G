package ui

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

// openConnModal 打开新建连接弹窗，返回根状态和 tester。
func openConnModal(t *testing.T) (*root, *testRootTester) {
	t.Helper()
	a := newSidebarRoot(t)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if err := tt.Click("新建连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	return a, tt
}

func TestConnFormTestConnectionOK(t *testing.T) {
	a, tt := openConnModal(t)
	a.connForm.Kind = "sqlite"
	a.connForm.Path.Set(seedConnFile(t))
	a.bumpConnForm()
	tt.Frame()
	if err := tt.Click("测试"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.connForm.TestErr || !strings.HasPrefix(a.connForm.TestMsg, "连接成功") {
		t.Fatalf("test connection: %q (err=%v)", a.connForm.TestMsg, a.connForm.TestErr)
	}
	if !tt.HasText("连接成功") {
		t.Fatalf("结果没显示在弹窗里: %q", tt.Texts())
	}
}

func TestConnFormTestConnectionFails(t *testing.T) {
	a, tt := openConnModal(t)
	a.connForm.Kind = "sqlite"
	a.connForm.Path.Set(filepath.Join(t.TempDir(), "missing.db"))
	a.bumpConnForm()
	tt.Frame()
	if err := tt.Click("测试"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.connForm.TestErr || !strings.HasPrefix(a.connForm.TestMsg, "失败：") {
		t.Fatalf("test connection should fail: %q (err=%v)", a.connForm.TestMsg, a.connForm.TestErr)
	}
	if !tt.HasText("失败：") {
		t.Fatalf("失败原因没显示: %q", tt.Texts())
	}
}

// 底栏只剩「解析URL」与紧挨的「测试/保存」；关闭是标题栏右上角的 X。
func TestConnFormButtonsFit(t *testing.T) {
	_, tt := openConnModal(t)
	for _, name := range []string{"测试", "更多操作", "关闭", "保存"} {
		if _, ok := tt.Find(name); !ok {
			t.Fatalf("button %q missing from the form", name)
		}
	}
	save, _ := tt.Find("保存")
	test, _ := tt.Find("测试")
	if test.Y != save.Y {
		t.Fatalf("测试 与 保存 不在同一行: %v vs %v", test, save)
	}
	if test.X >= save.X {
		t.Fatalf("测试 must sit left of 保存: test=%v save=%v", test, save)
	}
	close, _ := tt.Find("关闭")
	if close.Y >= save.Y {
		t.Fatalf("关闭 应在标题栏（保存上方）: close=%v save=%v", close, save)
	}
	if close.X+close.W < save.X+save.W {
		t.Fatalf("关闭 应贴面板右缘: close=%v save=%v", close, save)
	}
	// 「更多操作」回到「解析URL」右边，仍在底栏。
	more, _ := tt.Find("更多操作")
	parse, _ := tt.Find("解析URL")
	if more.Y+more.H/2 != save.Y+save.H/2 {
		t.Fatalf("更多操作 应在底栏同一行: more=%v save=%v", more, save)
	}
	if more.X < parse.X+parse.W {
		t.Fatalf("更多操作 应在「解析URL」右侧: more=%v parse=%v", more, parse)
	}
}

// 点弹窗外、按 Escape 都不能关掉连接弹窗，只有 X 或保存能关。
func TestConnFormIgnoresBackdropAndEscape(t *testing.T) {
	a, tt := openConnModal(t)
	a.connForm.Name.Set("保留")
	tt.Frame()
	tt.ClickAt(5, 5)
	tt.Frame()
	if !a.connForm.Open {
		t.Fatal("点弹窗外关掉了连接弹窗")
	}
	if a.connForm.Name.Get() != "保留" {
		t.Fatalf("关弹窗外后表单被清空: %q", a.connForm.Name.Get())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !a.connForm.Open {
		t.Fatal("Escape 关掉了连接弹窗")
	}
	dot, ok := tt.Find("关闭")
	if !ok || !rectHasColor(tt.Image(), dot, windowDotClose) {
		t.Fatal("连接弹窗的关闭按钮应是主窗口同款红色圆点")
	}
	if err := tt.Click("关闭"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.connForm.Open {
		t.Fatal("X 应关闭连接弹窗")
	}
}

// 复制数据源走数据源右键菜单，每次只新增一条，重复操作名称也要各自唯一
// （历史 bug：死循环落盘几千条）。
func TestDuplicateConnAddsExactlyOneCopy(t *testing.T) {
	a := newSidebarRoot(t)
	src := app.ConnProfile{Name: "本地", Kind: "sqlite", Path: seedConnFile(t)}
	if err := a.store.Add(src); err != nil {
		t.Fatal(err)
	}
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if err := tt.RightClick("本地"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("复制"); err != nil {
		t.Fatal(err)
	}
	if got := len(a.store.List()); got != 2 {
		t.Fatalf("复制一次应新增 1 条，得到 %d 条", got)
	}
	// 再复制一次：不得撞名，也不得再多出别的记录
	tt.Frame()
	if err := tt.RightClick("本地"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("复制"); err != nil {
		t.Fatal(err)
	}
	list := a.store.List()
	if len(list) != 3 {
		t.Fatalf("复制两次应共 3 条，得到 %d 条", len(list))
	}
	seen := map[string]bool{}
	for _, p := range list {
		if seen[p.Name] {
			t.Fatalf("连接名称重复: %q", p.Name)
		}
		seen[p.Name] = true
		if p.Kind != "sqlite" || p.Path != src.Path {
			t.Fatalf("副本应继承原数据源字段: %+v", p)
		}
	}
	if len(a.toasts.Queue) != 0 {
		t.Fatalf("复制不应报错: %v", a.toasts.Queue)
	}
	var copies int
	for _, p := range list {
		if strings.HasPrefix(p.Name, "副本：") || strings.Contains(p.Name, "(副本") {
			copies++
		}
	}
	if copies != 2 {
		t.Fatalf("应有两个副本，得到 %d", copies)
	}
}

// 数据源行右键菜单：编辑/复制/删除不占行内图标，删除仍需二次确认。
func TestConnRowContextMenu(t *testing.T) {
	a := newSidebarRoot(t)
	src := app.ConnProfile{Name: "本地", Kind: "sqlite", Path: seedConnFile(t)}
	if err := a.store.Add(src); err != nil {
		t.Fatal(err)
	}
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if err := tt.RightClick("本地"); err != nil {
		t.Fatal(err)
	}
	has := map[string]bool{}
	for _, item := range tt.Menu() {
		has[item] = true
	}
	if !has["刷新元数据"] || !has["编辑"] || !has["复制"] || !has["删除"] {
		t.Fatalf("右键菜单缺少条目: %v", tt.Menu())
	}
	if err := tt.ChooseMenuItem("删除"); err != nil {
		t.Fatal(err)
	}
	if !a.connForm.DeleteOpen || a.connForm.Deleting != a.store.List()[0].ID {
		t.Fatalf("删除应打开确认弹窗: open=%v id=%q", a.connForm.DeleteOpen, a.connForm.Deleting)
	}
	if !tt.HasText(locales.ConnDeleteTitle("本地")) {
		t.Fatalf("删除弹窗必须立刻出现，不能等下一次点击: %v", tt.Texts())
	}
	if len(a.store.List()) != 1 {
		t.Fatal("确认前不得删除连接")
	}
}

// 删除确认走窗口内绘制菜单时，右键选项点击后必须立即重绘出弹窗。
// 删除开关曾经只在弹窗函数里读普通 bool，菜单回调不触发侧栏重建，
// 要等下一次无关点击两个弹窗才一起冒出来。
func TestConnDeleteContextMenuShowsDialogImmediately(t *testing.T) {
	a := newSidebarRoot(t)
	src := app.ConnProfile{Name: "本地", Kind: "sqlite", Path: seedConnFile(t)}
	if err := a.store.Add(src); err != nil {
		t.Fatal(err)
	}
	tt := newRootTester(t, a, 1400, 800)
	tt.SetSystemMenus(false)
	tt.Frame()
	if err := tt.RightClick("本地"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click(locales.ConnMenuDelete()); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText(locales.ConnDeleteTitle("本地")) {
		t.Fatalf("删除弹窗未立即出现: %v", tt.Texts())
	}
	if err := tt.Click(locales.CommonCancel()); err != nil {
		t.Fatal(err)
	}
	if a.connForm.DeleteOpen {
		t.Fatal("取消后删除弹窗应关闭")
	}
	if len(a.store.List()) != 1 {
		t.Fatal("取消后不得删除连接")
	}
}

// 「测试」进行中按钮变成「取消测试」，点了能自己取消。
func TestCancelConnTest(t *testing.T) {
	a, tt := openConnModal(t)
	a.connForm.TestBusy = true
	a.connForm.TestMsg = "测试中…"
	a.bumpConnForm()
	tt.Frame()
	if !tt.HasText("取消测试") {
		t.Fatalf("busy 时应显示取消按钮: %v", tt.Texts())
	}
	if err := tt.Click("取消测试"); err != nil {
		t.Fatal(err)
	}
	if a.connForm.TestBusy {
		t.Fatal("取消后不能再处于测试中")
	}
	if a.connForm.TestMsg != "已取消测试" {
		t.Fatalf("取消反馈: %q", a.connForm.TestMsg)
	}
}

// 连接弹窗的查询超时：解析、校验、落盘与执行侧换算。
func TestConnFormQueryTimeout(t *testing.T) {
	a, tt := openConnModal(t)
	a.connForm.Timeout.Set("120")
	p, err := a.connFormProfile()
	if err != nil || p.QueryTimeout != 120 {
		t.Fatalf("profile: %+v err=%v", p, err)
	}
	a.connForm.Timeout.Set("abc")
	if _, err := a.connFormProfile(); err == nil {
		t.Fatal("non-numeric timeout must fail")
	}
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	if a.connForm.Err == "" || !a.connForm.Open {
		t.Fatalf("invalid timeout must keep the form open with an error: %q", a.connForm.Err)
	}
	a.connForm.Timeout.Set("3600")
	a.connForm.Kind = "sqlite"
	a.connForm.Path.Set(seedConnFile(t))
	a.connForm.Name.Set("本地")
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	if a.connForm.Open {
		t.Fatalf("form should close: %q", a.connForm.Err)
	}
	stored := a.store.List()[0]
	if stored.QueryTimeout != 3600 {
		t.Fatalf("stored timeout: %+v", stored)
	}
	a.store.SetActive(stored.ID)
	a.touchSession(stored.ID) // 执行时一定有会话；这里模拟「刚用过该数据源」
	if got := a.queryTimeoutFor(); got.Seconds() != 3600 {
		t.Fatalf("queryTimeoutFor: %v", got)
	}
}

// Redis（命令式控制台）测试连接用 PING：Cluster 模式不允许 SELECT，standalone 下
// SELECT 也会切库。
func TestConnTestProbeUsesPingForCommands(t *testing.T) {
	for _, kind := range []string{"redis"} {
		if got := connTestProbe(kind); got != "PING" {
			t.Fatalf("%s probe = %q, want PING", kind, got)
		}
	}
	for _, kind := range []string{"sqlite", "mysql", "postgres", "clickhouse", "rqlite"} {
		if got := connTestProbe(kind); got != "SELECT 1" {
			t.Fatalf("%s probe = %q, want SELECT 1", kind, got)
		}
	}
}

type probeDocSession struct {
	ran bool
}

func (s *probeDocSession) Open(context.Context) error { return nil }
func (s *probeDocSession) Close() error               { return nil }
func (s *probeDocSession) Caps() engine.Capabilities  { return 0 }
func (s *probeDocSession) RunStatement(context.Context, string) (*engine.QueryResult, error) {
	s.ran = true
	return nil, errors.New("document console must not run SQL probe")
}

// 文档式/无控制台插件测试连接不跑 SELECT 1；Open 已经验证连通性与鉴权。
func TestConnTestSkipsProbeForDocumentAndNone(t *testing.T) {
	for _, tc := range []struct {
		kind     string
		syntax   engine.ConsoleSyntax
		runnable bool
	}{
		{"test-doc-ui", engine.SyntaxDocument, false},
		{"test-req-ui", engine.SyntaxRequests, false},
		{"test-none-ui", engine.SyntaxNone, false},
	} {
		sess := &probeDocSession{}
		err := engine.RegisterExternal(tc.kind, engine.DriverMeta{
			Label: "Test", Console: tc.syntax,
			Fields: []engine.ConnField{{Key: "endpoint", Label: "Endpoint", Type: engine.FieldText, Required: true}},
		}, func(engine.Profile) (engine.Session, error) { return sess, nil })
		if err != nil {
			t.Fatal(err)
		}
		if got := connTestProbe(tc.kind); got != "" {
			t.Fatalf("%s probe = %q, want empty", tc.kind, got)
		}
		a, tt := openConnModal(t)
		a.connForm.Kind = tc.kind
		a.initConnFields(tc.kind, nil, nil)
		a.connForm.Name.Set("doc")
		a.connForm.Fields["endpoint"].Set("http://example")
		a.bumpConnForm()
		tt.Frame()
		if err := tt.Click("测试"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if a.connForm.TestErr || !strings.HasPrefix(a.connForm.TestMsg, "连接成功") {
			t.Fatalf("%s test connection = %q (err=%v)", tc.kind, a.connForm.TestMsg, a.connForm.TestErr)
		}
		if sess.ran {
			t.Fatalf("%s must not execute a probe statement", tc.kind)
		}
		engine.RemoveExternal(tc.kind)
	}
}

// Redis 连接档案带上键分隔符；SQL 数据源不写这个字段。
func TestConnFormProfileKeySep(t *testing.T) {
	a, _ := openConnModal(t)
	a.connForm.Kind = "redis"
	a.connForm.Host.Set("127.0.0.1")
	a.connForm.Port.Set("6379")
	a.connForm.KeySep.Set("/")
	p, err := a.connFormProfile()
	if err != nil {
		t.Fatal(err)
	}
	if p.KeySep != "/" {
		t.Fatalf("KeySep = %q", p.KeySep)
	}
	a.connForm.Kind = "postgres"
	a.connForm.KeySep.Set("/")
	p, err = a.connFormProfile()
	if err != nil {
		t.Fatal(err)
	}
	if p.KeySep != "" {
		t.Fatalf("non-redis KeySep = %q", p.KeySep)
	}
}
