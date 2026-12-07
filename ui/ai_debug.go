package ui

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/ai"
	"db-g/app"
	"db-g/locales"
)

// maxAIDebugEntries 是内存里保留的最近 AI 请求数；只用于排查上下文，不落盘。
const maxAIDebugEntries = 12

// aiDebugEntry 是一次真正发往模型的请求快照。
type aiDebugEntry struct {
	Kind     string
	Model    string
	Note     string
	At       time.Time
	Messages []ai.Message
	Tokens   int // 所有消息的粗略 token 估算
}

// aiDebugState 是「最近 AI 请求」查看器的瞬态状态。
type aiDebugState struct {
	open           bool
	sel            int // -1 = 发送前预览，>=0 = 最近请求
	entries        []aiDebugEntry
	draft          *aiDebugEntry // 发送前预览；发送后清空
	previewOpts    aiEgressPolicy
	previewAllowed aiEgressPolicy
	body           string
}

// recordAIRequest 记一条最近请求，并在调试日志开启时输出上下文预算报告。
// 提示词正文只留在内存查看器，不写日志：可能含用户字面量与表结构。
// task 是稳定的任务标识（chat/fix/...），kind 是界面语言下的显示名。
func (a *root) recordAIRequest(task, kind, model string, rep ai.PromptReport, note string, msgs []ai.Message) {
	if len(msgs) == 0 {
		return
	}
	total := 0
	for _, m := range msgs {
		total += ai.EstimateTokens(m.Content)
	}
	if app.DebugEnabled() {
		app.LogDebug("ai", "context budget", "task", task, "model", model,
			"msgs", len(msgs), "tokens", total, "limit", rep.Limit,
			"tables", rep.Tables, "columns", rep.Columns, "dialogue", rep.Dialogue,
			"ddl", rep.DDL, "result_rows", rep.ResultRows, "result_cols", rep.ResultColumns,
			"plan", rep.HasPlan,
			"dropped_tables", rep.DroppedTables, "dropped_columns", rep.DroppedColumns,
			"dropped_dialogue", rep.DroppedDialogue, "dropped_ddl", rep.DroppedDDL,
			"dropped_history", rep.DroppedHistory, "dropped_errors", rep.DroppedErrors,
			"dropped_samples", rep.DroppedSamples,
			"truncated_sql", rep.TruncatedSQL, "truncated_selection", rep.TruncatedSelection,
			"truncated_extra", rep.TruncatedExtra, "truncated_plan", rep.TruncatedPlan,
			"truncated_text", rep.TruncatedText)
	}
	st := &a.ai.Debug
	st.draft = nil
	st.entries = append([]aiDebugEntry{{
		Kind: kind, Model: model, Note: note, At: time.Now(),
		Messages: append([]ai.Message(nil), msgs...), Tokens: total,
	}}, st.entries...)
	if len(st.entries) > maxAIDebugEntries {
		st.entries = st.entries[:maxAIDebugEntries]
	}
	if st.open {
		if st.sel < 0 {
			st.sel = 0
		} else {
			st.sel++
		}
	}
	if st.sel >= len(st.entries) {
		st.sel = len(st.entries) - 1
	}
	if st.sel < 0 {
		st.sel = 0
	}
	a.selectAIDebug(st.sel)
}

// aiBudget 把设置里的上下文窗口和本次输出上限合成一次请求预算。
func (a *root) aiBudget(task string, maxOutput int) ai.Budget {
	scale := 1.0
	if v := a.ai.TokenScale[a.aiTaskModel(task)]; v > 1 {
		scale = v
	}
	return ai.Budget{ContextWindow: a.ai.Prefs.ContextWindow, MaxOutput: maxOutput, EstimateScale: scale}
}

// aiModelName 返回请求里实际写的模型名；未配置时与请求一致记为 local。
func (a *root) aiModelName() string {
	if m := strings.TrimSpace(a.ai.Prefs.Model); m != "" {
		return m
	}
	return "local"
}

// aiContextNote 概括一次请求实际发送的上下文规模与裁剪情况。
func aiContextNote(rep ai.PromptReport, extra string) string {
	parts := []string{
		locales.AiDebugTablesCols(rep.Tables, rep.Columns),
		locales.AiContextTokens(rep.Tokens, rep.Limit),
	}
	if rep.Dialogue > 0 {
		parts = append(parts, locales.AiDebugDialogue(rep.Dialogue))
	}
	if rep.ResultRows > 0 || rep.ResultColumns > 0 {
		parts = append(parts, locales.AiDebugResult(rep.ResultRows, rep.ResultColumns))
	}
	if rep.HasPlan {
		parts = append(parts, locales.AiDebugPlan())
	}
	if rep.DDL > 0 {
		parts = append(parts, locales.AiDebugDDL(rep.DDL))
	}
	if rep.Trimmed() {
		parts = append(parts, locales.AiContextDropped(
			rep.DroppedTables, rep.DroppedColumns, rep.DroppedDialogue, rep.DroppedDDL,
			rep.DroppedHistory, rep.DroppedErrors, rep.DroppedSamples))
		if rep.TruncatedSQL || rep.TruncatedSelection || rep.TruncatedExtra || rep.TruncatedPlan || rep.TruncatedText {
			parts = append(parts, locales.AiContextTextTrimmed())
		}
	}
	if extra != "" {
		parts = append(parts, extra)
	}
	return strings.Join(parts, " · ")
}

// openAIDebug 打开最近请求查看器；有请求时默认看最新一条。
func (a *root) openAIDebug() {
	a.ai.Debug.open = true
	if len(a.ai.Debug.entries) == 0 {
		a.ai.Debug.body = locales.AiDebugEmpty()
		return
	}
	a.ai.Debug.sel = 0
	a.selectAIDebug(0)
}

// openAIPreview 组装“现在发送会发什么”的草稿，不改编辑器、不发请求。
func (a *root) openAIPreview() {
	q := strings.TrimSpace(a.ai.Chat.input)
	allowed := a.aiEgressPolicy()
	a.ai.Debug.previewAllowed = allowed
	a.ai.Debug.previewOpts = allowed
	a.startAIPreview(q)
}

// refreshAIPreview 在预览开关变化后重算草稿；旧的后台加载作废。
func (a *root) refreshAIPreview() {
	a.cancelAIPrepare()
	a.startAIPreview(strings.TrimSpace(a.ai.Chat.input))
}

func (a *root) startAIPreview(q string) {
	opts := a.ai.Debug.previewOpts
	snap := a.chatSnapshotWith(opts)
	a.prepareAIContext(q, snap, opts.ddl, func(snap ai.ContextSnapshot) { a.showAIPreview(q, snap) })
}

// showAIPreview 用准备好的快照打开预览；DDL 加载期间面板会显示准备状态。
func (a *root) showAIPreview(q string, snap ai.ContextSnapshot) {
	msgs, rep := ai.BuildChat(snap, q, a.aiBudget("chat", 1200))
	note := aiContextNote(rep, "")
	if q == "" {
		note += " · " + locales.AiPreviewNoQuestion()
	}
	a.ai.Debug.draft = &aiDebugEntry{
		Kind: locales.AiPreviewDraft(), Model: a.aiModelName(), Note: note,
		At: time.Now(), Messages: msgs, Tokens: rep.Tokens,
	}
	a.ai.Debug.open = true
	a.selectAIDebug(-1)
}

// selectAIDebug 选中一条请求并把消息渲染成可复制的纯文本。
func (a *root) selectAIDebug(idx int) {
	st := &a.ai.Debug
	if idx < -1 || idx >= len(st.entries) {
		return
	}
	var e aiDebugEntry
	if idx == -1 {
		if st.draft == nil {
			return
		}
		e = *st.draft
	} else {
		e = st.entries[idx]
	}
	st.sel = idx
	var b strings.Builder
	fmt.Fprintf(&b, "%s · %s · ~%d tokens\n", e.Kind, e.At.Format("2006-01-02 15:04:05"), e.Tokens)
	if e.Model != "" {
		fmt.Fprintf(&b, "%s\n", locales.AiDebugModel(e.Model))
	}
	if e.Note != "" {
		fmt.Fprintf(&b, "%s\n", locales.AiDebugContext(e.Note))
	}
	for i, m := range e.Messages {
		fmt.Fprintf(&b, "\n===== [%d] %s · ~%d tokens =====\n%s\n", i+1, m.Role, ai.EstimateTokens(m.Content), m.Content)
	}
	st.body = b.String()
}

// aiDebugModal 展示最近请求的完整消息，用来核对上下文是否冗余或缺失。
func (a *root) aiDebugModal() {
	c := ui.Current()
	st := &a.ai.Debug
	if !st.open {
		return
	}

	title := locales.AiDebugTitle()
	if st.sel == -1 {
		title = locales.AiPreviewDraft()
	}
	// TODO(mygo 1.0): legacyModal takes a signal in 1.0, not a pointer: keep st.open in a *ui.Signal and pass it
	// TODO(mygo 1.0): legacyModal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	legacyModal(&st.open, func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(title).Style(s.FontWeight(s.Bold))
			ui.Text(locales.AiDebugHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(st.entries) == 0 && st.draft == nil {
			ui.Spacer()
			return
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if st.sel == -1 {
			ui.Row().Style(s.Gap(14), s.Align(s.Center)).Children(func() {
				check := func(label, tip string, value *bool, allowed bool) {
					// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
					if legacyChanged(ui.Checkbox(ptrSignal(value), label).Style(s.FontSize(11)).Disabled(!allowed).Tooltip(tip)) {
						a.refreshAIPreview()
					}
				}
				check(locales.AiCtxDDL(), locales.AiAllowDDL(), &st.previewOpts.ddl, st.previewAllowed.ddl)
				check(locales.AiCtxSamples(), locales.AiAllowSamples(), &st.previewOpts.samples, st.previewAllowed.samples)
				check(locales.AiCtxHistory(), locales.AiAllowHistory(), &st.previewOpts.history, st.previewAllowed.history)
				check(locales.AiCtxErrors(), locales.AiAllowErrors(), &st.previewOpts.errors, st.previewAllowed.errors)
				ui.Spacer()
				if a.ai.Chat.preparing {
					ui.Spinner()
					ui.Text(locales.AiPreparingContext()).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
				}
			})
		}
		ui.Row().Style(s.Grow(1), s.Width(s.Fill), s.Gap(10)).Children(func() {
			ui.Column().Style(s.Width(220), s.Height(s.Fill)).Children(func() {
				if st.draft != nil {
					label := fmt.Sprintf("%s · ~%d tokens", locales.AiPreviewDraft(), st.draft.Tokens)
					// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … }) (left as it is: the if has an init, an else, or leaves the function)
					if row := sideNavRow(label, nil, s.Transparent, st.sel == -1); legacyClicked(row) {
						a.selectAIDebug(-1)
					}
				}
				for i, e := range st.entries {
					label := fmt.Sprintf("%s · %s", e.Kind, e.At.Format("15:04:05"))
					// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … }) (left as it is: the if has an init, an else, or leaves the function)
					if row := sideNavRow(label, nil, s.Transparent, i == st.sel); legacyClicked(row) {
						a.selectAIDebug(i)
					}
				}
				ui.Spacer()
				ui.Text(locales.AiDebugTokenHint()).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
			})
			ui.Box().Style(s.Width(1), s.Height(s.Fill), s.Background(s.Palette.Border))
			ui.Column().Style(s.Grow(1), s.Height(s.Fill), s.Gap(6)).Children(func() {
				// TODO(mygo 1.0): ui.TextArea takes a signal in 1.0, not a pointer: keep st.body in a *ui.Signal and pass it
				ui.TextArea(ptrSignal(&st.body)).Lines(20, 30).ReadOnly(true).Style(s.Grow(1), s.Width(s.Fill))
				ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
					ui.Button(locales.AiDebugCopyAll()).OnClick(func() {
						c.WriteClipboard(st.body)
					})
					// TODO(mygo 1.0): this handler changes st.open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					ui.Button(locales.CommonClose()).OnClick(func() {
						st.open = false
					})
				})
			})
		})
	}).Style(s.Width(900), s.Height(640))
}
