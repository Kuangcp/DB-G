package ui

import (
	"context"
	"errors"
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
	offset     int // 光标（字节偏移），用于校验焦点/位置未变
	start      int // 补全替换的起点（字节偏移，词首）
	version    uint64
	prefix     string
	suggestion string
	cancel     context.CancelFunc
}

// completionRetryTokens 是空回答后重试一次的输出上限。推理模型会把输出额度
// 花在 reasoning 上，用户配置的补全上限（常见 160/1024）可能全被吃掉，
// 于是流里只有推理、没有可插入的文本。重试只给足额度，不改用户设置。
const completionRetryTokens = 4096

// streamCompletion 跑一次补全请求；空回答时用更大的输出上限重试一次。
// 返回答案、错误与是否重试过。
func streamCompletion(ctx context.Context, cancel context.CancelFunc, p ai.Provider, req ai.Request,
	read func(<-chan ai.Event) (string, error)) (string, error, bool) {
	attempt := func(r ai.Request) (string, error) {
		ch, err := openAIStream(ctx, cancel, p, r)
		if err != nil {
			return "", err
		}
		return read(ch)
	}
	answer, err := attempt(req)
	if err == nil || !errors.Is(err, ai.ErrEmptyReply) || req.MaxTokens >= completionRetryTokens {
		return answer, err, false
	}
	app.LogWarn("ai", "completion empty, retrying with larger output",
		"from", req.MaxTokens, "to", completionRetryTokens)
	req.MaxTokens = completionRetryTokens
	answer, err = attempt(req)
	return answer, err, true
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
	// 编辑器位置是字节偏移（rope.Text 按字节）。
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
	st.offset, st.start, st.version = offset, start, a.code.Version()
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
		app.LogDebug("ai", "completion start", "offset", offset, "start", st.start, "prefix", st.prefix,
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
		retried   bool
	)
	a.runBackground(func() {
		answer, streamErr, retried = streamCompletion(ctx, cancel, provider, req, read)
	}, func() {
		if streamErr != nil && ctx.Err() != nil {
			return
		}
		if app.DebugEnabled() {
			app.LogDebug("ai", "completion stream done", "retried", retried,
				"max_tokens", req.MaxTokens, "bytes", len(answer), "err", streamErr != nil)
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
	// 编辑器有选区时 completions 会直接关闭（showCompletions 只接受空选区）；
	// 光标在选区头部时收拢成光标，让建议能显示出来。
	if sel := a.code.state.Selection(); !sel.Empty() && sel.Head == st.offset {
		if app.DebugEnabled() {
			app.LogDebug("ai", "completion collapses selection", "anchor", sel.Anchor, "head", sel.Head)
		}
		a.code.state.SetSelections(myeditor.Selection{Anchor: st.offset, Head: st.offset})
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
	a.code.state.ShowCompletions(st.start, append([]myeditor.Completion{item}, items...))
	app.LogInfo("ai", "completion ready", "chars", len(st.suggestion))
}
