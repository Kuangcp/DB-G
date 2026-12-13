package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	"db-g/ai"
)

type scriptedProvider struct {
	responses [][]ai.Event
	requests  []ai.Request
	err       error
}

func (p *scriptedProvider) Models(context.Context) ([]string, error) { return []string{"fake"}, nil }

func (p *scriptedProvider) Stream(_ context.Context, req ai.Request) (<-chan ai.Event, error) {
	p.requests = append(p.requests, req)
	if p.err != nil {
		return nil, p.err
	}
	idx := len(p.requests) - 1
	if idx >= len(p.responses) {
		idx = len(p.responses) - 1
	}
	ch := make(chan ai.Event, len(p.responses[idx]))
	for _, ev := range p.responses[idx] {
		ch <- ev
	}
	close(ch)
	return ch, nil
}

type fakeToolbox struct {
	specs   []ai.ToolSpec
	results map[string]string
	err     error
	calls   []ai.ToolCall
}

func (f *fakeToolbox) Specs() []ai.ToolSpec { return f.specs }

func (f *fakeToolbox) Execute(_ context.Context, call ai.ToolCall) (string, error) {
	f.calls = append(f.calls, call)
	if f.err != nil {
		return "", f.err
	}
	if out, ok := f.results[call.Name]; ok {
		return out, nil
	}
	return `{"ok":true}`, nil
}

func TestAgentRunsToolThenAnswers(t *testing.T) {
	call := ai.ToolCall{ID: "call-1", Name: "run_query", Arguments: `{"sql":"select 1"}`}
	provider := &scriptedProvider{responses: [][]ai.Event{
		{
			{Kind: ai.EventText, Text: "checking"},
			{Kind: ai.EventToolCall, ToolCall: &call},
			{Kind: ai.EventDone},
		},
		{
			{Kind: ai.EventText, Text: "done"},
			{Kind: ai.EventDone},
		},
	}}
	tools := &fakeToolbox{
		specs:   []ai.ToolSpec{{Name: "run_query", Description: "run"}},
		results: map[string]string{"run_query": `{"rows":[[1]]}`},
	}
	agent := &Agent{Provider: provider, Tools: tools}
	var events []AgentEvent
	err := agent.Run(context.Background(), AgentOptions{Model: "fake"}, []ai.Message{
		{Role: ai.RoleUser, Content: "check"},
	}, func(ev AgentEvent) bool {
		events = append(events, ev)
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.calls) != 1 || tools.calls[0].ID != "call-1" {
		t.Fatalf("tool calls: %+v", tools.calls)
	}
	if len(provider.requests) != 2 {
		t.Fatalf("requests: %d", len(provider.requests))
	}
	second := provider.requests[1].Messages
	if len(second) < 3 {
		t.Fatalf("second request messages: %+v", second)
	}
	assistant := second[len(second)-2]
	toolMsg := second[len(second)-1]
	if len(assistant.ToolCalls) != 1 || assistant.ToolCalls[0].Name != "run_query" {
		t.Fatalf("assistant tool call: %+v", assistant)
	}
	if toolMsg.Role != ai.RoleTool || toolMsg.ToolCallID != "call-1" || !strings.Contains(toolMsg.Content, "rows") {
		t.Fatalf("tool result: %+v", toolMsg)
	}
	var text strings.Builder
	sawTool, sawDone := false, false
	for _, ev := range events {
		switch ev.Kind {
		case AgentText:
			text.WriteString(ev.Text)
		case AgentToolCall:
			sawTool = true
		case AgentToolResult:
			if ev.ToolResult == "" {
				t.Fatal("empty tool result")
			}
		case AgentDone:
			sawDone = true
		case AgentError:
			t.Fatalf("agent error: %v", ev.Err)
		}
	}
	if text.String() != "checkingdone" || !sawTool || !sawDone {
		t.Fatalf("events: %+v", events)
	}
}

func TestAgentToolErrorIsFedBack(t *testing.T) {
	call := ai.ToolCall{ID: "call-1", Name: "run_query"}
	provider := &scriptedProvider{responses: [][]ai.Event{
		{{Kind: ai.EventToolCall, ToolCall: &call}, {Kind: ai.EventDone}},
		{{Kind: ai.EventText, Text: "retry"}, {Kind: ai.EventDone}},
	}}
	agent := &Agent{Provider: provider, Tools: &fakeToolbox{err: errors.New("boom")}}
	var got string
	err := agent.Run(context.Background(), AgentOptions{Model: "fake"}, nil, func(ev AgentEvent) bool {
		if ev.Kind == AgentToolResult {
			got = ev.ToolResult
		}
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "boom") {
		t.Fatalf("tool result: %q", got)
	}
	msgs := provider.requests[1].Messages
	if len(msgs) == 0 || msgs[len(msgs)-1].Role != ai.RoleTool ||
		!strings.Contains(msgs[len(msgs)-1].Content, "boom") {
		t.Fatalf("messages: %+v", msgs)
	}
}

func TestAgentStopsAfterMaxRounds(t *testing.T) {
	call := ai.ToolCall{ID: "loop", Name: "run_query"}
	provider := &scriptedProvider{responses: [][]ai.Event{
		{{Kind: ai.EventToolCall, ToolCall: &call}, {Kind: ai.EventDone}},
	}}
	agent := &Agent{Provider: provider, Tools: &fakeToolbox{}}
	err := agent.Run(context.Background(), AgentOptions{Model: "fake", MaxRounds: 1}, nil, func(AgentEvent) bool {
		return true
	})
	if err == nil || !strings.Contains(err.Error(), "stopped after 1 rounds") {
		t.Fatalf("err = %v", err)
	}
}

func TestAgentProviderError(t *testing.T) {
	agent := &Agent{Provider: &scriptedProvider{err: errors.New("network")}}
	err := agent.Run(context.Background(), AgentOptions{Model: "fake"}, nil, func(AgentEvent) bool {
		return true
	})
	if err == nil || !strings.Contains(err.Error(), "network") {
		t.Fatalf("err = %v", err)
	}
}

func TestTrimAgentConversationDropsOldToolRound(t *testing.T) {
	call := ai.ToolCall{ID: "1", Name: "run_query", Arguments: `{"sql":"select 1"}`}
	msgs := []ai.Message{
		{Role: ai.RoleSystem, Content: "system"},
		{Role: ai.RoleUser, Content: "question"},
		{Role: ai.RoleAssistant, Content: "looking", ToolCalls: []ai.ToolCall{call}},
		{Role: ai.RoleTool, Content: strings.Repeat("x", 2000), ToolCallID: "1"},
		{Role: ai.RoleAssistant, Content: "answer"},
	}
	got := trimAgentConversation(msgs, 100)
	if len(got) != 4 {
		t.Fatalf("trimmed: %+v", got)
	}
	if got[2].Role != ai.RoleAssistant || got[2].Content != "looking" || len(got[2].ToolCalls) != 0 {
		t.Fatalf("old assistant narration must remain without tool calls: %+v", got[2])
	}
	if got[3].Content != "answer" {
		t.Fatalf("latest answer lost: %+v", got)
	}
}
