package ui

import (
	"context"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"db-g/ai"
	"db-g/ai/plan"
	"db-g/engine"
	"db-g/locales"
)

type fakePlanSession struct {
	opts engine.ExplainOptions
	sql  string
	err  error
	caps engine.Capabilities
}

func (s *fakePlanSession) Open(context.Context) error { return nil }
func (s *fakePlanSession) Close() error               { return nil }
func (s *fakePlanSession) Cancel() bool               { return false }
func (s *fakePlanSession) Caps() engine.Capabilities {
	if s.caps != 0 {
		return s.caps
	}
	return engine.CapExplain | engine.CapExplainAnalyze | engine.CapObjects | engine.CapColumns
}
func (s *fakePlanSession) RunStatement(context.Context, string) (*engine.QueryResult, error) {
	return &engine.QueryResult{}, nil
}
func (s *fakePlanSession) Explain(_ context.Context, sql string, opts engine.ExplainOptions) (*engine.QueryResult, error) {
	s.sql, s.opts = sql, opts
	if s.err != nil {
		return nil, s.err
	}
	return &engine.QueryResult{
		Columns: []string{"id", "parent", "notused", "detail"},
		Rows: [][]any{
			{int64(2), int64(0), int64(0), "SCAN users"},
		},
	}, nil
}

func planRoot(t *testing.T) (*root, *fakePlanSession) {
	t.Helper()
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	rec, err := a.consoleMgr().Create(prof.ID, "计划")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate")
	}
	sess := &fakePlanSession{}
	a.testSetSession(prof.ID, sess)
	a.setActiveText("select * from users")
	return a, sess
}

func TestRunExplainParsesPlan(t *testing.T) {
	a, sess := planRoot(t)
	a.runExplain(false)
	if sess.sql != "select * from users" {
		t.Fatalf("explain sql: %q", sess.sql)
	}
	if !a.ai.Plan.open || a.ai.Plan.loading || len(a.ai.Plan.nodes) != 1 {
		t.Fatalf("plan: %+v", a.ai.Plan)
	}
	if a.ai.Plan.nodes[0].Op != "SCAN users" {
		t.Fatalf("nodes: %+v", a.ai.Plan.nodes)
	}
	tt := ui.NewTester(rootView(a), 1400, 800)
	tt.Frame()
	if !tt.HasText("执行计划") || !tt.HasText("SCAN users") {
		t.Fatalf("plan pane missing: %q", tt.Texts())
	}
}

func TestRunExplainAnalyzeOnlySelect(t *testing.T) {
	a, sess := planRoot(t)
	a.setActiveText("update users set name = 'x'")
	a.runExplain(true)
	if a.ai.Plan.open || !strings.Contains(a.consoleErr, "只允许 SELECT") {
		t.Fatalf("non-select analyze: open=%v err=%q", a.ai.Plan.open, a.consoleErr)
	}
	a.setActiveText("select * from users")
	a.runExplain(true)
	if !sess.opts.Analyze {
		t.Fatalf("analyze opt: %+v", sess.opts)
	}
}

func TestDiagnosePlanSendsExecutionContext(t *testing.T) {
	a, _ := planRoot(t)
	a.runExplain(false)
	a.ai.TestProvider = &fakeAIProvider{events: []ai.Event{
		{Kind: ai.EventText, Text: "建议加索引"},
		{Kind: ai.EventDone},
	}}
	a.ai.Prefs.Model = "fake"
	a.diagnosePlan()
	if !a.ai.Chat.open || len(a.ai.Chat.messages) != 2 {
		t.Fatalf("diagnose chat: open=%v messages=%+v", a.ai.Chat.open, a.ai.Chat.messages)
	}
	p := a.ai.TestProvider.(*fakeAIProvider)
	if !strings.Contains(p.req.Messages[1].Content, "Execution Plan") ||
		!strings.Contains(p.req.Messages[1].Content, "SCAN users") {
		t.Fatalf("plan missing from prompt:\n%s", p.req.Messages[1].Content)
	}
}

func TestRunExplainAnalyzeUnsupported(t *testing.T) {
	a, sess := planRoot(t)
	sess.caps = engine.CapExplain | engine.CapObjects | engine.CapColumns
	a.setActiveText("select * from users")
	a.runExplain(true)
	if a.ai.Plan.open || !strings.Contains(a.consoleErr, "不支持 EXPLAIN ANALYZE") {
		t.Fatalf("unsupported analyze: open=%v err=%q", a.ai.Plan.open, a.consoleErr)
	}
	a.runExplain(false)
	tt := ui.NewTester(rootView(a), 1400, 800)
	tt.Frame()
	if tt.HasText("ANALYZE 重跑") {
		t.Fatalf("unsupported driver must hide analyze button: %q", tt.Texts())
	}
}

func TestPlanPaneCopiesRawExplain(t *testing.T) {
	a, _ := planRoot(t)
	a.runExplain(false)
	tt := ui.NewTester(rootView(a), 1400, 800)
	tt.Frame()
	if err := tt.Click(locales.PlanCopy()); err != nil {
		t.Fatalf("copy button: %v", err)
	}
	if got := tt.Clipboard(); got != a.ai.Plan.raw {
		t.Fatalf("clipboard = %q, want raw plan %q", got, a.ai.Plan.raw)
	}
}

func TestPlanNodeFontFollowsResultFont(t *testing.T) {
	a, _ := planRoot(t)
	a.runExplain(false)
	tt := ui.NewTester(rootView(a), 1400, 800)
	tt.Frame()
	small, ok := tt.Find("SCAN users")
	if !ok {
		t.Fatalf("plan node missing: %q", tt.Texts())
	}
	a.settings.FontPrefs.Result.Size = 22
	tt.Frame()
	big, ok := tt.Find("SCAN users")
	if !ok {
		t.Fatalf("plan node missing after font change: %q", tt.Texts())
	}
	if big.H <= small.H || big.W <= small.W {
		t.Fatalf("result font size not applied to plan: %v -> %v", small, big)
	}
}

func TestPlanDetailWraps(t *testing.T) {
	a, _ := planRoot(t)
	a.runExplain(false)
	detail := strings.Repeat("Using index condition; Using where; ", 8)
	a.ai.Plan.nodes = []plan.PlanNode{{Op: "SCAN users", Detail: detail}}
	tt := ui.NewTester(rootView(a), 1400, 800)
	tt.Frame()
	r, ok := tt.Find(detail)
	if !ok {
		t.Fatalf("detail missing: %q", tt.Texts())
	}
	if r.H < 25 {
		t.Fatalf("long detail not wrapped: %v", r)
	}
}

func TestPlanRawDecodesByteCells(t *testing.T) {
	res := &engine.QueryResult{
		Columns: []string{"id", "detail"},
		Rows:    [][]any{{[]byte("2"), []byte("SCAN users")}},
	}
	if got := planRaw(res); got != "2\tSCAN users" {
		t.Fatalf("planRaw = %q", got)
	}
}

func TestRunExplainRevealsHiddenResults(t *testing.T) {
	a, _ := planRoot(t)
	a.resultsHidden, a.resultsIntroHidden = true, true
	a.runExplain(false)
	if a.resultsHidden || a.resultsIntroHidden {
		t.Fatalf("explain should reveal results: hidden=%v intro=%v", a.resultsHidden, a.resultsIntroHidden)
	}
}
