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
	Tokens   int // 所有消息（含 tool calls）的粗略 token 估算
	Round    int
	RunID    string
	Final    bool
}

// aiDebugState 是「最近 AI 请求」查看器的瞬态状态。
type aiDebugState struct {
	open           bool
	sel            int // -1 = 发送前预览，>=0 = 最近请求
	entries        []aiDebugEntry
	draft          *aiDebugEntry // 发送前预览；发送后清空
	previewOpts    aiEgressPolicy
	previewAllowed aiEgressPolicy
	body           *ui.Signal[string]
}

// recordAIRequest 记一条最近请求，并在调试日志开启时输出上下文预算报告。
// 提示词正文只留在内存查看器，不写日志：可能含用户字面量与表结构。
// task 是稳定的任务标识（chat/fix/...），kind 是界面语言下的显示名。
func (a *root) recordAIRequest(task, kind, model string, rep ai.PromptReport, note string, msgs []ai.Message) {
	if len(msgs) == 0 {
		return
	}
	total := estimateDebugMessages(msgs)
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
	a.pushAIDebugEntry(aiDebugEntry{
		Kind: kind, Model: model, Note: note, At: time.Now(),
		Messages: append([]ai.Message(nil), msgs...), Tokens: total,
	})
}

// recordAIAgentRound 把 agent 每一轮实际发送的 messages（含 tool calls/results）记入查看器。
func (a *root) recordAIAgentRound(seq uint64, ev app.AgentEvent) {
	if ev.Request == nil || seq != a.ai.Chat.seq {
		return
	}
	parts := []string{}
	if ev.RunID != "" {
		parts = append(parts, locales.AiDebugRun(ev.RunID))
	}
	parts = append(parts, locales.AiDebugTools(len(ev.Request.Tools)))
	if ev.Final {
		parts = append(parts, locales.AiDebugFinalAnswer())
	}
	entry := aiDebugEntry{
		Kind: locales.AiDebugAgentRound(ev.Round), Model: a.ai.Chat.reqModel,
		Note: strings.Join(parts, " · "), At: time.Now(),
		Messages: ev.Request.Messages, Tokens: estimateDebugMessages(ev.Request.Messages),
		Round: ev.Round, RunID: ev.RunID, Final: ev.Final,
	}
	a.pushAIDebugEntry(entry)
	if app.DebugEnabled() {
		app.LogDebug("ai", "agent request trace", "run", ev.RunID, "round", ev.Round,
			"msgs", len(ev.Request.Messages), "tools", len(ev.Request.Tools),
			"tokens", entry.Tokens, "final", ev.Final)
	}
}

// pushAIDebugEntry 把一条请求快照插到列表最前面；查看器打开时跟随到最新一条。
func (a *root) pushAIDebugEntry(entry aiDebugEntry) {
	st := &a.ai.Debug
	st.draft = nil
	st.entries = append([]aiDebugEntry{entry}, st.entries...)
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

func estimateDebugMessages(msgs []ai.Message) int {
	total := 0
	for _, m := range msgs {
		total += ai.EstimateTokens(m.Content)
		for _, call := range m.ToolCalls {
			total += 4 + ai.EstimateTokens(call.Name+call.Arguments)
		}
	}
	return total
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
	a.setDialogFlag(&a.ai.Debug.open, true)
	if len(a.ai.Debug.entries) == 0 {
		a.ai.Debug.body.Set(locales.AiDebugEmpty())
		return
	}
	a.ai.Debug.sel = 0
	a.selectAIDebug(0)
}

// openAIPreview 组装“现在发送会发什么”的草稿，不改编辑器、不发请求。
func (a *root) openAIPreview() {
	q := strings.TrimSpace(a.ai.Chat.input.Peek())
	allowed := a.aiEgressPolicy()
	a.ai.Debug.previewAllowed = allowed
	a.ai.Debug.previewOpts = allowed
	a.startAIPreview(q)
}

// refreshAIPreview 在预览开关变化后重算草稿；旧的后台加载作废。
func (a *root) refreshAIPreview() {
	a.cancelAIPrepare()
	a.startAIPreview(strings.TrimSpace(a.ai.Chat.input.Peek()))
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
	a.setDialogFlag(&a.ai.Debug.open, true)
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
		if len(m.ToolCalls) > 0 {
			fmt.Fprintf(&b, "\n%s:\n", locales.AiDebugToolCalls())
			for _, call := range m.ToolCalls {
				fmt.Fprintf(&b, "- id=%s name=%s arguments=%s\n", call.ID, call.Name, call.Arguments)
			}
		}
		if m.ToolCallID != "" {
			fmt.Fprintf(&b, "%s: %s\n", locales.AiDebugToolCallID(), m.ToolCallID)
		}
	}
	st.body.Set(b.String())
}

// aiDebugModal 展示最近请求的完整消息，用来核对上下文是否冗余或缺失。
func (a *root) aiDebugModal() {
	c := ui.Current()
	st := &a.ai.Debug

	title := locales.AiDebugTitle()
	if st.sel == -1 {
		title = locales.AiPreviewDraft()
	}
	ui.Dialog(a.dialogFlag(&st.open), func(panel ui.Element) {
		panel.Style(s.Width(920), s.MaxWidth(920), s.Height(640))
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(title).Style(s.FontWeight(s.Bold))
			ui.Text(locales.AiDebugHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		})
		if len(st.entries) == 0 && st.draft == nil {
			ui.Spacer()
			return
		}
		if st.sel == -1 {
			ui.Row().Style(s.Gap(14), s.Align(s.Center)).Children(func() {
				check := func(label, tip string, value *bool, allowed bool) {
					sig := ui.NewSignal(*value)
					ui.Checkbox(sig, label).Style(s.FontSize(11)).Disabled(!allowed).Tooltip(tip).OnChange(func() {
						*value = sig.Peek()
						a.refreshAIPreview()
					})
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
					row := sideNavRow(label, nil, s.Transparent, st.sel == -1)
					row.OnClick(func() { a.selectAIDebug(-1) })
				}
				for i, e := range st.entries {
					label := fmt.Sprintf("%s · %s", e.Kind, e.At.Format("15:04:05"))
					row := sideNavRow(label, nil, s.Transparent, i == st.sel)
					row.OnClick(func() { a.selectAIDebug(i) })
				}
				ui.Spacer()
				ui.Text(locales.AiDebugTokenHint()).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
			})
			ui.Box().Style(s.Width(1), s.Height(s.Fill), s.Background(s.Palette.Border))
			ui.Column().Style(s.Grow(1), s.Height(s.Fill), s.Gap(6)).Children(func() {
				ui.TextArea(st.body).Lines(20, 30).ReadOnly(true).Style(s.Grow(1), s.Width(s.Fill))
				ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
					ui.Button(locales.AiDebugCopyAll()).OnClick(func() {
						c.WriteClipboard(st.body.Peek())
					})
					ui.Button(locales.CommonClose()).OnClick(func() {
						a.setDialogFlag(&st.open, false)
					})
				})
			})
		})
	})
}
