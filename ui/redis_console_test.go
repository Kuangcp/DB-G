package ui

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

type fakeCommandSession struct {
	mu    sync.Mutex
	calls []string
}

func (f *fakeCommandSession) Open(context.Context) error { return nil }
func (f *fakeCommandSession) Close() error               { return nil }
func (f *fakeCommandSession) Caps() engine.Capabilities  { return 0 }
func (f *fakeCommandSession) RunStatement(_ context.Context, sql string) (*engine.QueryResult, error) {
	f.mu.Lock()
	f.calls = append(f.calls, sql)
	f.mu.Unlock()
	return &engine.QueryResult{Columns: []string{"value"}, Rows: [][]any{{"OK"}}, IsQuery: true}, nil
}

func (f *fakeCommandSession) snapshotCalls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func (f *fakeCommandSession) Commands(context.Context) []engine.CommandSpec {
	return []engine.CommandSpec{{Name: "GET"}, {Name: "SET"}, {Name: "FLUSHALL"}, {Name: "CONFIG", Subcommands: []engine.CommandSpec{{Name: "GET"}}}}
}

func (f *fakeCommandSession) CheckCommand(_ context.Context, command string) *engine.CommandRisk {
	if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(command)), "FLUSHALL") {
		return &engine.CommandRisk{Rule: "flush", Arg: "FLUSHALL"}
	}
	return nil
}

func TestRedisCommandConsoleUI(t *testing.T) {
	a := newConsoleRoot(t)
	p := app.ConnProfile{Name: "R", Kind: "redis", Host: "127.0.0.1", Port: 6379, Protocol: "standalone"}
	added, err := a.store.AddProfile(p)
	if err != nil {
		t.Fatal(err)
	}
	if a.session.Sessions == nil {
		a.session.Sessions = map[string]engine.Session{}
	}
	a.session.Sessions[added.ID] = &fakeCommandSession{}
	rec, err := a.consoleMgr().Create(added.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	a.tabs.ActiveConsole = rec.ID
	a.code.SetActive(rec.ID, "")

	if !a.commandConsole() {
		t.Fatal("redis console must be a command console")
	}
	a.code.SetText("SET a 1\nGET a")
	a.code.SetSelection(0, len("SET a 1\nGET a"))
	ranges := a.execRanges(a.code.Text())
	if len(ranges) != 2 {
		t.Fatalf("ranges = %+v", ranges)
	}
	if a.keyActionEnabled("format") || a.keyActionEnabled("aiRewrite") {
		t.Fatal("SQL actions must be disabled in command console")
	}
	if !a.keyActionEnabled("exec") || !a.keyActionEnabled("completion") {
		t.Fatal("exec and completion must stay enabled in command console")
	}

	a.code.SetText("GET")
	items := a.commandCompletionItems(myeditor.CompletionRequest{Offset: 3, Prefix: "GET"})
	if len(items) != 1 || items[0].Label != "GET" {
		t.Fatalf("command completions = %+v", items)
	}
	a.code.SetText("CONFIG ")
	items = a.commandCompletionItems(myeditor.CompletionRequest{Offset: len("CONFIG ")})
	if len(items) != 1 || items[0].Label != "GET" {
		t.Fatalf("subcommand completions = %+v", items)
	}

	// 无子命令的命令：第一个参数补已加载的键名（和 REPL 一致）。
	st := a.keyspaceFor(added.ID, "db0")
	st.keys["user:1"] = engine.KeyInfo{Key: "user:1", Type: "string"}
	st.keys["user:2"] = engine.KeyInfo{Key: "user:2", Type: "string"}
	st.keys["other key"] = engine.KeyInfo{Key: "other key", Type: "string"}
	a.code.SetText("GET user")
	r := a.commandCompletionRequestAt(len("GET user"))
	if r.Prefix != "user" {
		t.Fatalf("explicit completion prefix = %q", r.Prefix)
	}
	items = a.commandCompletionItems(r)
	if len(items) != 2 || items[0].Label != "user:1" || items[1].Label != "user:2" {
		t.Fatalf("key completions = %+v", items)
	}
	// 带空格的键会改变命令切词，不进入候选。
	a.code.SetText("GET other")
	items = a.commandCompletionItems(myeditor.CompletionRequest{Offset: len("GET other"), Prefix: "other"})
	if len(items) != 0 {
		t.Fatalf("unsafe key must be skipped: %+v", items)
	}
	// 新参数刚起头（行尾空格）不补上一个词的前缀，避免插入错位。
	a.code.SetText("GET user ")
	items = a.commandCompletionItems(myeditor.CompletionRequest{Offset: len("GET user "), Prefix: ""})
	if len(items) != 0 {
		t.Fatalf("trailing space must not complete: %+v", items)
	}

	a.code.SetText("FLUSHALL")
	a.runSQL()
	if !a.modal.GuardOpen || !a.modal.GuardCommand {
		t.Fatalf("guard modal = open:%v command:%v", a.modal.GuardOpen, a.modal.GuardCommand)
	}
	if !strings.Contains(a.modal.GuardRisks[0].Message, "删除") {
		t.Fatalf("risk message = %q", a.modal.GuardRisks[0].Message)
	}
}

func TestRedisCommandHistoryPanel(t *testing.T) {
	a := newConsoleRoot(t)
	p := app.ConnProfile{Name: "R", Kind: "redis", Host: "127.0.0.1", Port: 6379, Protocol: "standalone"}
	added, err := a.store.AddProfile(p)
	if err != nil {
		t.Fatal(err)
	}
	if a.session.Sessions == nil {
		a.session.Sessions = map[string]engine.Session{}
	}
	a.session.Sessions[added.ID] = &fakeCommandSession{}
	rec, err := a.consoleMgr().Create(added.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	a.tabs.ActiveConsole = rec.ID
	a.code.SetActive(rec.ID, "")

	a.history = app.OpenHistory(filepath.Join(t.TempDir(), "history"))
	for _, cmd := range []string{"GET user:1", "SET a 1"} {
		if err := a.history.Add(app.HistoryEntry{ConnID: added.ID, ConnName: added.Name, SQL: cmd, OK: true}); err != nil {
			t.Fatal(err)
		}
	}
	a.settings.ConsolePrefs.CmdHistoryOpen = true
	tt := newRootTester(t, a, 1200, 700)
	tt.Frame()
	if !tt.HasText("命令历史") || !tt.HasText("GET user:1") || !tt.HasText("SET a 1") {
		t.Fatalf("history panel missing: %v", tt.Texts())
	}

	a.cmdHistoryFilterSig.Set("set")
	tt.Frame()
	if !tt.HasText("SET a 1") || tt.HasText("GET user:1") {
		t.Fatalf("filter not applied: %v", tt.Texts())
	}

	// 点击命令直接执行。
	a.cmdHistoryFilterSig.Set("")
	tt.Frame()
	if err := tt.Click("GET user:1"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(a.session.Sessions) == 0 {
		t.Fatal("session missing")
	}
	cs := a.session.Sessions[added.ID].(*fakeCommandSession)
	calls := cs.snapshotCalls()
	if len(calls) == 0 || calls[0] != "GET user:1" {
		t.Fatalf("history command not executed: %+v", calls)
	}

	// 高危命令仍需确认；确认后执行的是历史里的这条命令。
	if err := a.history.Add(app.HistoryEntry{ConnID: added.ID, ConnName: added.Name, SQL: "FLUSHALL", OK: true}); err != nil {
		t.Fatal(err)
	}
	a.cmdHistoryStale = true
	a.tabsChanged()
	tt.Frame()
	if err := tt.Click("FLUSHALL"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.modal.GuardOpen || a.modal.GuardSQL != "FLUSHALL" {
		t.Fatalf("guard not opened: %+v", a.modal)
	}
	if err := tt.Click(locales.GuardRunAnyway()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	found := false
	calls = cs.snapshotCalls()
	for _, call := range calls {
		if call == "FLUSHALL" {
			found = true
		}
	}
	if !found {
		t.Fatalf("confirmed history command not executed: %+v", calls)
	}

	// 面板开关与宽度写入 console.json。
	prefsPath := filepath.Join(t.TempDir(), "console.json")
	a.settings.ConsolePrefsPath = prefsPath
	a.settings.ConsolePrefs.CmdHistoryWidth = 400
	a.saveCommandHistoryPrefs()
	prefs, warn := app.LoadConsolePrefs(prefsPath)
	if warn != "" || !prefs.CmdHistoryOpen || prefs.CmdHistoryWidth != 400 {
		t.Fatalf("saved prefs = %+v warn=%q", prefs, warn)
	}
}
