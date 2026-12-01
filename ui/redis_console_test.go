package ui

import (
	"context"
	"strings"
	"testing"

	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/app"
	"db-g/engine"
)

type fakeCommandSession struct {
	calls []string
}

func (f *fakeCommandSession) Open(context.Context) error { return nil }
func (f *fakeCommandSession) Close() error               { return nil }
func (f *fakeCommandSession) Caps() engine.Capabilities  { return 0 }
func (f *fakeCommandSession) RunStatement(_ context.Context, sql string) (*engine.QueryResult, error) {
	f.calls = append(f.calls, sql)
	return &engine.QueryResult{Columns: []string{"value"}, Rows: [][]any{{"OK"}}, IsQuery: true}, nil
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
	if a.keyActionEnabled("format") || a.keyActionEnabled("completion") {
		t.Fatal("SQL actions must be disabled in command console")
	}
	if !a.keyActionEnabled("exec") {
		t.Fatal("exec must stay enabled")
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

	a.code.SetText("FLUSHALL")
	a.runSQL()
	if !a.modal.GuardOpen || !a.modal.GuardCommand {
		t.Fatalf("guard modal = open:%v command:%v", a.modal.GuardOpen, a.modal.GuardCommand)
	}
	if !strings.Contains(a.modal.GuardRisks[0].Message, "删除") {
		t.Fatalf("risk message = %q", a.modal.GuardRisks[0].Message)
	}
}
