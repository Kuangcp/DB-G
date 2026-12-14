package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"db-g/ai"
)

// 这些场景是确定性的 golden trajectory：固定 provider 与工具结果，用来守住
// 工具选择、参数校验、预算收尾和循环检测，不依赖真实模型。
type agentEvalScenario struct {
	name          string
	specs         []ai.ToolSpec
	responses     [][]ai.Event
	opts          AgentOptions
	toolErr       error
	wantTools     []string
	wantFinal     string
	wantLoop      bool
	wantFinalTool bool
}

func TestAgentEvalGoldenScenarios(t *testing.T) {
	runQuery := ai.ToolCall{ID: "q1", Name: "run_query", Arguments: `{"sql":"SELECT 1"}`}
	listTables := ai.ToolCall{ID: "t1", Name: "list_tables", Arguments: `{}`}
	describe := ai.ToolCall{ID: "d1", Name: "describe_table", Arguments: `{"table":"orders"}`}
	explain := ai.ToolCall{ID: "e1", Name: "explain_query", Arguments: `{"sql":"SELECT * FROM orders"}`}
	listSchemas := ai.ToolCall{ID: "s1", Name: "list_schemas", Arguments: `{}`}
	search := ai.ToolCall{ID: "r1", Name: "search_objects", Arguments: `{"query":"order"}`}
	ddl := ai.ToolCall{ID: "ddl1", Name: "table_ddl", Arguments: `{"table":"orders"}`}
	stats := ai.ToolCall{ID: "st1", Name: "table_stats", Arguments: `{"table":"orders"}`}
	secondQuery := ai.ToolCall{ID: "q2", Name: "run_query", Arguments: `{"sql":"SELECT 2"}`}
	invalid := ai.ToolCall{ID: "bad", Name: "run_query", Arguments: `{"sql":123}`}
	schema := json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"sql":{"type":"string"}},"required":["sql"]}`)

	scenarios := []agentEvalScenario{
		{
			name: "schema discovery",
			specs: []ai.ToolSpec{
				{Name: "list_tables"},
				{Name: "describe_table"},
			},
			responses: [][]ai.Event{
				{{Kind: ai.EventToolCall, ToolCall: &listTables}, {Kind: ai.EventDone}},
				{{Kind: ai.EventToolCall, ToolCall: &describe}, {Kind: ai.EventDone}},
				{{Kind: ai.EventText, Text: "orders has id and total"}, {Kind: ai.EventDone}},
			},
			wantTools: []string{"list_tables", "describe_table"},
			wantFinal: "orders has id and total",
		},
		{
			name:  "query diagnosis",
			specs: []ai.ToolSpec{{Name: "explain_query"}},
			responses: [][]ai.Event{
				{{Kind: ai.EventToolCall, ToolCall: &explain}, {Kind: ai.EventDone}},
				{{Kind: ai.EventText, Text: "add an index on orders(created_at)"}, {Kind: ai.EventDone}},
			},
			wantTools: []string{"explain_query"},
			wantFinal: "add an index",
		},
		{
			name:  "schema listing",
			specs: []ai.ToolSpec{{Name: "list_schemas"}},
			responses: [][]ai.Event{
				{{Kind: ai.EventToolCall, ToolCall: &listSchemas}, {Kind: ai.EventDone}},
				{{Kind: ai.EventText, Text: "two schemas"}, {Kind: ai.EventDone}},
			},
			wantTools: []string{"list_schemas"},
			wantFinal: "two schemas",
		},
		{
			name:  "object search",
			specs: []ai.ToolSpec{{Name: "search_objects"}},
			responses: [][]ai.Event{
				{{Kind: ai.EventToolCall, ToolCall: &search}, {Kind: ai.EventDone}},
				{{Kind: ai.EventText, Text: "found orders"}, {Kind: ai.EventDone}},
			},
			wantTools: []string{"search_objects"},
			wantFinal: "found orders",
		},
		{
			name:  "ddl inspection",
			specs: []ai.ToolSpec{{Name: "table_ddl"}},
			responses: [][]ai.Event{
				{{Kind: ai.EventToolCall, ToolCall: &ddl}, {Kind: ai.EventDone}},
				{{Kind: ai.EventText, Text: "orders has a primary key"}, {Kind: ai.EventDone}},
			},
			wantTools: []string{"table_ddl"},
			wantFinal: "primary key",
		},
		{
			name:  "table stats",
			specs: []ai.ToolSpec{{Name: "table_stats"}},
			responses: [][]ai.Event{
				{{Kind: ai.EventToolCall, ToolCall: &stats}, {Kind: ai.EventDone}},
				{{Kind: ai.EventText, Text: "about 100 rows"}, {Kind: ai.EventDone}},
			},
			wantTools: []string{"table_stats"},
			wantFinal: "100 rows",
		},
		{
			name:  "approval denied",
			specs: []ai.ToolSpec{{Name: "run_query"}},
			responses: [][]ai.Event{
				{{Kind: ai.EventToolCall, ToolCall: &runQuery}, {Kind: ai.EventDone}},
				{{Kind: ai.EventText, Text: "not executed"}, {Kind: ai.EventDone}},
			},
			opts: AgentOptions{Approve: func(context.Context, ai.ToolCall) (bool, error) {
				return false, nil
			}},
			wantFinal: "not executed",
		},
		{
			name:  "total tool budget",
			specs: []ai.ToolSpec{{Name: "run_query"}},
			responses: [][]ai.Event{
				{{Kind: ai.EventToolCall, ToolCall: &runQuery}, {Kind: ai.EventDone}},
				{{Kind: ai.EventToolCall, ToolCall: &secondQuery}, {Kind: ai.EventDone}},
				{{Kind: ai.EventText, Text: "partial evidence"}, {Kind: ai.EventDone}},
			},
			opts:          AgentOptions{MaxTotalToolCalls: 1},
			wantTools:     []string{"run_query"},
			wantFinal:     "partial evidence",
			wantFinalTool: true,
		},
		{
			name:  "per-round tool budget",
			specs: []ai.ToolSpec{{Name: "run_query"}},
			responses: [][]ai.Event{
				{
					{Kind: ai.EventToolCall, ToolCall: &runQuery},
					{Kind: ai.EventToolCall, ToolCall: &secondQuery},
					{Kind: ai.EventDone},
				},
				{{Kind: ai.EventText, Text: "one of two"}, {Kind: ai.EventDone}},
			},
			opts:          AgentOptions{MaxToolCalls: 1},
			wantTools:     []string{"run_query"},
			wantFinal:     "one of two",
			wantFinalTool: true,
		},
		{
			name:  "invalid arguments recover",
			specs: []ai.ToolSpec{{Name: "run_query", Parameters: schema}},
			responses: [][]ai.Event{
				{{Kind: ai.EventToolCall, ToolCall: &invalid}, {Kind: ai.EventDone}},
				{{Kind: ai.EventToolCall, ToolCall: &runQuery}, {Kind: ai.EventDone}},
				{{Kind: ai.EventText, Text: "recovered"}, {Kind: ai.EventDone}},
			},
			wantTools: []string{"run_query"},
			wantFinal: "recovered",
		},
		{
			name:  "tool error recover",
			specs: []ai.ToolSpec{{Name: "run_query"}},
			responses: [][]ai.Event{
				{{Kind: ai.EventToolCall, ToolCall: &runQuery}, {Kind: ai.EventDone}},
				{{Kind: ai.EventText, Text: "query failed, showing schema instead"}, {Kind: ai.EventDone}},
			},
			toolErr:   errors.New("syntax error"),
			wantTools: []string{"run_query"},
			wantFinal: "showing schema instead",
		},
		{
			name:  "budget final answer",
			specs: []ai.ToolSpec{{Name: "run_query"}},
			responses: [][]ai.Event{
				{{Kind: ai.EventToolCall, ToolCall: &runQuery}, {Kind: ai.EventDone}},
				{{Kind: ai.EventText, Text: "final from evidence"}, {Kind: ai.EventDone}},
			},
			opts:          AgentOptions{MaxRounds: 1},
			wantTools:     []string{"run_query"},
			wantFinal:     "final from evidence",
			wantFinalTool: true,
		},
		{
			name:  "repeated loop stops",
			specs: []ai.ToolSpec{{Name: "run_query"}},
			responses: [][]ai.Event{
				{{Kind: ai.EventToolCall, ToolCall: &runQuery}, {Kind: ai.EventDone}},
				{{Kind: ai.EventToolCall, ToolCall: &runQuery}, {Kind: ai.EventDone}},
				{{Kind: ai.EventText, Text: "stopped loop"}, {Kind: ai.EventDone}},
			},
			wantTools: []string{"run_query"},
			wantFinal: "stopped loop",
			wantLoop:  true,
		},
	}

	for _, tc := range scenarios {
		t.Run(tc.name, func(t *testing.T) {
			provider := &scriptedProvider{responses: tc.responses}
			tools := &fakeToolbox{specs: tc.specs, err: tc.toolErr}
			opts := tc.opts
			opts.Model = "fake"
			var events []AgentEvent
			err := (&Agent{Provider: provider, Tools: tools}).Run(context.Background(), opts, nil, func(ev AgentEvent) bool {
				events = append(events, ev)
				return true
			})
			if err != nil {
				t.Fatalf("run: %v", err)
			}
			if len(tools.calls) != len(tc.wantTools) {
				t.Fatalf("executed tools: %+v want %v", tools.calls, tc.wantTools)
			}
			for i, name := range tc.wantTools {
				if tools.calls[i].Name != name {
					t.Fatalf("tool[%d] = %s want %s", i, tools.calls[i].Name, name)
				}
			}
			var text strings.Builder
			sawLoop := false
			for _, ev := range events {
				if ev.Kind == AgentText {
					text.WriteString(ev.Text)
				}
				if ev.Kind == AgentBudgetUpdate && ev.Budget != nil && ev.Budget.Loop {
					sawLoop = true
				}
			}
			if tc.wantFinal != "" && !strings.Contains(text.String(), tc.wantFinal) {
				t.Fatalf("final text = %q want %q", text.String(), tc.wantFinal)
			}
			if sawLoop != tc.wantLoop {
				t.Fatalf("loop=%v want %v", sawLoop, tc.wantLoop)
			}
			if tc.wantFinalTool {
				last := provider.requests[len(provider.requests)-1]
				if len(last.Tools) != 0 {
					t.Fatalf("final request still exposes tools: %+v", last)
				}
			}
		})
	}
}
