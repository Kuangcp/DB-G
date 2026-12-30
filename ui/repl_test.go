package ui

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

func TestRedisRepl(t *testing.T) {
	sess := &fakeKeySession{}
	a, p := redisTestRoot(t, sess)
	a.openDBTab(p, "db0")
	tb := a.activeDBTab()
	tb.replOpen, tb.replActive = true, true
	tt := newRootTester(t, a, 900, 650)
	tt.Frame()
	if !tt.HasText("Redis 控制台") || !tt.HasText(locales.ReplTab()) {
		t.Fatalf("repl pane missing: %v", tt.Texts())
	}

	tb.replInput = "PING"
	a.replRun(tb, p)
	if len(sess.runCalls) != 1 || sess.runCalls[0] != "PING" {
		t.Fatalf("run calls = %+v", sess.runCalls)
	}
	if len(tb.replLines) != 2 || tb.replLines[0].text != "> PING" || tb.replLines[1].text != `"OK"` {
		t.Fatalf("repl lines = %+v", tb.replLines)
	}

	sess.runResult = &engine.QueryResult{IsQuery: true, Columns: []string{"value"}, Rows: [][]any{{int64(7)}}}
	tb.replInput = "INCR k"
	a.replRun(tb, p)
	if got := tb.replLines[len(tb.replLines)-1].text; got != "(integer) 7" {
		t.Fatalf("integer reply = %q", got)
	}

	sess.runResult = nil
	sess.runErr = errors.New("ERR boom")
	tb.replInput = "BAD"
	a.replRun(tb, p)
	if last := tb.replLines[len(tb.replLines)-1]; last.kind != replError || !strings.Contains(last.text, "ERR boom") {
		t.Fatalf("error line = %+v", last)
	}

	tt.Frame()
	if !tt.HasText("> PING") || !tt.HasText(`"OK"`) {
		t.Fatalf("repl output not rendered: %v", tt.Texts())
	}
}

// 多行 bulk string（INFO memory、CLIENT LIST 等）按真实换行渲染，不再显示成一行 \r\n 转义。
func TestRedisReplMultilineOutput(t *testing.T) {
	sess := &fakeKeySession{runResult: &engine.QueryResult{
		IsQuery: true, Columns: []string{"value"},
		Rows: [][]any{{"# Memory\r\nused_memory:1024\r\nused_memory_human:1.00K\r\nmaxmemory:0\r\n"}},
	}}
	a, p := redisTestRoot(t, sess)
	a.openDBTab(p, "db0")
	tb := a.activeDBTab()
	tb.replOpen, tb.replActive = true, true
	tb.replInput = "INFO memory"
	a.replRun(tb, p)

	want := []string{"> INFO memory", "# Memory", "used_memory:1024", "used_memory_human:1.00K", "maxmemory:0"}
	var got []string
	for _, ln := range tb.replLines {
		got = append(got, ln.text)
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("multiline output = %q, want %q", got, want)
	}
	tt := newRootTester(t, a, 900, 650)
	tt.Frame()
	for _, line := range want[1:] {
		if !tt.HasText(line) {
			t.Fatalf("line %q not rendered: %v", line, tt.Texts())
		}
	}

	// 单行字符串仍是 redis-cli 的引号风格。
	sess.runResult = nil
	tb.replInput = "PING"
	a.replRun(tb, p)
	if last := tb.replLines[len(tb.replLines)-1].text; last != `"OK"` {
		t.Fatalf("single-line reply = %q, want quoted OK", last)
	}
}

// REPL 是 DB 页签里的页内标签，不是弹窗：终端按钮打开标签，键标签与 REPL 标签可来回切。
func TestReplTabSwitch(t *testing.T) {
	sess := &fakeKeySession{values: []engine.KeyValue{
		{Type: "string", Columns: []string{"value"}, Rows: [][]any{{"v"}}, Done: true},
	}}
	a, p := redisTestRoot(t, sess)
	a.tree.Schemas[p.ID] = []string{"db0"}
	a.openDBTab(p, "db0")
	a.openKeyTab(p, "db0", "k")
	tb := a.activeDBTab()
	if tb == nil || tb.activeKey != "k" || tb.replOpen {
		t.Fatalf("key tab state = %+v", tb)
	}
	tt := newRootTester(t, a, 900, 650)
	tt.Frame()
	if tt.HasText(locales.ReplTitle()) {
		t.Fatalf("REPL must stay closed until requested: %v", tt.Texts())
	}

	// DB 头的终端按钮打开 REPL 页内标签并切过去。
	if err := tt.Click(locales.ReplOpen()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tb.replOpen || !tb.replActive {
		t.Fatalf("repl tab did not open: open=%v active=%v", tb.replOpen, tb.replActive)
	}
	if !tt.HasText(locales.ReplTitle()) || !tt.HasText(locales.ReplTab()) {
		t.Fatalf("repl pane missing: %v", tt.Texts())
	}

	// 点键标签切回键详情，再点 REPL 标签切回来。
	if err := tt.Click("k"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tb.replActive || tb.activeKey != "k" || !tt.HasText("编辑") {
		t.Fatalf("key tab not activated: replActive=%v activeKey=%q", tb.replActive, tb.activeKey)
	}
	if err := tt.Click(locales.ReplTab()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tb.replActive {
		t.Fatal("REPL tab click did not activate the repl view")
	}

	// 关掉 REPL 标签，右侧回落到键详情。
	if err := tt.Click(locales.KeyTabClose(locales.ReplTab())); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tb.replOpen || tb.replActive {
		t.Fatalf("repl tab did not close: open=%v active=%v", tb.replOpen, tb.replActive)
	}
	if !tt.HasText("编辑") {
		t.Fatalf("key detail must return after closing the repl tab: %v", tt.Texts())
	}
}

func TestRedisReplHistory(t *testing.T) {
	sess := &fakeKeySession{}
	a, p := redisTestRoot(t, sess)
	a.openDBTab(p, "db0")
	tb := a.activeDBTab()
	tb.replOpen, tb.replActive = true, true
	tt := newRootTester(t, a, 900, 650)
	for _, cmd := range []string{"PING", "GET k", "SET k v"} {
		tb.replInput = cmd
		a.replRun(tb, p)
	}
	if len(tb.replHistory) != 3 {
		t.Fatalf("history = %+v", tb.replHistory)
	}

	tt.Frame()
	tt.KeyDown(ui.KeyUp)
	if tb.replInput != "SET k v" {
		t.Fatalf("up 1 = %q", tb.replInput)
	}
	tt.KeyDown(ui.KeyUp)
	tt.KeyDown(ui.KeyUp)
	tt.KeyDown(ui.KeyUp)
	if tb.replInput != "PING" {
		t.Fatalf("up clamp = %q", tb.replInput)
	}
	tt.KeyDown(ui.KeyDown)
	if tb.replInput != "GET k" {
		t.Fatalf("down 1 = %q", tb.replInput)
	}
	tt.KeyDown(ui.KeyDown)
	tt.KeyDown(ui.KeyDown)
	if tb.replInput != "" {
		t.Fatalf("down to draft = %q", tb.replInput)
	}

	// 草稿没有历史前缀匹配：↑ 不跳（shell 的 history-search 语义）。
	tb.replInput = "draft"
	a.replHistoryPrev(tb)
	if tb.replInput != "draft" {
		t.Fatalf("no-match up = %q", tb.replInput)
	}

	tb.replInput = "SET k v"
	a.replRun(tb, p)
	if len(tb.replHistory) != 3 {
		t.Fatalf("consecutive duplicate recorded: %+v", tb.replHistory)
	}
}

func TestRedisReplCompletion(t *testing.T) {
	sess := &fakeKeySession{}
	a, p := redisTestRoot(t, sess)
	a.openDBTab(p, "db0")
	tb := a.activeDBTab()
	tb.replOpen, tb.replActive = true, true
	tt := newRootTester(t, a, 900, 650)
	tt.Frame()

	tb.replInput = "ge"
	tt.KeyDown(ui.KeyTab)
	if tb.replInput != "GET" {
		t.Fatalf("tab 1 = %q", tb.replInput)
	}
	tt.KeyDown(ui.KeyTab)
	if tb.replInput != "GETDEL" {
		t.Fatalf("tab cycle 2 = %q", tb.replInput)
	}
	tt.KeyDown(ui.KeyTab)
	if tb.replInput != "GETEX" {
		t.Fatalf("tab cycle 3 = %q", tb.replInput)
	}
	tt.KeyDown(ui.KeyTab)
	if tb.replInput != "GET" {
		t.Fatalf("tab cycle wrap = %q", tb.replInput)
	}

	tb.replInput = "pi"
	tt.KeyDown(ui.KeyTab)
	if tb.replInput != "PING " {
		t.Fatalf("unique completion = %q", tb.replInput)
	}

	tb.replInput = "config "
	tt.KeyDown(ui.KeyTab)
	if tb.replInput != "CONFIG GET" {
		t.Fatalf("subcommand 1 = %q", tb.replInput)
	}
	tt.KeyDown(ui.KeyTab)
	if tb.replInput != "CONFIG SET" {
		t.Fatalf("subcommand 2 = %q", tb.replInput)
	}
	tt.KeyDown(ui.KeyTab)
	if tb.replInput != "CONFIG GET" {
		t.Fatalf("subcommand wrap = %q", tb.replInput)
	}

	a.setReplInput(tb, "ge")
	tt.Frame()
	if !tt.HasText("Tab： GET  GETDEL  GETEX") {
		t.Fatalf("completion hints missing: %v", tt.Texts())
	}

	tb.replInput = `get "x`
	tt.KeyDown(ui.KeyTab)
	if tb.replInput != `get "x` {
		t.Fatalf("quoted input must not complete: %q", tb.replInput)
	}
}

func TestRedisReplKeyCompletion(t *testing.T) {
	sess := &fakeKeySession{}
	a, p := redisTestRoot(t, sess)
	a.openDBTab(p, "db0")
	tb := a.activeDBTab()
	tb.replOpen, tb.replActive = true, true
	st := a.keyspaceFor(p.ID, "db0")
	for _, key := range []string{"user:1", "user:2", "session:x", "bad key"} {
		st.add(engine.KeyInfo{Key: key, Type: "string"}, ":")
	}
	tt := newRootTester(t, a, 900, 650)
	tt.Frame()

	tb.replInput = "get us"
	tt.KeyDown(ui.KeyTab)
	if tb.replInput != "get user:1" {
		t.Fatalf("key completion = %q", tb.replInput)
	}
	tt.KeyDown(ui.KeyTab)
	if tb.replInput != "get user:2" {
		t.Fatalf("key cycle = %q", tb.replInput)
	}

	tb.replInput = "GET "
	tt.KeyDown(ui.KeyTab)
	if tb.replInput != "GET session:x" {
		t.Fatalf("key completion after space = %q", tb.replInput)
	}

	a.setReplInput(tb, "get us")
	tt.Frame()
	if !tt.HasText("键： user:1  user:2") {
		t.Fatalf("key hints missing: %v", tt.Texts())
	}

	// 带空白的键名不插入补全，避免改变命令行切词。
	tb.replInput = "get bad"
	tt.KeyDown(ui.KeyTab)
	if tb.replInput != "get bad" {
		t.Fatalf("unsafe key completed: %q", tb.replInput)
	}
}

func TestRedisReplHistoryPersist(t *testing.T) {
	sess := &fakeKeySession{}
	a, p := redisTestRoot(t, sess)
	a.replHistory = app.OpenReplHistory(filepath.Join(t.TempDir(), "repl.json"))
	a.openDBTab(p, "db0")
	tb := a.activeDBTab()
	tb.replOpen, tb.replActive = true, true
	for _, cmd := range []string{"PING", "GET k"} {
		tb.replInput = cmd
		a.replRun(tb, p)
	}
	if got := a.replHistory.Load(p.ID, "db0"); len(got) != 2 || got[0] != "PING" {
		t.Fatalf("persisted = %v", got)
	}

	a.closeDBTab(dbTabID(p.ID, "db0"))
	a.openDBTab(p, "db0")
	tb = a.activeDBTab()
	if len(tb.replHistory) != 2 {
		t.Fatalf("reloaded history = %v", tb.replHistory)
	}
	tb.replOpen, tb.replActive = true, true
	tt := newRootTester(t, a, 900, 650)
	tt.Frame()
	tt.KeyDown(ui.KeyUp)
	if tb.replInput != "GET k" {
		t.Fatalf("history after reload = %q", tb.replInput)
	}
}

// REPL 历史像 shell 的 history-search：↑ 只翻以当前输入为前缀的命令，
// 没有匹配就留在原输入，↓ 回到浏览前的草稿；下方显示位置提示。
func TestRedisReplHistoryPrefix(t *testing.T) {
	sess := &fakeKeySession{}
	a, p := redisTestRoot(t, sess)
	a.openDBTab(p, "db0")
	tb := a.activeDBTab()
	tb.replOpen, tb.replActive = true, true
	tt := newRootTester(t, a, 900, 650)
	for _, cmd := range []string{"PING", "GET a", "SET b 1", "get c"} {
		tb.replInput = cmd
		a.replRun(tb, p)
	}
	tt.Frame()

	// 前缀不区分大小写：GE 命中 GET a / get c。
	tb.replInput = "GE"
	tt.KeyDown(ui.KeyUp)
	if tb.replInput != "get c" {
		t.Fatalf("prefix up 1 = %q", tb.replInput)
	}
	tt.KeyDown(ui.KeyUp)
	if tb.replInput != "GET a" {
		t.Fatalf("prefix up 2 = %q", tb.replInput)
	}
	tt.KeyDown(ui.KeyUp)
	if tb.replInput != "GET a" {
		t.Fatalf("prefix up clamp = %q", tb.replInput)
	}
	tt.Frame()
	if !tt.HasText(locales.ReplHistoryHint(1, 2, "GE")) {
		t.Fatalf("history hint missing: %v", tt.Texts())
	}

	// ↓ 回到浏览前的草稿，提示消失。
	tt.KeyDown(ui.KeyDown)
	if tb.replInput != "get c" {
		t.Fatalf("prefix down 1 = %q", tb.replInput)
	}
	tt.KeyDown(ui.KeyDown)
	if tb.replInput != "GE" {
		t.Fatalf("prefix down to draft = %q", tb.replInput)
	}
	tt.Frame()
	if tt.HasText(locales.ReplHistoryHintAll(1, 2)) {
		t.Fatalf("history hint must clear after leaving browsing")
	}

	// 空前缀 = 全量历史，保留原来的线性行为。
	tb.replInput = ""
	tt.KeyDown(ui.KeyUp)
	if tb.replInput != "get c" {
		t.Fatalf("all history up = %q", tb.replInput)
	}

	// 真实打字（信号变化）也要参与前缀过滤：OnChange 把输入同步到 t.replInput。
	a.setReplInput(tb, "")
	tt.Type("GE")
	if tb.replInput != "GE" {
		t.Fatalf("typed input not synced: %q", tb.replInput)
	}
	tt.KeyDown(ui.KeyUp)
	if tb.replInput != "get c" {
		t.Fatalf("typed prefix up = %q", tb.replInput)
	}
}
