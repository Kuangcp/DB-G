package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"db-g/ai"
	"db-g/app"
	"db-g/engine"
	"db-g/locales"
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
	if len(assistant.cards) != 1 {
		t.Fatalf("tool cards: %+v", assistant.cards)
	}
	card := assistant.cards[0]
	if card.Name != "run_query" || card.Status != "ok" || card.Bytes == 0 ||
		!strings.Contains(card.Full, "rows") || card.Args == "" {
		t.Fatalf("tool card: %+v", card)
	}
	if card.Evidence == "" || !strings.Contains(card.Evidence, "agent") ||
		!strings.Contains(card.Evidence, "SELECT COUNT") || !strings.Contains(card.EvidenceSQL, "SELECT COUNT") {
		t.Fatalf("tool evidence: %q sql=%q", card.Evidence, card.EvidenceSQL)
	}
	if assistant.budget == "" || !strings.Contains(assistant.budget, "轮") {
		t.Fatalf("agent budget: %q", assistant.budget)
	}
	tt := newRootTester(t, a, 1200, 700)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "run_query") || !strings.Contains(texts, "成功") || !strings.Contains(texts, "轮") {
		t.Fatalf("tool card UI missing: %q", tt.Texts())
	}
	tt.Click(locales.AiToolShow())
	if len(assistant.cards) == 0 || !assistant.cards[0].Expanded {
		t.Fatalf("tool card did not expand: %+v", assistant.cards)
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

func TestAIChatAgentRecordsDebugRounds(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "debug")
	a.history = app.OpenHistory(t.TempDir())
	rec, err := a.consoleMgr().Create(prof.ID, "Debug")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate")
	}
	a.session.Catalog.finish(prof.ID, []string{"users"}, nil, "")
	a.session.Catalog.finishColumns(prof.ID, "users", []engine.Column{
		{Name: "id", Type: "INTEGER", PrimaryKey: true},
	}, "")
	call := ai.ToolCall{ID: "call-1", Name: "run_query", Arguments: `{"sql":"SELECT COUNT(*) FROM users"}`}
	p := &fakeAIProvider{responses: [][]ai.Event{
		{{Kind: ai.EventToolCall, ToolCall: &call}, {Kind: ai.EventDone}},
		{{Kind: ai.EventText, Text: "zero"}, {Kind: ai.EventDone}},
	}}
	a.ai.TestProvider = p
	a.ai.Prefs.Model = "fake"
	a.ai.Prefs.EnableTools = true
	a.ai.Chat.open = true
	a.ai.Chat.input.Set("count users")

	a.sendAI()

	var second *aiDebugEntry
	for i := range a.ai.Debug.entries {
		if a.ai.Debug.entries[i].Round == 2 {
			second = &a.ai.Debug.entries[i]
			break
		}
	}
	if second == nil {
		t.Fatalf("round 2 not recorded: %+v", a.ai.Debug.entries)
	}
	if second.RunID == "" || second.Final {
		t.Fatalf("debug metadata: %+v", second)
	}
	if len(second.Messages) < 2 || second.Messages[len(second.Messages)-1].Role != ai.RoleTool {
		t.Fatalf("round 2 messages missing tool result: %+v", second.Messages)
	}
	body := a.ai.Debug.body.Peek()
	if !strings.Contains(body, locales.AiDebugToolCalls()) || !strings.Contains(body, "run_query") {
		t.Fatalf("debug body missing tool calls: %q", body)
	}
}

func TestAIToolCardsRestoreFullAndEvidence(t *testing.T) {
	cards := aiToolCardsFromRecords([]app.AIToolRecord{{
		Name: "run_query", Result: "summary", Full: `{"rows":[[1]]}`, Evidence: "dev · SQL: select 1",
		EvidenceSQL: "select 1", Status: "ok",
	}})
	if len(cards) != 1 || cards[0].Full != `{"rows":[[1]]}` || cards[0].Evidence != "dev · SQL: select 1" ||
		cards[0].EvidenceSQL != "select 1" {
		t.Fatalf("restored card: %+v", cards)
	}
}

func TestAIChatResumeStoppedRun(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "resume")
	rec, err := a.consoleMgr().Create(prof.ID, "Resume")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate")
	}
	a.ai.Prefs.Model = "fake"
	a.ai.Chat.open = true
	a.ai.Chat.messages = []aiChatMessage{
		{role: "user", text: "count users", done: true},
		{role: "assistant", text: "partial", done: true, err: locales.AiStopped()},
	}
	p := &fakeAIProvider{events: []ai.Event{
		{Kind: ai.EventText, Text: "answer"},
		{Kind: ai.EventDone},
	}}
	a.ai.TestProvider = p
	if !a.canResumeAI() {
		t.Fatal("stopped run should be resumable")
	}
	a.resumeAIChat()
	if p.calls != 1 {
		t.Fatalf("resume calls = %d", p.calls)
	}
	lastUser := ""
	for i := len(a.ai.Chat.messages) - 1; i >= 0; i-- {
		if a.ai.Chat.messages[i].role == "user" {
			lastUser = a.ai.Chat.messages[i].text
			break
		}
	}
	if lastUser != locales.AiResumePrompt() {
		t.Fatalf("resume prompt = %q", lastUser)
	}
}

func TestAIChatAgentRetriesStreamOnce(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "retry")
	a.history = app.OpenHistory(t.TempDir())
	rec, err := a.consoleMgr().Create(prof.ID, "Retry")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate")
	}
	call := ai.ToolCall{ID: "call-1", Name: "run_query", Arguments: `{"sql":"SELECT 1"}`}
	p := &retryAgentProvider{responses: [][]ai.Event{
		{{Kind: ai.EventToolCall, ToolCall: &call}, {Kind: ai.EventDone}},
		{{Kind: ai.EventText, Text: "retried answer"}, {Kind: ai.EventDone}},
	}}
	a.ai.TestProvider = p
	a.ai.Prefs.Model = "fake"
	a.ai.Prefs.EnableTools = true
	a.ai.Chat.open = true
	a.ai.Chat.input.Set("retry?")

	a.sendAI()

	if p.calls != 3 {
		t.Fatalf("provider calls = %d, want 3 (one failed attempt + two rounds)", p.calls)
	}
	if len(a.ai.Chat.messages) != 2 || !a.ai.Chat.messages[1].done ||
		!strings.Contains(a.ai.Chat.messages[1].text, "retried answer") {
		t.Fatalf("messages: %+v", a.ai.Chat.messages)
	}
}

func TestAIChatAgentCarriesToolEvidenceToNextTurn(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "evidence")
	a.history = app.OpenHistory(t.TempDir())
	rec, err := a.consoleMgr().Create(prof.ID, "Evidence")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate")
	}
	a.session.Catalog.finish(prof.ID, []string{"users"}, nil, "")
	a.session.Catalog.finishColumns(prof.ID, "users", []engine.Column{
		{Name: "id", Type: "INTEGER", PrimaryKey: true},
	}, "")
	call := ai.ToolCall{ID: "call-1", Name: "run_query", Arguments: `{"sql":"SELECT COUNT(*) FROM users"}`}
	p := &fakeAIProvider{responses: [][]ai.Event{
		{{Kind: ai.EventToolCall, ToolCall: &call}, {Kind: ai.EventDone}},
		{{Kind: ai.EventText, Text: "users=0"}, {Kind: ai.EventDone}},
		{{Kind: ai.EventText, Text: "follow-up answer"}, {Kind: ai.EventDone}},
	}}
	a.ai.TestProvider = p
	a.ai.Prefs.Model = "fake"
	a.ai.Prefs.EnableTools = true
	a.ai.Chat.open = true
	a.ai.Chat.input.Set("how many users?")

	a.sendAI()
	if len(p.reqs) != 2 {
		t.Fatalf("first turn requests: %d", len(p.reqs))
	}
	a.ai.Chat.input.Set("why?")
	a.sendAI()
	if len(p.reqs) != 3 {
		t.Fatalf("second turn requests: %d", len(p.reqs))
	}
	system := p.reqs[2].Messages[0]
	if system.Role != ai.RoleSystem || !strings.Contains(system.Content, "Earlier tool evidence") ||
		!strings.Contains(system.Content, "run_query") || !strings.Contains(system.Content, "COUNT(*)") {
		t.Fatalf("tool evidence missing from follow-up prompt: %+v", system)
	}
}

type retryAgentProvider struct {
	calls     int
	responses [][]ai.Event
}

func (p *retryAgentProvider) Models(context.Context) ([]string, error) { return []string{"fake"}, nil }

func (p *retryAgentProvider) Stream(_ context.Context, _ ai.Request) (<-chan ai.Event, error) {
	p.calls++
	if p.calls == 1 {
		return nil, errors.New("temporary stream failure")
	}
	idx := p.calls - 2
	if idx >= len(p.responses) {
		idx = len(p.responses) - 1
	}
	events := p.responses[idx]
	ch := make(chan ai.Event, len(events))
	for _, ev := range events {
		ch <- ev
	}
	close(ch)
	return ch, nil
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

func TestAIChatAgentLoadsSkill(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "skills")
	dir := t.TempDir()
	a.ai.PrefsPath = filepath.Join(dir, "ai.json")
	if err := os.MkdirAll(filepath.Join(dir, "skills", "plan"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "skills", "plan", "SKILL.md"), []byte("---\nname: plan\ndescription: Plan help.\n---\nlook at the plan\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec, err := a.consoleMgr().Create(prof.ID, "Skills")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate")
	}
	call := ai.ToolCall{ID: "skill-1", Name: "load_skill", Arguments: `{"name":"plan"}`}
	p := &fakeAIProvider{responses: [][]ai.Event{
		{{Kind: ai.EventToolCall, ToolCall: &call}, {Kind: ai.EventDone}},
		{{Kind: ai.EventText, Text: "used skill"}, {Kind: ai.EventDone}},
	}}
	a.ai.TestProvider = p
	a.ai.Prefs.Model = "fake"
	a.ai.Prefs.EnableTools = true
	a.ai.Prefs.AllowSkills = true
	a.ai.Chat.open = true
	a.ai.Chat.input.Set("use the plan skill")

	a.sendAI()

	if p.calls != 2 {
		t.Fatalf("calls = %d", p.calls)
	}
	assistant := a.ai.Chat.messages[1]
	if !strings.Contains(strings.Join(assistant.tools, "\n"), "look at the plan") {
		t.Fatalf("skill body missing from notes: %+v", assistant.tools)
	}
	names := make([]string, 0, len(p.req.Tools))
	for _, spec := range p.req.Tools {
		names = append(names, spec.Name)
	}
	if !strings.Contains(strings.Join(names, ","), "load_skill") {
		t.Fatalf("load_skill tool missing: %v", names)
	}
}

func TestAIChatAgentApprovalDenied(t *testing.T) {
	a := newConsoleRoot(t)
	a.history = app.OpenHistory(t.TempDir())
	prof := seedConsoleConn(t, a, "approval")
	if err := a.openConn(prof); err != nil {
		t.Fatal(err)
	}
	rec, err := a.consoleMgr().Create(prof.ID, "Approval")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate")
	}
	call := ai.ToolCall{ID: "call-1", Name: "run_query", Arguments: `{"sql":"SELECT 1"}`}
	p := &fakeAIProvider{responses: [][]ai.Event{
		{{Kind: ai.EventToolCall, ToolCall: &call}, {Kind: ai.EventDone}},
		{{Kind: ai.EventText, Text: "not run"}, {Kind: ai.EventDone}},
	}}
	a.ai.TestProvider = p
	a.ai.TestApprove = func(ai.ToolCall) bool { return false }
	a.ai.Prefs.Model = "fake"
	a.ai.Prefs.EnableTools = true
	a.ai.Chat.open = true
	a.ai.Chat.input.Set("query")

	a.sendAI()
	if p.calls != 2 {
		t.Fatalf("provider calls = %d", p.calls)
	}
	assistant := a.ai.Chat.messages[1]
	if len(assistant.cards) != 1 || assistant.cards[0].Status != "denied" {
		t.Fatalf("approval state: %+v", assistant.cards)
	}
	denied := false
	for _, e := range a.history.List(prof.ID, 10) {
		if e.Source == "ai" && e.Tool == "run_query" {
			if e.OK {
				t.Fatalf("denied call recorded as executed: %+v", e)
			}
			if !strings.Contains(e.Err, "denied") {
				t.Fatalf("denied audit missing reason: %+v", e)
			}
			denied = true
		}
	}
	if !denied {
		t.Fatal("denied call was not audited")
	}
}

func TestAIAgentApprovalPanel(t *testing.T) {
	a := newConsoleRoot(t)
	a.ai.Chat.open = true
	reply := make(chan bool, 1)
	a.ai.Chat.approval = &aiApproval{
		Call:  ai.ToolCall{Name: "run_query", Arguments: `{"sql":"SELECT 1"}`},
		Reply: reply,
	}
	tt := newRootTester(t, a, 1200, 700)
	tt.Frame()
	if !tt.HasText(locales.AiApprovalTitle()) || !tt.HasText(locales.AiApprove()) {
		t.Fatalf("approval panel missing: %q", tt.Texts())
	}
	tt.Click(locales.AiApprove())
	if got := <-reply; !got {
		t.Fatal("approve did not reply true")
	}
	if a.ai.Chat.approval != nil {
		t.Fatal("approval must clear")
	}
}

func TestAIAgentApprovalShortcut(t *testing.T) {
	a := newConsoleRoot(t)
	a.ai.Chat.open = true
	reply := make(chan bool, 1)
	a.ai.Chat.approval = &aiApproval{
		Call:  ai.ToolCall{Name: "run_query", Arguments: `{"sql":"SELECT 1"}`},
		Reply: reply,
	}
	tt := newRootTester(t, a, 1200, 700)
	tt.Frame()
	tt.Key(ui.Ctrl|ui.Shift, ui.KeyEnter)
	if got := <-reply; !got {
		t.Fatal("approval shortcut did not allow")
	}
	if a.ai.Chat.approval != nil {
		t.Fatal("approval state must clear")
	}
}

func TestAIAgentApprovalAllForRequest(t *testing.T) {
	a := newConsoleRoot(t)
	a.ai.Chat.open = true
	reply := make(chan bool, 1)
	a.ai.Chat.approval = &aiApproval{
		Call:     ai.ToolCall{Name: "run_query", Arguments: `{"sql":"SELECT 1"}`},
		Reply:    reply,
		AllowAll: ui.NewSignal(true),
	}
	tt := newRootTester(t, a, 1200, 700)
	tt.Frame()
	tt.Click(locales.AiApprove())
	if got := <-reply; !got || !a.ai.Chat.approveAll.Load() {
		t.Fatalf("allow-all: reply=%v approveAll=%v", got, a.ai.Chat.approveAll.Load())
	}
}

func TestAIAgentApprovalCoversFetchMore(t *testing.T) {
	if !aiNeedsApproval("fetch_more") {
		t.Fatal("fetch_more must require approval when approval is enabled")
	}
}

func TestAIAgentProfilesRespectsAllowlist(t *testing.T) {
	a := newConsoleRoot(t)
	one := seedConsoleConn(t, a, "one")
	two := seedConsoleConn(t, a, "two")
	rec, err := a.consoleMgr().Create(one.ID, "one")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate")
	}
	a.ai.Prefs.EnableTools = true
	a.ai.Prefs.AgentRestrictConnections = true
	a.ai.Prefs.AgentAllowedConnections = []string{one.ID}
	profiles, active, ok := a.aiAgentProfiles()
	if !ok || active.ID != one.ID || len(profiles) != 1 || profiles[0].ID != one.ID {
		t.Fatalf("allowed profiles=%+v active=%+v ok=%v", profiles, active, ok)
	}
	a.ai.Prefs.AgentAllowedConnections = []string{two.ID}
	if _, _, ok := a.aiAgentProfiles(); ok {
		t.Fatal("active datasource outside the allowlist must disable the agent")
	}
}

func TestAIAgentApprovalToolScope(t *testing.T) {
	a := newConsoleRoot(t)
	a.ai.Chat.open = true
	a.ai.Chat.approved = map[string]bool{}
	reply := make(chan bool, 1)
	a.ai.Chat.approval = &aiApproval{
		Call:      ai.ToolCall{Name: "run_query", Arguments: `{"sql":"SELECT 1"}`},
		Reply:     reply,
		AllowTool: ui.NewSignal(true),
	}
	tt := newRootTester(t, a, 1200, 700)
	tt.Frame()
	tt.Click(locales.AiApprove())
	if got := <-reply; !got {
		t.Fatal("approve did not reply true")
	}
	if !a.ai.Chat.approved["run_query"] {
		t.Fatalf("tool scope not recorded: %+v", a.ai.Chat.approved)
	}
}

type testUpdateWin struct{}

func (testUpdateWin) Update(func()) {}

func TestAIAgentApprovalSkipsAlreadyApprovedTool(t *testing.T) {
	a := newConsoleRoot(t)
	a.ai.Chat.approved = map[string]bool{"run_query": true}
	ok, err := a.requestAgentApproval(testUpdateWin{}, false, true, nil, 1,
		context.Background(), ai.ToolCall{Name: "run_query"})
	if err != nil || !ok {
		t.Fatalf("already approved tool: ok=%v err=%v", ok, err)
	}
	if a.ai.Chat.approval != nil {
		t.Fatal("approval panel must not open for an already approved tool")
	}
}

func TestAIAgentProfilesIncludesEligibleConnections(t *testing.T) {
	a := newConsoleRoot(t)
	one := seedConsoleConn(t, a, "one")
	two := seedConsoleConn(t, a, "two")
	rec, err := a.consoleMgr().Create(one.ID, "one")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate")
	}
	a.ai.Prefs.EnableTools = true
	profiles, active, ok := a.aiAgentProfiles()
	if !ok || active.ID != one.ID || len(profiles) != 2 {
		t.Fatalf("profiles=%+v active=%+v ok=%v", profiles, active, ok)
	}
	if profiles[0].ID != one.ID || profiles[1].ID != two.ID {
		t.Fatalf("profile order: %+v", profiles)
	}
}
