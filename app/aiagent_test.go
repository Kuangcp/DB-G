package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"db-g/ai"
	"db-g/locales"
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
	sawTool, sawDone, sawBudget := false, false, false
	for _, ev := range events {
		switch ev.Kind {
		case AgentText:
			text.WriteString(ev.Text)
		case AgentToolCall:
			sawTool = true
		case AgentToolResult:
			if ev.ToolResult == "" || !ev.OK || ev.ResultBytes == 0 {
				t.Fatalf("bad tool result: %+v", ev)
			}
		case AgentBudgetUpdate:
			if ev.Budget == nil || ev.Budget.Round == 0 || ev.Budget.MaxToolCalls == 0 {
				t.Fatalf("bad budget: %+v", ev)
			}
			sawBudget = true
		case AgentDone:
			sawDone = true
		case AgentError:
			t.Fatalf("agent error: %v", ev.Err)
		}
	}
	if text.String() != "checkingdone" || !sawTool || !sawDone || !sawBudget {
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

func TestAgentFinishesAfterMaxRounds(t *testing.T) {
	call := ai.ToolCall{ID: "loop", Name: "run_query"}
	provider := &scriptedProvider{responses: [][]ai.Event{
		{{Kind: ai.EventToolCall, ToolCall: &call}, {Kind: ai.EventDone}},
		{{Kind: ai.EventText, Text: "final answer"}, {Kind: ai.EventDone}},
	}}
	agent := &Agent{Provider: provider, Tools: &fakeToolbox{}}
	var text strings.Builder
	err := agent.Run(context.Background(), AgentOptions{Model: "fake", MaxRounds: 1}, nil, func(ev AgentEvent) bool {
		if ev.Kind == AgentText {
			text.WriteString(ev.Text)
		}
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	if text.String() != "final answer" {
		t.Fatalf("final text: %q", text.String())
	}
	if len(provider.requests) != 2 {
		t.Fatalf("requests: %d", len(provider.requests))
	}
	final := provider.requests[1]
	if len(final.Tools) != 0 || final.ToolChoice != "" {
		t.Fatalf("final answer must not expose tools: %+v", final)
	}
	if len(final.Messages) == 0 || final.Messages[len(final.Messages)-1].Role != ai.RoleUser ||
		!strings.Contains(final.Messages[len(final.Messages)-1].Content, "budget is exhausted") {
		t.Fatalf("missing final instruction: %+v", final.Messages)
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

type blockingAgentProvider struct {
	calls int
}

func (p *blockingAgentProvider) Models(context.Context) ([]string, error) {
	return []string{"fake"}, nil
}

func (p *blockingAgentProvider) Stream(ctx context.Context, _ ai.Request) (<-chan ai.Event, error) {
	p.calls++
	ch := make(chan ai.Event, 2)
	if p.calls == 1 {
		go func() {
			<-ctx.Done()
			close(ch)
		}()
		return ch, nil
	}
	ch <- ai.Event{Kind: ai.EventText, Text: "final answer"}
	ch <- ai.Event{Kind: ai.EventDone}
	close(ch)
	return ch, nil
}

func TestAgentWallClockBudgetFinishes(t *testing.T) {
	provider := &blockingAgentProvider{}
	var text strings.Builder
	err := (&Agent{Provider: provider}).Run(context.Background(), AgentOptions{
		Model: "fake", MaxDuration: 20 * time.Millisecond, MaxRounds: 2,
	}, nil, func(ev AgentEvent) bool {
		if ev.Kind == AgentText {
			text.WriteString(ev.Text)
		}
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	if provider.calls != 2 {
		t.Fatalf("provider calls: %d", provider.calls)
	}
	if text.String() != "final answer" {
		t.Fatalf("final text: %q", text.String())
	}
}

func TestAgentTotalTokenBudgetFinishes(t *testing.T) {
	call := ai.ToolCall{ID: "call-1", Name: "run_query", Arguments: `{"sql":"select 1"}`}
	provider := &scriptedProvider{responses: [][]ai.Event{
		{
			{Kind: ai.EventToolCall, ToolCall: &call},
			{Kind: ai.EventUsage, Usage: &ai.Usage{PromptTokens: 1200, CompletionTokens: 300, TotalTokens: 1500}},
			{Kind: ai.EventDone},
		},
		{{Kind: ai.EventText, Text: "final answer"}, {Kind: ai.EventDone}},
	}}
	tools := &fakeToolbox{specs: []ai.ToolSpec{{Name: "run_query"}}}
	var text strings.Builder
	err := (&Agent{Provider: provider, Tools: tools}).Run(context.Background(), AgentOptions{
		Model: "fake", MaxRounds: 2, MaxTotalTokens: 1000, MaxOutputTokens: 32000,
	}, nil, func(ev AgentEvent) bool {
		if ev.Kind == AgentText {
			text.WriteString(ev.Text)
		}
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.calls) != 0 {
		t.Fatalf("executed %d calls, want 0", len(tools.calls))
	}
	if text.String() != "final answer" {
		t.Fatalf("final text: %q", text.String())
	}
	if len(provider.requests) != 2 {
		t.Fatalf("requests: %d", len(provider.requests))
	}
	if len(provider.requests[1].Tools) != 0 {
		t.Fatalf("final answer must not expose tools: %+v", provider.requests[1])
	}
	if !strings.Contains(provider.requests[1].Messages[len(provider.requests[1].Messages)-2].Content, "token budget exhausted") {
		t.Fatalf("missing synthetic token-budget result: %+v", provider.requests[1].Messages)
	}
}

func TestAgentUsesCustomStream(t *testing.T) {
	provider := &scriptedProvider{err: errors.New("provider stream must not be called")}
	agent := &Agent{Provider: provider}
	var text strings.Builder
	err := agent.Run(context.Background(), AgentOptions{
		Model: "fake",
		Stream: func(context.Context, ai.Request) (<-chan ai.Event, error) {
			ch := make(chan ai.Event, 2)
			ch <- ai.Event{Kind: ai.EventText, Text: "custom"}
			ch <- ai.Event{Kind: ai.EventDone}
			close(ch)
			return ch, nil
		},
	}, nil, func(ev AgentEvent) bool {
		if ev.Kind == AgentText {
			text.WriteString(ev.Text)
		}
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	if text.String() != "custom" {
		t.Fatalf("text: %q", text.String())
	}
	if len(provider.requests) != 0 {
		t.Fatalf("provider.Stream was called: %d", len(provider.requests))
	}
}

func TestTrimAgentConversationCompactsBeforeDropping(t *testing.T) {
	call := ai.ToolCall{ID: "1", Name: "run_query", Arguments: `{"sql":"select 1"}`}
	msgs := []ai.Message{
		{Role: ai.RoleSystem, Content: "system"},
		{Role: ai.RoleUser, Content: "question"},
		{Role: ai.RoleAssistant, Content: "looking", ToolCalls: []ai.ToolCall{call}},
		{Role: ai.RoleTool, Content: strings.Repeat("x", 4000), ToolCallID: "1"},
		{Role: ai.RoleAssistant, Content: "answer"},
	}
	got := trimAgentConversation(msgs, 400)
	if len(got) != 5 {
		t.Fatalf("tool round should be compacted, not dropped: %+v", got)
	}
	if !strings.Contains(got[3].Content, "[compacted run_query]") ||
		!strings.Contains(got[3].Content, "compacted; re-run if needed") {
		t.Fatalf("tool result not compacted: %q", got[3].Content)
	}
	if len([]rune(got[3].Content)) >= 4000 {
		t.Fatalf("tool result was not shortened: %d runes", len([]rune(got[3].Content)))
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

func TestAgentAssignsToolCallIDsBeforeAssistantMessage(t *testing.T) {
	call := ai.ToolCall{Name: "run_query", Arguments: `{"sql":"select 1"}`}
	provider := &scriptedProvider{responses: [][]ai.Event{
		{{Kind: ai.EventToolCall, ToolCall: &call}, {Kind: ai.EventDone}},
		{{Kind: ai.EventText, Text: "done"}, {Kind: ai.EventDone}},
	}}
	tools := &fakeToolbox{specs: []ai.ToolSpec{{Name: "run_query"}}}
	if err := (&Agent{Provider: provider, Tools: tools}).Run(context.Background(), AgentOptions{Model: "fake"}, nil, func(AgentEvent) bool { return true }); err != nil {
		t.Fatal(err)
	}
	msgs := provider.requests[1].Messages
	assistant, result := msgs[len(msgs)-2], msgs[len(msgs)-1]
	if len(assistant.ToolCalls) != 1 || assistant.ToolCalls[0].ID == "" {
		t.Fatalf("assistant call id: %+v", assistant.ToolCalls)
	}
	if result.ToolCallID != assistant.ToolCalls[0].ID {
		t.Fatalf("result id %q != call id %q", result.ToolCallID, assistant.ToolCalls[0].ID)
	}
}

func TestAgentDedupesSameToolCallInRound(t *testing.T) {
	a := ai.ToolCall{ID: "a", Name: "run_query", Arguments: `{"sql":"select 1"}`}
	b := ai.ToolCall{ID: "b", Name: "run_query", Arguments: `{"sql":"select 1"}`}
	provider := &scriptedProvider{responses: [][]ai.Event{
		{{Kind: ai.EventToolCall, ToolCall: &a}, {Kind: ai.EventToolCall, ToolCall: &b}, {Kind: ai.EventDone}},
		{{Kind: ai.EventText, Text: "done"}, {Kind: ai.EventDone}},
	}}
	tools := &fakeToolbox{specs: []ai.ToolSpec{{Name: "run_query"}}}
	var results []AgentEvent
	err := (&Agent{Provider: provider, Tools: tools}).Run(context.Background(), AgentOptions{Model: "fake"}, nil, func(ev AgentEvent) bool {
		if ev.Kind == AgentToolResult {
			results = append(results, ev)
		}
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.calls) != 1 {
		t.Fatalf("executed %d calls, want 1", len(tools.calls))
	}
	if len(results) != 2 || !results[1].Cached {
		t.Fatalf("results: %+v", results)
	}
}

func TestAgentTotalToolCallBudgetFinishes(t *testing.T) {
	first := ai.ToolCall{ID: "call-1", Name: "run_query", Arguments: `{"sql":"select 1"}`}
	second := ai.ToolCall{ID: "call-2", Name: "run_query", Arguments: `{"sql":"select 2"}`}
	provider := &scriptedProvider{responses: [][]ai.Event{
		{{Kind: ai.EventToolCall, ToolCall: &first}, {Kind: ai.EventDone}},
		{{Kind: ai.EventToolCall, ToolCall: &second}, {Kind: ai.EventDone}},
		{{Kind: ai.EventText, Text: "final answer"}, {Kind: ai.EventDone}},
	}}
	tools := &fakeToolbox{specs: []ai.ToolSpec{{Name: "run_query"}}}
	var text strings.Builder
	err := (&Agent{Provider: provider, Tools: tools}).Run(context.Background(), AgentOptions{
		Model: "fake", MaxRounds: 5, MaxTotalToolCalls: 1,
	}, nil, func(ev AgentEvent) bool {
		if ev.Kind == AgentText {
			text.WriteString(ev.Text)
		}
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.calls) != 1 {
		t.Fatalf("executed %d calls, want 1", len(tools.calls))
	}
	if text.String() != "final answer" {
		t.Fatalf("final text: %q", text.String())
	}
	if len(provider.requests) != 3 {
		t.Fatalf("requests: %d", len(provider.requests))
	}
	final := provider.requests[2]
	if len(final.Tools) != 0 {
		t.Fatalf("final answer must not expose tools: %+v", final)
	}
	if !strings.Contains(final.Messages[len(final.Messages)-2].Content, "tool call budget exhausted") {
		t.Fatalf("missing synthetic tool result: %+v", final.Messages)
	}
}

func TestAgentToolResultBudgetTruncates(t *testing.T) {
	call := ai.ToolCall{ID: "call", Name: "run_query", Arguments: `{"sql":"select 1"}`}
	provider := &scriptedProvider{responses: [][]ai.Event{
		{{Kind: ai.EventToolCall, ToolCall: &call}, {Kind: ai.EventDone}},
		{{Kind: ai.EventText, Text: "done"}, {Kind: ai.EventDone}},
	}}
	tools := &fakeToolbox{
		specs:   []ai.ToolSpec{{Name: "run_query"}},
		results: map[string]string{"run_query": strings.Repeat("x", 4000)},
	}
	var result AgentEvent
	err := (&Agent{Provider: provider, Tools: tools}).Run(context.Background(), AgentOptions{
		Model: "fake", MaxToolResultTokens: 100,
	}, nil, func(ev AgentEvent) bool {
		if ev.Kind == AgentToolResult {
			result = ev
		}
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Truncated || len(result.ToolResult) >= 4000 || !strings.Contains(result.ToolResult, "truncated to fit") {
		t.Fatalf("result: %+v", result)
	}
}

func TestAgentPromptBudgetExceeded(t *testing.T) {
	provider := &scriptedProvider{responses: [][]ai.Event{{{Kind: ai.EventDone}}}}
	err := (&Agent{Provider: provider}).Run(context.Background(), AgentOptions{
		Model: "fake", MaxPromptTokens: 480,
	}, []ai.Message{{Role: ai.RoleUser, Content: strings.Repeat("x", 5000)}}, func(AgentEvent) bool { return true })
	if err == nil || !strings.Contains(err.Error(), "prompt budget exceeded") {
		t.Fatalf("err = %v", err)
	}
	if len(provider.requests) != 0 {
		t.Fatalf("provider must not be called over budget: %d", len(provider.requests))
	}
}

type barrierToolbox struct {
	started chan struct{}
	release chan struct{}
}

func (b *barrierToolbox) Specs() []ai.ToolSpec {
	return []ai.ToolSpec{{Name: "describe_table"}}
}

func (b *barrierToolbox) ToolConcurrency() int { return 3 }

func (b *barrierToolbox) Execute(context.Context, ai.ToolCall) (string, error) {
	b.started <- struct{}{}
	<-b.release
	return `{"ok":true}`, nil
}

func TestAgentRunsIndependentToolsInParallel(t *testing.T) {
	first := ai.ToolCall{ID: "a", Name: "describe_table", Arguments: `{"table":"a"}`}
	second := ai.ToolCall{ID: "b", Name: "describe_table", Arguments: `{"table":"b"}`}
	third := ai.ToolCall{ID: "c", Name: "describe_table", Arguments: `{"table":"c"}`}
	provider := &scriptedProvider{responses: [][]ai.Event{
		{
			{Kind: ai.EventToolCall, ToolCall: &first},
			{Kind: ai.EventToolCall, ToolCall: &second},
			{Kind: ai.EventToolCall, ToolCall: &third},
			{Kind: ai.EventDone},
		},
		{{Kind: ai.EventText, Text: "done"}, {Kind: ai.EventDone}},
	}}
	tools := &barrierToolbox{started: make(chan struct{}, 3), release: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		done <- (&Agent{Provider: provider, Tools: tools}).Run(context.Background(), AgentOptions{
			Model: "fake",
		}, nil, func(AgentEvent) bool { return true })
	}()
	for range 3 {
		select {
		case <-tools.started:
		case <-time.After(2 * time.Second):
			t.Fatal("independent tools did not start concurrently")
		}
	}
	close(tools.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestAgentEmitsMetrics(t *testing.T) {
	call := ai.ToolCall{ID: "call-1", Name: "run_query", Arguments: `{"sql":"select 1"}`}
	provider := &scriptedProvider{responses: [][]ai.Event{
		{{Kind: ai.EventToolCall, ToolCall: &call}, {Kind: ai.EventDone}},
		{{Kind: ai.EventText, Text: "done"}, {Kind: ai.EventDone}},
	}}
	tools := &fakeToolbox{specs: []ai.ToolSpec{{Name: "run_query"}}}
	var metrics []AgentMetrics
	err := (&Agent{Provider: provider, Tools: tools}).Run(context.Background(), AgentOptions{
		Model: "fake", RunID: "run-test",
		OnMetrics: func(m AgentMetrics) { metrics = append(metrics, m) },
	}, nil, func(AgentEvent) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	var rounds int
	var total *AgentMetrics
	for i := range metrics {
		m := metrics[i]
		if m.RunID != "run-test" {
			t.Fatalf("run id: %+v", m)
		}
		if m.Round == 0 {
			total = &metrics[i]
			continue
		}
		rounds++
		if m.Round == 1 && m.ToolCalls != 1 {
			t.Fatalf("round 1 tools: %+v", m)
		}
		if m.PromptTokens <= 0 || m.CompletionTokens <= 0 || m.RunDuration < 0 {
			t.Fatalf("round tokens: %+v", m)
		}
	}
	if rounds != 2 {
		t.Fatalf("round metrics = %d", rounds)
	}
	if total == nil || total.Rounds != 2 || total.ToolCalls != 1 || total.TotalTokens <= 0 ||
		total.RunDuration < 0 {
		t.Fatalf("total metrics: %+v", total)
	}
}

func TestAgentEmitsMetricsWithToolError(t *testing.T) {
	call := ai.ToolCall{ID: "call-1", Name: "run_query"}
	provider := &scriptedProvider{responses: [][]ai.Event{
		{{Kind: ai.EventToolCall, ToolCall: &call}, {Kind: ai.EventDone}},
		{{Kind: ai.EventText, Text: "done"}, {Kind: ai.EventDone}},
	}}
	tools := &fakeToolbox{specs: []ai.ToolSpec{{Name: "run_query"}}, err: errors.New("boom")}
	var total *AgentMetrics
	err := (&Agent{Provider: provider, Tools: tools}).Run(context.Background(), AgentOptions{
		Model: "fake",
		OnMetrics: func(m AgentMetrics) {
			if m.Round == 0 {
				x := m
				total = &x
			}
		},
	}, nil, func(AgentEvent) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	if total == nil || total.ToolErrors != 1 {
		t.Fatalf("tool error metric: %+v", total)
	}
}

func TestAgentToolValidationAcceptsValidArguments(t *testing.T) {
	specs := []ai.ToolSpec{
		{Name: "run_query", Parameters: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"sql":{"type":"string"},"maxRows":{"type":"integer","minimum":1,"maximum":200}},"required":["sql"]}`)},
		{Name: "list_connections", Parameters: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{}}`)},
	}
	validators := agentToolValidators(specs)
	for _, call := range []ai.ToolCall{
		{Name: "run_query", Arguments: `{"sql":"select 1","maxRows":10}`},
		{Name: "run_query", Arguments: `{"sql":"select 1"}`},
		{Name: "list_connections", Arguments: `{}`},
		{Name: "list_connections", Arguments: ``},
	} {
		if err := validateAgentToolArguments(validators, call); err != nil {
			t.Fatalf("valid call %s %s rejected: %v", call.Name, call.Arguments, err)
		}
	}
	for _, call := range []ai.ToolCall{
		{Name: "run_query", Arguments: `{}`},
		{Name: "run_query", Arguments: `{"sql":1}`},
		{Name: "run_query", Arguments: `{"sql":"select 1","maxRows":500}`},
		{Name: "run_query", Arguments: `{"sql":"select 1","extra":true}`},
	} {
		if err := validateAgentToolArguments(validators, call); err == nil {
			t.Fatalf("invalid call %s %s accepted", call.Name, call.Arguments)
		}
	}
}

func TestAgentValidatesToolArguments(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","properties":{"sql":{"type":"string"}},"required":["sql"],"additionalProperties":false}`)
	cases := []struct {
		name string
		args string
	}{
		{"missing required", `{}`},
		{"wrong type", `{"sql":123}`},
		{"extra property", `{"sql":"select 1","extra":true}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			call := ai.ToolCall{ID: "call-1", Name: "run_query", Arguments: tc.args}
			provider := &scriptedProvider{responses: [][]ai.Event{
				{{Kind: ai.EventToolCall, ToolCall: &call}, {Kind: ai.EventDone}},
				{{Kind: ai.EventText, Text: "fixed"}, {Kind: ai.EventDone}},
			}}
			tools := &fakeToolbox{specs: []ai.ToolSpec{{Name: "run_query", Parameters: schema}}}
			var result string
			err := (&Agent{Provider: provider, Tools: tools}).Run(context.Background(), AgentOptions{Model: "fake"}, nil, func(ev AgentEvent) bool {
				if ev.Kind == AgentToolResult {
					result = ev.ToolResult
				}
				return true
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(tools.calls) != 0 {
				t.Fatalf("invalid arguments reached the executor: %+v", tools.calls)
			}
			if !strings.Contains(result, "invalid tool arguments") || !strings.Contains(result, "fix the JSON arguments") {
				t.Fatalf("validation error not fed back: %q", result)
			}
			msgs := provider.requests[1].Messages
			if len(msgs) == 0 || msgs[len(msgs)-1].Role != ai.RoleTool ||
				!strings.Contains(msgs[len(msgs)-1].Content, "invalid tool arguments") {
				t.Fatalf("tool error missing from follow-up: %+v", msgs)
			}
		})
	}
}

func TestAgentDetectsRepeatedToolRound(t *testing.T) {
	call := ai.ToolCall{ID: "call-1", Name: "run_query", Arguments: `{"sql":"select 1"}`}
	provider := &scriptedProvider{responses: [][]ai.Event{
		{{Kind: ai.EventToolCall, ToolCall: &call}, {Kind: ai.EventDone}},
		{{Kind: ai.EventToolCall, ToolCall: &call}, {Kind: ai.EventDone}},
		{{Kind: ai.EventText, Text: "final answer"}, {Kind: ai.EventDone}},
	}}
	tools := &fakeToolbox{specs: []ai.ToolSpec{{Name: "run_query"}}}
	var text strings.Builder
	sawLoop := false
	err := (&Agent{Provider: provider, Tools: tools}).Run(context.Background(), AgentOptions{
		Model: "fake", MaxRounds: 4,
	}, nil, func(ev AgentEvent) bool {
		if ev.Kind == AgentText {
			text.WriteString(ev.Text)
		}
		if ev.Kind == AgentBudgetUpdate && ev.Budget != nil && ev.Budget.Loop {
			sawLoop = true
		}
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.calls) != 1 {
		t.Fatalf("executed %d calls, want 1", len(tools.calls))
	}
	if !sawLoop {
		t.Fatal("loop budget event missing")
	}
	if text.String() != "final answer" {
		t.Fatalf("final text: %q", text.String())
	}
	if len(provider.requests) != 3 {
		t.Fatalf("requests: %d", len(provider.requests))
	}
	final := provider.requests[2]
	if len(final.Tools) != 0 {
		t.Fatalf("final answer must not expose tools: %+v", final)
	}
	if !strings.Contains(final.Messages[len(final.Messages)-2].Content, "repeated tool calls") {
		t.Fatalf("missing synthetic loop result: %+v", final.Messages)
	}
}

func TestAgentDetectsThirdNonConsecutiveRepeat(t *testing.T) {
	a := ai.ToolCall{ID: "a", Name: "run_query", Arguments: `{"sql":"select 1"}`}
	b := ai.ToolCall{ID: "b", Name: "run_query", Arguments: `{"sql":"select 2"}`}
	provider := &scriptedProvider{responses: [][]ai.Event{
		{{Kind: ai.EventToolCall, ToolCall: &a}, {Kind: ai.EventDone}},
		{{Kind: ai.EventToolCall, ToolCall: &b}, {Kind: ai.EventDone}},
		{{Kind: ai.EventToolCall, ToolCall: &a}, {Kind: ai.EventDone}},
		{{Kind: ai.EventToolCall, ToolCall: &b}, {Kind: ai.EventDone}},
		{{Kind: ai.EventToolCall, ToolCall: &a}, {Kind: ai.EventDone}},
		{{Kind: ai.EventText, Text: "final answer"}, {Kind: ai.EventDone}},
	}}
	tools := &fakeToolbox{specs: []ai.ToolSpec{{Name: "run_query"}}}
	sawLoop := false
	err := (&Agent{Provider: provider, Tools: tools}).Run(context.Background(), AgentOptions{
		Model: "fake", MaxRounds: 6,
	}, nil, func(ev AgentEvent) bool {
		if ev.Kind == AgentBudgetUpdate && ev.Budget != nil && ev.Budget.Loop {
			sawLoop = true
		}
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	if !sawLoop {
		t.Fatal("third repeat was not detected")
	}
	if len(tools.calls) != 4 {
		t.Fatalf("executed %d calls, want 4", len(tools.calls))
	}
}

func TestAgentStopsAfterTwoInvalidArgumentErrors(t *testing.T) {
	first := ai.ToolCall{ID: "call-1", Name: "run_query", Arguments: `{bad1`}
	second := ai.ToolCall{ID: "call-2", Name: "run_query", Arguments: `{bad2`}
	provider := &scriptedProvider{responses: [][]ai.Event{
		{{Kind: ai.EventToolCall, ToolCall: &first}, {Kind: ai.EventDone}},
		{{Kind: ai.EventToolCall, ToolCall: &second}, {Kind: ai.EventDone}},
	}}
	tools := &fakeToolbox{specs: []ai.ToolSpec{{Name: "run_query"}}, err: &ToolInputError{Err: errors.New("bad json")}}
	err := (&Agent{Provider: provider, Tools: tools}).Run(context.Background(), AgentOptions{
		Model: "fake", MaxRounds: 4,
	}, nil, func(AgentEvent) bool { return true })
	if err == nil || !strings.Contains(err.Error(), "invalid twice") {
		t.Fatalf("err = %v", err)
	}
	if len(tools.calls) != 2 {
		t.Fatalf("executed %d calls, want 2", len(tools.calls))
	}
}

func TestAgentApprovalDeniedSkipsExecution(t *testing.T) {
	call := ai.ToolCall{ID: "call-1", Name: "run_query", Arguments: `{"sql":"select 1"}`}
	provider := &scriptedProvider{responses: [][]ai.Event{
		{{Kind: ai.EventToolCall, ToolCall: &call}, {Kind: ai.EventDone}},
		{{Kind: ai.EventText, Text: "denied"}, {Kind: ai.EventDone}},
	}}
	tools := &fakeToolbox{specs: []ai.ToolSpec{{Name: "run_query"}}}
	var denied bool
	err := (&Agent{Provider: provider, Tools: tools}).Run(context.Background(), AgentOptions{
		Model: "fake",
		Approve: func(context.Context, ai.ToolCall) (bool, error) {
			denied = true
			return false, nil
		},
	}, nil, func(ev AgentEvent) bool {
		if ev.Kind == AgentToolResult && !ev.Denied {
			t.Fatalf("denied tool result missing flag: %+v", ev)
		}
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	if !denied || len(tools.calls) != 0 {
		t.Fatalf("approval=%v executed=%d", denied, len(tools.calls))
	}
	msgs := provider.requests[1].Messages
	if len(msgs) == 0 || msgs[len(msgs)-1].Role != ai.RoleTool ||
		!strings.Contains(msgs[len(msgs)-1].Content, locales.AiToolDeniedResult()) {
		t.Fatalf("denial result missing: %+v", msgs)
	}
}
