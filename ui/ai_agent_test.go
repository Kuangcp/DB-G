package ui

import (
	"strings"
	"testing"

	"db-g/ai"
	"db-g/app"
	"db-g/engine"
)

func TestAIChatAgentRunsReadOnlyTool(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "agent")
	a.history = app.OpenHistory(t.TempDir())
	rec, err := a.consoleMgr().Create(prof.ID, "Agent")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate")
	}
	if a.activeSession() != nil {
		t.Fatal("agent must not reuse an active UI session")
	}
	a.session.Catalog.finish(prof.ID, []string{"users"}, nil, "")
	a.session.Catalog.finishColumns(prof.ID, "users", []engine.Column{
		{Name: "id", Type: "INTEGER", PrimaryKey: true},
		{Name: "name", Type: "TEXT"},
	}, "")

	call := ai.ToolCall{ID: "call-1", Name: "run_query", Arguments: `{"sql":"SELECT COUNT(*) AS n FROM users"}`}
	p := &fakeAIProvider{responses: [][]ai.Event{
		{
			{Kind: ai.EventToolCall, ToolCall: &call},
			{Kind: ai.EventDone},
		},
		{
			{Kind: ai.EventText, Text: "There are 0 users."},
			{Kind: ai.EventDone},
		},
	}}
	a.ai.TestProvider = p
	a.ai.Prefs.Model = "fake"
	a.ai.Prefs.EnableTools = true
	a.ai.Chat.open = true
	a.ai.Chat.input.Set("how many users?")

	a.sendAI()

	if p.calls != 2 {
		t.Fatalf("provider calls = %d", p.calls)
	}
	if len(a.ai.Chat.messages) != 2 {
		t.Fatalf("messages: %+v", a.ai.Chat.messages)
	}
	assistant := a.ai.Chat.messages[1]
	if !assistant.done || a.ai.Chat.streaming {
		t.Fatalf("state: done=%v streaming=%v", assistant.done, a.ai.Chat.streaming)
	}
	if !strings.Contains(assistant.text, "0 users") {
		t.Fatalf("text: %q", assistant.text)
	}
	if len(assistant.tools) == 0 || !strings.Contains(assistant.tools[0], "run_query") {
		t.Fatalf("tool notes: %+v", assistant.tools)
	}
	entries := a.history.List(prof.ID, 10)
	if len(entries) == 0 || entries[0].Source != "ai" || entries[0].Tool != "run_query" {
		t.Fatalf("tool history: %+v", entries)
	}
	msgs := p.req.Messages
	if len(msgs) < 2 || msgs[len(msgs)-1].Role != ai.RoleTool {
		t.Fatalf("second request messages: %+v", msgs)
	}
}

func TestAIChatAgentDisabledForStrictConnection(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "strict")
	prof.AIContextStrict = true
	if err := a.store.Update(prof); err != nil {
		t.Fatal(err)
	}
	if err := a.openConn(prof); err != nil {
		t.Fatal(err)
	}
	rec, err := a.consoleMgr().Create(prof.ID, "Strict")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate")
	}
	p := &fakeAIProvider{events: []ai.Event{
		{Kind: ai.EventText, Text: "plain answer"},
		{Kind: ai.EventDone},
	}}
	a.ai.TestProvider = p
	a.ai.Prefs.Model = "fake"
	a.ai.Prefs.EnableTools = true
	a.ai.Chat.open = true
	a.ai.Chat.input.Set("question")

	a.sendAI()

	if p.calls != 1 {
		t.Fatalf("provider calls = %d", p.calls)
	}
	if len(p.req.Tools) != 0 {
		t.Fatalf("strict connection must not send tools: %+v", p.req.Tools)
	}
}
