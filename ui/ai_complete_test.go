package ui

import (
	"context"
	"strings"
	"testing"

	"db-g/ai"
)

func TestAICompletionRequestsAndStoresSuggestion(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	rec, err := a.consoleMgr().Create(prof.ID, "补全")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate")
	}
	a.session.Catalog.finish(prof.ID, []string{"users"}, nil, "")
	text := "select * from us"
	a.setActiveText(text)
	a.setSelection(len(text), len(text))
	p := &fakeAIProvider{events: []ai.Event{
		{Kind: ai.EventText, Text: "```sql\nFROM users\n```"},
		{Kind: ai.EventDone},
	}}
	a.ai.TestProvider = p
	a.ai.Prefs.Model = "fake"

	a.requestAICompletion()
	if got := a.ai.Completion.suggestion; got != "FROM users" {
		t.Fatalf("suggestion: %q", got)
	}
	if a.ai.Completion.loading {
		t.Fatal("completion should be done")
	}
	body := p.req.Messages[1].Content
	for _, want := range []string{"select * from us", "<CURSOR>", "users"} {
		if !strings.Contains(body, want) {
			t.Fatalf("prompt missing %q:\n%s", want, body)
		}
	}
}

func TestAICompletionIgnoresStaleVersion(t *testing.T) {
	a := newConsoleRoot(t)
	a.ai.TestProvider = &fakeAIProvider{events: []ai.Event{
		{Kind: ai.EventText, Text: "FROM users"},
		{Kind: ai.EventDone},
	}}
	a.ai.Prefs.Model = "fake"
	a.setActiveText("select * from us")
	a.setSelection(len("select * from us"), len("select * from us"))
	a.requestAICompletion()
	// 请求完成后又改了正文：旧建议不应弹层（状态里仍保留，但 show 会丢弃）。
	a.setActiveText("select * from users where id = 1")
	a.showAICompletion(a.ai.Completion.seq)
	if !strings.Contains(a.code.Text(), "where id = 1") {
		t.Fatalf("editor text changed unexpectedly: %q", a.code.Text())
	}
}

// emptyReplyProvider 第一次只回空回答，第二次才给内容；记录每次请求的输出上限。
type emptyReplyProvider struct {
	maxTokens []int
}

func (p *emptyReplyProvider) Models(context.Context) ([]string, error) { return nil, nil }

func (p *emptyReplyProvider) Stream(_ context.Context, req ai.Request) (<-chan ai.Event, error) {
	p.maxTokens = append(p.maxTokens, req.MaxTokens)
	ch := make(chan ai.Event, 2)
	if len(p.maxTokens) == 1 {
		ch <- ai.Event{Kind: ai.EventError, Err: ai.ErrEmptyReply}
	} else {
		ch <- ai.Event{Kind: ai.EventText, Text: "FROM users"}
		ch <- ai.Event{Kind: ai.EventDone}
	}
	close(ch)
	return ch, nil
}

// 补全上限被推理吃光（空回答）时，自动用更大的输出上限重试一次。
func TestAICompletionRetriesEmptyReply(t *testing.T) {
	a := newConsoleRoot(t)
	p := &emptyReplyProvider{}
	a.ai.TestProvider = p
	a.ai.Prefs.Model = "fake"
	a.ai.Prefs.CompletionMaxTokens = 160
	text := "select * from us"
	a.setActiveText(text)
	a.setSelection(len(text), len(text))
	a.requestAICompletion()
	if got := a.ai.Completion.suggestion; got != "FROM users" {
		t.Fatalf("suggestion: %q", got)
	}
	if len(p.maxTokens) != 2 || p.maxTokens[0] != 160 || p.maxTokens[1] != completionRetryTokens {
		t.Fatalf("retry budgets: %v", p.maxTokens)
	}
}

// 编辑器有选区时（Alt+\ 前选过 SQL）补全也要能弹出：mygo 的
// showCompletions 遇到非空选区会直接关闭，光标在选区头时要先收拢成光标。
func TestAICompletionShowsWithSelection(t *testing.T) {
	text := "-- 中文注释\nselect * from us"
	a, tt := focusEditor(t, text)
	a.setSelection(0, len([]rune(text)))
	tt.Frame()
	p := &fakeAIProvider{events: []ai.Event{
		{Kind: ai.EventText, Text: "FROM users"},
		{Kind: ai.EventDone},
	}}
	a.ai.TestProvider = p
	a.ai.Prefs.Model = "fake"
	a.requestAICompletion()
	tt.Frame()
	if got := a.ai.Completion.suggestion; got != "FROM users" {
		t.Fatalf("suggestion: %q", got)
	}
	if !tt.HasText("FROM users") {
		t.Fatalf("completion popup missing with a selection: %q", tt.Texts())
	}
	body := p.req.Messages[1].Content
	if !strings.Contains(body, "select * from us\n<CURSOR>") {
		t.Fatalf("prompt before-cursor is not the text before the caret:\n%s", body)
	}
}
