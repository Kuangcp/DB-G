package ui

import (
	"context"
	"strings"
	"time"

	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/ai"
	"db-g/app"
	"db-g/locales"
	"db-g/sql"
)

// aiCompletionState 是一次内联补全请求的状态。
type aiCompletionState struct {
	seq        uint64
	loading    bool
	offset     int
	version    uint64
	prefix     string
	suggestion string
	cancel     context.CancelFunc
}

// requestAICompletion 以当前光标为位置发起一次 AI 补全。
func (a *root) requestAICompletion() {
	if a.commandConsole() {
		return
	}
	if app.DebugEnabled() {
		app.LogDebug("ai", "completion action", "model", a.aiTaskModel("completion"),
			"max_tokens", a.aiTaskMaxTokens("completion"), "cursor", a.code.state.Cursor())
	}
	provider, err := a.aiProviderFor()
	if err != nil {
		app.LogWarn("ai", "completion provider failed", "err", err.Error())
		a.toastError(aiErrorText(err))
		return
	}
	text := a.code.Text()
	offset := a.code.state.Cursor()
	if offset < 0 || offset > len(text) {
		app.LogWarn("ai", "completion skipped", "reason", "cursor out of range", "cursor", offset, "bytes", len(text))
		return
	}
	start := offset
	for start > 0 && sql.IsIdentPart(text[start-1]) {
		start--
	}
	st := &a.ai.Completion
	if st.cancel != nil {
		st.cancel()
	}
	st.seq++
	seq := st.seq
	st.offset, st.version = offset, a.code.Version()
	snap := a.aiSnapshot()
	st.prefix = text[start:offset]
	st.suggestion = ""
	st.loading = true
	msgs, rep := ai.BuildCompletion(snap, text[:offset], text[offset:], a.aiBudget("completion", a.aiTaskMaxTokens("completion")))
	a.recordAIRequest("completion", locales.AiKindComplete(), a.aiTaskModel("completion"), rep,
		aiContextNote(rep, locales.AiCursorStats(offset, len(text)-offset)), msgs)
	if app.DebugEnabled() {
		promptBytes := 0
		for _, m := range msgs {
			promptBytes += len(m.Content)
		}
		app.LogDebug("ai", "completion start", "offset", offset, "prefix", st.prefix,
			"before_bytes", offset, "after_bytes", len(text)-offset,
			"prompt_bytes", promptBytes, "prompt_tokens", rep.Tokens, "limit", rep.Limit)
	}
	ctx, cancel := context.WithCancel(context.Background())
	st.cancel = cancel
	req := ai.Request{
		Model:       a.aiTaskModel("completion"),
		Messages:    msgs,
		Temperature: 0,
		MaxTokens:   a.aiTaskMaxTokens("completion"),
	}
	started := time.Now()
	consume := func(text string, err error) {
		if seq != a.ai.Completion.seq {
			if app.DebugEnabled() {
				app.LogDebug("ai", "completion dropped", "reason", "stale sequence", "seq", seq, "current", a.ai.Completion.seq)
			}
			return
		}
		a.ai.Completion.loading = false
		a.ai.Completion.cancel = nil
		if err != nil {
			app.LogWarn("ai", "completion failed", "err", err.Error(),
				"dur_ms", time.Since(started).Milliseconds(), "raw_bytes", len(text))
			a.toastError(aiErrorText(err))
			return
		}
		got := ai.ExtractCompletion(text)
		if got == "" {
			// 流正常结束但没有可插入的文本（推理占满额度、只回了围栏等）。
			app.LogWarn("ai", "completion empty", "raw_bytes", len(text),
				"dur_ms", time.Since(started).Milliseconds())
			a.toastError(locales.AiEmptyReply())
			return
		}
		a.ai.Completion.suggestion = got
		if app.DebugEnabled() {
			app.LogDebug("ai", "completion answer", "raw_bytes", len(text), "chars", len([]rune(got)),
				"dur_ms", time.Since(started).Milliseconds())
		}
		a.showAICompletion(seq)
	}
	read := func(ch <-chan ai.Event) (string, error) {
		var b strings.Builder
		var streamErr error
		for ev := range ch {
			switch ev.Kind {
			case ai.EventText:
				b.WriteString(ev.Text)
			case ai.EventError:
				streamErr = ev.Err
			}
		}
		return b.String(), streamErr
	}
	var (
		answer    string
		streamErr error
	)
	a.runBackground(func() {
		ch, openErr := openAIStream(ctx, cancel, provider, req)
		if openErr != nil {
			streamErr = openErr
			return
		}
		answer, streamErr = read(ch)
	}, func() {
		if streamErr != nil && ctx.Err() != nil {
			return
		}
		if streamErr != nil {
			app.LogWarn("ai", "completion failed", "err", streamErr.Error())
		}
		consume(answer, streamErr)
	})
}

// showAICompletion 在编辑器里弹出 AI 候选；光标/版本变了就丢弃。
func (a *root) showAICompletion(seq uint64) {
	st := &a.ai.Completion
	if seq != st.seq || st.suggestion == "" {
		if app.DebugEnabled() {
			app.LogDebug("ai", "completion dropped", "reason", "stale or empty",
				"seq", seq, "current", st.seq, "suggestion", len(st.suggestion))
		}
		return
	}
	if a.code.Version() != st.version || a.code.state.Cursor() != st.offset {
		if app.DebugEnabled() {
			app.LogDebug("ai", "completion dropped", "reason", "text or cursor moved",
				"version", a.code.Version(), "want_version", st.version,
				"cursor", a.code.state.Cursor(), "want_cursor", st.offset)
		}
		return
	}
	label := st.suggestion
	if i := strings.IndexByte(label, '\n'); i >= 0 {
		label = label[:i] + " …"
	}
	if len([]rune(label)) > 60 {
		label = string([]rune(label)[:60]) + "…"
	}
	if strings.TrimSpace(label) == "" {
		label = "AI"
	}
	items := a.completionItemsAt(st.offset)
	item := myeditor.Completion{
		Label:         label,
		Insert:        st.suggestion,
		Detail:        "AI",
		Kind:          myeditor.CompletionSnippet,
		FilterText:    st.prefix,
		Documentation: locales.AiCompleteDoc(),
	}
	start := st.offset - len(st.prefix)
	a.code.state.ShowCompletions(start, append([]myeditor.Completion{item}, items...))
	app.LogInfo("ai", "completion ready", "chars", len(st.suggestion))
}
