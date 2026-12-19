package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	myui "github.com/egoist/mygo/ui"

	"db-g/ai"
	"db-g/app"
	"db-g/locales"
	"db-g/mcp"
)

// startAIAgent 在一个只读工具集中跑 agent loop；会话/连接在启动时捕获。
func (a *root) startAIAgent(task, kind string, rep ai.PromptReport, note, display string, msgs []ai.Message) error {
	profiles, profile, ok := a.aiAgentProfiles()
	if !ok {
		return errors.New("no read-only-capable datasource")
	}
	model, seq, ctx, cancel, provider, err := a.beginAIRequest(task, kind, rep, note, display, msgs)
	if err != nil {
		return err
	}
	var skills *app.SkillSet
	if a.ai.Prefs.AllowSkills {
		skills = a.aiSkillSet()
	}
	specs := app.AgentToolSpecsWithSkills(skills)
	a.ai.Chat.estimate += ai.EstimateToolSpecs(specs)
	app.LogInfo("ai", "agent request", "model", model, "messages", len(msgs), "tools", len(specs),
		"connections", len(profiles), "conn", profile.Name)
	approvalOn := a.ai.Prefs.AgentApproval
	testApprove := a.ai.TestApprove
	headless := a.headless()
	win := a.win
	opts := app.AgentOptions{
		Model:               model,
		Temperature:         a.aiChatTemperature(),
		MaxTokens:           a.aiTaskMaxTokens("chat"),
		ReasoningEffort:     a.aiTaskReasoningEffort("chat"),
		MaxRounds:           a.ai.Prefs.AgentMaxRounds,
		MaxToolCalls:        a.ai.Prefs.AgentMaxToolCalls,
		MaxTotalToolCalls:   a.ai.Prefs.AgentMaxTotalToolCalls,
		MaxToolResultTokens: a.ai.Prefs.AgentMaxToolResultTokens,
		MaxPromptTokens:     a.aiBudget("chat", a.aiTaskMaxTokens("chat")).Limit(),
		MaxDuration:         time.Duration(a.ai.Prefs.AgentMaxRunSeconds) * time.Second,
		MaxTotalTokens:      a.ai.Prefs.AgentMaxTotalTokens,
		MaxOutputTokens:     a.ai.Prefs.AgentMaxOutputTokens,
		RunID:               fmt.Sprintf("agent-%d", seq),
		Stream: func(ctx context.Context, req ai.Request) (<-chan ai.Event, error) {
			return openAIStream(ctx, cancel, provider, req)
		},
		Approve: func(ctx context.Context, call ai.ToolCall) (bool, error) {
			return a.requestAgentApproval(win, headless, approvalOn, testApprove, seq, ctx, call)
		},
	}
	history := a.history
	mcpServers := append([]app.MCPClientServer(nil), a.ai.Prefs.MCPClientServers...)
	events := make(chan app.AgentEvent, 64)
	go func() {
		defer close(events)
		defer func() {
			if r := recover(); r != nil {
				select {
				case events <- app.AgentEvent{Kind: app.AgentError, Err: fmt.Errorf("AI agent panic: %v", r)}:
				case <-ctx.Done():
				}
			}
		}()
		tools := app.NewAgentToolbox(profiles, profile.ID, history)
		tools.Skills = skills
		if len(mcpServers) > 0 {
			tools.External = mcp.NewClientSet(ctx, mcpServers)
		}
		defer tools.Close()
		agent := &app.Agent{Provider: provider, Tools: tools}
		emittedErr := false
		err = agent.Run(ctx, opts, msgs, func(ev app.AgentEvent) bool {
			if ev.Kind == app.AgentError {
				emittedErr = true
			}
			select {
			case events <- ev:
				return true
			case <-ctx.Done():
				return false
			}
		})
		if err != nil && !emittedErr && ctx.Err() == nil {
			// Agent normally emits AgentError itself; keep the UI from hanging if not.
			select {
			case events <- app.AgentEvent{Kind: app.AgentError, Err: err}:
			case <-ctx.Done():
			}
		}
	}()

	if a.headless() {
		for ev := range events {
			a.applyAgentEvent(seq, ev)
		}
		return nil
	}
	a.consumeAgentEvents(seq, ctx, events)
	return nil
}

func (a *root) consumeAgentEvents(seq uint64, ctx context.Context, events <-chan app.AgentEvent) {
	win := a.win
	go func() {
		var text strings.Builder
		ticker := time.NewTicker(40 * time.Millisecond)
		defer ticker.Stop()
		flush := func() {
			if text.Len() == 0 {
				return
			}
			chunk := text.String()
			text.Reset()
			a.safeUpdateOnly(win, func() {
				a.applyAgentEvent(seq, app.AgentEvent{Kind: app.AgentText, Text: chunk})
			})
		}
		for {
			select {
			case ev, ok := <-events:
				if !ok {
					flush()
					return
				}
				if ev.Kind == app.AgentText {
					text.WriteString(ev.Text)
					continue
				}
				flush()
				event := ev
				a.safeUpdateOnly(win, func() { a.applyAgentEvent(seq, event) })
			case <-ticker.C:
				flush()
			case <-ctx.Done():
				flush()
				return
			}
		}
	}()
}

func (a *root) applyAgentEvent(seq uint64, ev app.AgentEvent) {
	if seq != a.ai.Chat.seq {
		return
	}
	if ev.Kind == app.AgentRequest {
		a.recordAIAgentRound(seq, ev)
		return
	}
	n := len(a.ai.Chat.messages)
	if n == 0 || a.ai.Chat.messages[n-1].role != "assistant" {
		return
	}
	msg := &a.ai.Chat.messages[n-1]
	switch ev.Kind {
	case app.AgentText:
		msg.text += ev.Text
	case app.AgentToolCall:
		if ev.ToolCall != nil {
			note := "→ " + formatAgentCall(ev.ToolCall)
			if len(msg.tools) == 0 || !strings.HasPrefix(msg.tools[len(msg.tools)-1], "→ ") {
				msg.tools = append(msg.tools, note)
			} else {
				msg.tools[len(msg.tools)-1] += "  " + note
			}
			msg.cards = append(msg.cards, aiToolCard{
				ID: ev.ToolCall.ID, Name: ev.ToolCall.Name, Args: ev.ToolCall.Arguments,
				Status: "running", Round: ev.Round,
			})
			a.ai.Chat.estimate += ai.EstimateTokens(ev.ToolCall.Name + ev.ToolCall.Arguments)
		}
	case app.AgentToolResult:
		status := "ok"
		if ev.Denied {
			status = "denied"
		} else if !ev.OK {
			status = "error"
		}
		card := findAIToolCard(msg, ev.ToolCall)
		if card == nil {
			card = &aiToolCard{ID: toolCallID(ev.ToolCall), Name: toolCallName(ev.ToolCall), Round: ev.Round}
			msg.cards = append(msg.cards, *card)
			card = &msg.cards[len(msg.cards)-1]
		}
		card.Status = status
		card.Result = formatAgentResult(ev.ToolResult)
		card.Full = ev.ToolResult
		card.Evidence, card.EvidenceSQL = toolEvidence(ev.ToolResult)
		card.DurMS = ev.Duration.Milliseconds()
		card.Bytes = ev.ResultBytes
		card.Cached = ev.Cached
		card.Truncated = ev.Truncated
		if ev.Round > 0 {
			card.Round = ev.Round
		}
		if len(msg.tools) == 0 {
			msg.tools = append(msg.tools, "← "+formatAgentResult(ev.ToolResult))
		} else {
			msg.tools[len(msg.tools)-1] += "  " + formatAgentResult(ev.ToolResult)
		}
		a.ai.Chat.estimate += ai.EstimateTokens(ev.ToolResult)
	case app.AgentBudgetUpdate:
		if ev.Budget != nil {
			msg.budget = formatAgentBudget(ev.Budget)
			if ev.Budget.PromptTokens > 0 {
				a.ai.Chat.estimate = ev.Budget.PromptTokens
			}
		}
	case app.AgentUsage:
		if ev.Usage != nil {
			a.ai.Chat.usage.PromptTokens += ev.Usage.PromptTokens
			a.ai.Chat.usage.CompletionTokens += ev.Usage.CompletionTokens
			a.ai.Chat.usage.TotalTokens += ev.Usage.TotalTokens
			a.updateAITokenScale(a.ai.Chat.reqModel, a.ai.Chat.estimate, ev.Usage.PromptTokens)
		}
	case app.AgentDone:
		a.addAIUsage()
		msg.done = true
		a.ai.Chat.streaming = false
		a.ai.Chat.cancel = nil
		a.saveAIChat()
		app.LogInfo("ai", "agent done", "dur_ms", time.Since(a.ai.Chat.started).Milliseconds(),
			"tokens", a.ai.Chat.usage.TotalTokens, "tools", len(msg.cards))
	case app.AgentError:
		a.addAIUsage()
		markAIToolCards(msg, "stopped")
		if ev.Err != nil {
			text := aiErrorText(ev.Err)
			msg.err = text
			a.ai.Chat.err = text
			app.LogWarn("ai", "agent error", "err", ev.Err.Error())
		}
		msg.done = true
		a.ai.Chat.streaming = false
		a.ai.Chat.cancel = nil
		a.saveAIChat()
	}
	a.bumpAIChat()
}

// requestAgentApproval 在真机上把审批请求投回 UI 线程并等待用户选择。
func (a *root) requestAgentApproval(win interface {
	Update(func())
}, headless, enabled bool, testApprove func(ai.ToolCall) bool, seq uint64, ctx context.Context, call ai.ToolCall) (bool, error) {
	if testApprove != nil {
		return testApprove(call), nil
	}
	if a.ai.Chat.approveAll.Load() || a.agentToolApproved(call.Name) {
		return true, nil
	}
	if !enabled || headless || win == nil || !aiNeedsApproval(call.Name) {
		return true, nil
	}
	ap := &aiApproval{Call: call, Reply: make(chan bool, 1)}
	a.safeUpdateOnlyFunc(win.Update, func() {
		if seq != a.ai.Chat.seq {
			select {
			case ap.Reply <- false:
			default:
			}
			return
		}
		if ap.AllowAll == nil {
			ap.AllowAll = myui.NewSignal(false)
		}
		if ap.AllowTool == nil {
			ap.AllowTool = myui.NewSignal(false)
		}
		a.ai.Chat.approval = ap
		a.bumpAIChat()
	})
	select {
	case ok := <-ap.Reply:
		return ok, nil
	case <-ctx.Done():
		a.safeUpdateOnlyFunc(win.Update, func() {
			if a.ai.Chat.approval == ap {
				a.ai.Chat.approval = nil
				a.bumpAIChat()
			}
		})
		return false, ctx.Err()
	}
}

func aiNeedsApproval(name string) bool {
	return app.ToolNeedsApproval(name)
}

func (a *root) agentToolApproved(name string) bool {
	a.ai.Chat.approvedMu.Lock()
	defer a.ai.Chat.approvedMu.Unlock()
	return a.ai.Chat.approved[name]
}

func (a *root) approveAgentTool(name string) {
	a.ai.Chat.approvedMu.Lock()
	defer a.ai.Chat.approvedMu.Unlock()
	if a.ai.Chat.approved == nil {
		a.ai.Chat.approved = map[string]bool{}
	}
	a.ai.Chat.approved[name] = true
}

func (a *root) resolveAgentApproval(ok bool) {
	ap := a.ai.Chat.approval
	if ap == nil {
		return
	}
	if ok && ap.AllowTool != nil && ap.AllowTool.Peek() {
		a.approveAgentTool(ap.Call.Name)
	}
	if ok && ap.AllowAll != nil && ap.AllowAll.Peek() {
		a.ai.Chat.approveAll.Store(true)
	}
	a.ai.Chat.approval = nil
	scope := "once"
	if !ok {
		scope = "denied"
	} else if ap.AllowAll != nil && ap.AllowAll.Peek() {
		scope = "request"
	} else if ap.AllowTool != nil && ap.AllowTool.Peek() {
		scope = "tool"
	}
	app.LogInfo("ai", "tool approval", "tool", ap.Call.Name, "allowed", ok, "scope", scope)
	select {
	case ap.Reply <- ok:
	default:
	}
	a.bumpAIChat()
}

func toolCallID(call *ai.ToolCall) string {
	if call == nil {
		return ""
	}
	return call.ID
}

func toolCallName(call *ai.ToolCall) string {
	if call == nil {
		return ""
	}
	return call.Name
}

func findAIToolCard(msg *aiChatMessage, call *ai.ToolCall) *aiToolCard {
	if msg == nil || call == nil {
		return nil
	}
	for i := len(msg.cards) - 1; i >= 0; i-- {
		card := &msg.cards[i]
		if call.ID != "" && card.ID == call.ID {
			return card
		}
		if call.ID == "" && card.Name == call.Name && card.Args == call.Arguments && card.Status == "running" {
			return card
		}
	}
	return nil
}

func markAIToolCards(msg *aiChatMessage, status string) {
	if msg == nil {
		return
	}
	for i := range msg.cards {
		if msg.cards[i].Status == "running" {
			msg.cards[i].Status = status
		}
	}
}

func toolEvidence(result string) (string, string) {
	var payload struct {
		Evidence *struct {
			Connection string `json:"connection"`
			Schema     string `json:"schema"`
			Table      string `json:"table"`
			SQL        string `json:"sql"`
			Offset     int    `json:"offset"`
			RowCount   int    `json:"rowCount"`
		} `json:"evidence"`
	}
	if json.Unmarshal([]byte(result), &payload) != nil || payload.Evidence == nil {
		return "", ""
	}
	e := payload.Evidence
	parts := make([]string, 0, 4)
	if e.Connection != "" {
		parts = append(parts, e.Connection)
	}
	if e.Table != "" {
		table := e.Table
		if e.Schema != "" {
			table = e.Schema + "." + table
		}
		parts = append(parts, table)
	}
	if e.SQL != "" {
		parts = append(parts, "SQL: "+truncateRunes(e.SQL, 120))
	}
	if e.Offset > 0 || e.RowCount > 0 {
		parts = append(parts, fmt.Sprintf("offset %d · %d rows", e.Offset, e.RowCount))
	}
	return strings.Join(parts, " · "), e.SQL
}

func formatAgentBudget(b *app.AgentBudget) string {
	if b == nil {
		return ""
	}
	parts := []string{locales.AiAgentRound(b.Round, b.Rounds)}
	if b.MaxPromptTokens > 0 {
		parts = append(parts, locales.AiAgentPrompt(b.PromptTokens, b.MaxPromptTokens))
	}
	if b.MaxToolCalls > 0 {
		parts = append(parts, locales.AiAgentTools(b.ToolCalls, b.MaxToolCalls))
	}
	if b.MaxToolResultTokens > 0 {
		parts = append(parts, locales.AiAgentToolTokens(b.ToolResultTokens, b.MaxToolResultTokens))
	}
	if b.MaxTotalTokens > 0 {
		parts = append(parts, locales.AiAgentTotalTokens(b.TotalTokens, b.MaxTotalTokens))
	}
	if b.MaxOutputTokens > 0 {
		parts = append(parts, locales.AiAgentOutputTokens(b.OutputTokens, b.MaxOutputTokens))
	}
	if b.Loop {
		parts = append(parts, locales.AiAgentLoopFinal())
	} else if b.Final {
		parts = append(parts, locales.AiAgentBudgetFinal())
	}
	if b.Trimmed {
		parts = append(parts, locales.AiAgentTrimmed())
	}
	return strings.Join(parts, " · ")
}

func formatAgentCall(call *ai.ToolCall) string {
	args := strings.Join(strings.Fields(call.Arguments), " ")
	if r := []rune(args); len(r) > 120 {
		args = string(r[:120]) + "…"
	}
	if args == "" {
		return call.Name
	}
	return call.Name + " " + args
}

func formatAgentResult(result string) string {
	result = strings.Join(strings.Fields(result), " ")
	if r := []rune(result); len(r) > 160 {
		result = string(r[:160]) + "…"
	}
	if result == "" {
		return "ok"
	}
	return result
}
