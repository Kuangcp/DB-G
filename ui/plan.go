package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/ai"
	"db-g/ai/plan"
	"db-g/app"
	"db-g/engine"
	"db-g/locales"
	dbsql "db-g/sql"
)

// planState 是执行计划结果区的状态。
type planState struct {
	open    bool
	loading bool
	confirm bool
	analyze bool
	sql     string
	kind    string
	err     string
	raw     string
	nodes   []plan.PlanNode
}

// planTimeout 限住一次 EXPLAIN；ANALYZE 可能跑得久一些。
const planTimeout = 20 * time.Second

// explainSQL 返回当前要分析的 SQL：选区优先，否则光标语句。
func (a *root) explainSQL() (string, bool) {
	if sel, ok := a.code.SelectedText(); ok && strings.TrimSpace(sel) != "" {
		return strings.TrimSpace(sel), true
	}
	text := a.code.Text()
	if st, ok := app.StatementAt(text, a.code.state.Cursor()); ok {
		sql := strings.TrimSpace(text[st.Start:st.End])
		return sql, sql != ""
	}
	return "", false
}

// runExplain 生成执行计划；analyze 为 true 时必须由调用方先确认。
func (a *root) runExplain(analyze bool) {
	if a.commandConsole() {
		return
	}
	if a.ai.Plan.loading {
		return
	}
	sql, ok := a.explainSQL()
	if !ok {
		a.consoleErr = locales.PlanNoSQL()
		return
	}
	if analyze {
		switch strings.ToUpper(dbsql.FirstWord(sql)) {
		case "SELECT", "WITH":
		default:
			a.consoleErr = locales.PlanAnalyzeSelectOnly()
			return
		}
	}
	sess := a.activeSession()
	if sess == nil {
		a.consoleErr = locales.ResultConnectFirst()
		return
	}
	if analyze && !sess.Caps().Has(engine.CapExplainAnalyze) {
		a.consoleErr = locales.PlanAnalyzeUnsupported()
		return
	}
	pe, ok := sess.(engine.PlanExplainer)
	if !ok || !sess.Caps().Has(engine.CapExplain) {
		a.consoleErr = locales.PlanUnsupported()
		return
	}
	kind := ""
	if p, ok := a.store.Get(a.activeConnID()); ok {
		kind = p.Kind
	}
	a.ai.Plan = planState{
		open: true, loading: true, analyze: analyze, sql: sql, kind: kind,
	}
	// 启动时结果区默认收起；执行计划要像执行语句一样自动展开结果区。
	if a.resultsIntroHidden || a.resultsHidden {
		a.resultsIntroHidden = false
		a.resultsHidden = false
	}
	run := func() (*engine.QueryResult, error) {
		ctx, cancel := context.WithTimeout(context.Background(), planTimeout)
		defer cancel()
		return pe.Explain(ctx, sql, engine.ExplainOptions{Analyze: analyze, Buffers: analyze})
	}
	done := func(res *engine.QueryResult, err error) {
		a.ai.Plan.loading = false
		if err != nil {
			a.ai.Plan.err = app.ErrorText(err)
			return
		}
		a.ai.Plan.raw = planRaw(res)
		nodes, perr := plan.Parse(kind, res.Columns, res.Rows)
		if perr != nil {
			a.ai.Plan.err = perr.Error()
			return
		}
		a.ai.Plan.nodes = nodes
		app.LogInfo("ai", "plan parsed", "kind", kind, "nodes", countPlanNodes(nodes), "analyze", analyze)
	}
	var (
		res *engine.QueryResult
		err error
	)
	a.runBackground(func() {
		res, err = run()
	}, func() {
		done(res, err)
	})
}

func countPlanNodes(nodes []plan.PlanNode) int {
	n := len(nodes)
	for _, node := range nodes {
		n += countPlanNodes(node.Children)
	}
	return n
}

// planRawValue 把驱动返回的单元格转成可读文本；[]byte 不能走 fmt.Sprint，
// 否则会复制出 "[50 48 …]" 这样的字节串。
func planRawValue(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []byte:
		return string(x)
	default:
		return fmt.Sprint(x)
	}
}

func planRaw(res *engine.QueryResult) string {
	if res == nil {
		return ""
	}
	var b strings.Builder
	for _, row := range res.Rows {
		for i, v := range row {
			if i > 0 {
				b.WriteByte('\t')
			}
			b.WriteString(planRawValue(v))
		}
		b.WriteByte('\n')
	}
	return strings.TrimRight(b.String(), "\n")
}

// planPane 在结果区展示执行计划；它覆盖普通结果，关闭后回到结果表。
func (a *root) planPane() {
	c := ui.Current()
	ps := &a.ai.Plan
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(6)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(locales.TopExecPlan()).Style(s.FontWeight(s.Bold))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ps.kind != "" {
				ui.Badge(ps.kind)
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ps.analyze {
				ui.Badge("ANALYZE")
			}
			ui.Spacer()
			if !ps.loading && planHasOutput(ps) {
				iconButtonPlain(iconCopy, locales.PlanCopy(), s.Palette.TextMuted).OnClick(func() {
					c.WriteClipboard(planCopyText(ps))
					a.toastInfo(locales.ViewerCopied())
				})
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !ps.loading && len(ps.nodes) > 0 {
				ui.Button(locales.PlanAIDiagnose()).OnClick(func() {
					a.diagnosePlan()
				})
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				if a.planAnalyzeSupported() && legacyClicked(ui.Button(locales.PlanAnalyzeRerun())) {
					ps.confirm = true
				}
			}
			// TODO(mygo 1.0): this handler changes ps.open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.CommonClose()).OnClick(func() {
				ps.open = false
			})
		})
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case ps.loading:
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.Spinner()
				ui.Text(locales.PlanAnalyzing())
			})
		case ps.err != "":
			ui.Text(locales.PlanParseFailed()).Style(s.FontWeight(s.Bold), s.TextColor(s.Palette.Danger))
			a.withResultFont(ui.Text(ps.err).Style(s.TextColor(s.Palette.Danger), s.Font("monospace")))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(ps.nodes) > 0 {
			maxCost := planMaxCost(ps.nodes)
			ui.ScrollView().Style(s.Grow(1)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					for _, node := range ps.nodes {
						a.planNode(node, 0, maxCost)
					}
				})
			})
		} else if ps.raw != "" && !ps.loading {
			ui.Text(locales.PlanRaw()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
			a.withResultFont(ui.Text(ps.raw).Style(s.Font("monospace")))
		}
	})
}

// planAnalyzeSupported 报告当前数据源是否支持 EXPLAIN ANALYZE。
func (a *root) planAnalyzeSupported() bool {
	sess := a.activeSession()
	return sess != nil && sess.Caps().Has(engine.CapExplainAnalyze)
}

func planMaxCost(nodes []plan.PlanNode) float64 {
	max := 0.0
	for _, n := range nodes {
		if n.Cost > max {
			max = n.Cost
		}
		if c := planMaxCost(n.Children); c > max {
			max = c
		}
	}
	return max
}

// planCopyText 返回可复制的计划文本：优先原始 EXPLAIN 输出，解析失败时也仍然可复制。
func planCopyText(ps *planState) string {
	if raw := strings.TrimSpace(ps.raw); raw != "" {
		return raw
	}
	return plan.Text(ps.nodes)
}

func planHasOutput(ps *planState) bool {
	return strings.TrimSpace(ps.raw) != "" || len(ps.nodes) > 0
}

// planFont 返回计划树正文的字体：沿用结果区字体设置，未设置时跟随主题。
func (a *root) planFont() (string, float32) {
	c := ui.Current()
	family := strings.TrimSpace(a.settings.FontPrefs.Result.Family)
	size := float32(a.settings.FontPrefs.Result.Size)
	if size <= 0 {
		size = c.Theme().FontSize
	}
	return family, size
}

func planText(text, family string, size float32) ui.Element {
	el := ui.Text(text).Style(s.FontSize(size))
	if family != "" {
		// TODO(mygo 1.0): .Font is an attribute now: put s.Font(…) in the element's Style, given a signal or a function of the state
		el = el.Style(s.Font(family))
	}
	return el
}

func (a *root) planNode(n plan.PlanNode, depth int, maxCost float64) {
	col := s.Palette.Text
	if maxCost > 0 && n.Cost >= maxCost*0.5 {
		col = s.Palette.Danger
	}
	family, size := a.planFont()
	bullet := size - 4
	if bullet < 8 {
		bullet = 8
	}
	small := size - 1
	if small < 8 {
		small = 8
	}
	var metrics []string
	if n.StartupCost > 0 && n.Cost > 0 {
		metrics = append(metrics, fmt.Sprintf("startup %.1f → cost %.1f", n.StartupCost, n.Cost))
	} else if n.Cost > 0 {
		metrics = append(metrics, fmt.Sprintf("cost %.1f", n.Cost))
	}
	if n.Rows > 0 {
		metrics = append(metrics, fmt.Sprintf("rows %.0f", n.Rows))
	}
	if n.Actual > 0 {
		metrics = append(metrics, "actual "+n.Actual.String())
	}
	if n.ActualRows > 0 {
		metrics = append(metrics, fmt.Sprintf("actual rows %.0f", n.ActualRows))
	}
	if n.Loops > 1 {
		metrics = append(metrics, fmt.Sprintf("loops %.0f", n.Loops))
	}
	// 每个节点用可换行的行承载 Op/表名/指标，Detail 与 Buffers 单独换行，
	// 不再把整条计划挤成一行被右侧裁掉。
	ui.Column().Style(s.Width(s.Fill), s.Gap(1), s.Padding(0, 0, 0, float32(depth)*16)).Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true), s.Width(s.Fill)).Children(func() {
			planText("•", family, bullet).Style(s.TextColor(s.Palette.TextMuted))
			planText(n.Op, family, size+1).Style(s.FontWeight(s.Bold), s.TextColor(col))
			if n.Relation != "" {
				planText(n.Relation, family, size).Style(s.TextColor(s.Palette.TextMuted))
			}
			for _, m := range metrics {
				planText(m, family, small).Style(s.TextColor(s.Palette.TextMuted))
			}
		})
		if n.Detail != "" && n.Detail != n.Op {
			planText(n.Detail, family, small).Style(s.TextColor(s.Palette.TextMuted), s.Width(s.Fill))
		}
		if n.Buffers != "" {
			planText(n.Buffers, family, small).Style(s.TextColor(s.Palette.TextMuted), s.Width(s.Fill))
		}
	})
	for _, child := range n.Children {
		a.planNode(child, depth+1, maxCost)
	}
}

// planConfirmModal 是 EXPLAIN ANALYZE 的每次确认。
func (a *root) planConfirmModal() {
	if !a.ai.Plan.confirm {
		return
	}
	// TODO(mygo 1.0): legacyModal takes a signal in 1.0, not a pointer: keep a.ai.Plan.confirm in a *ui.Signal and pass it
	// TODO(mygo 1.0): legacyModal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	legacyModal(&a.ai.Plan.confirm, func() {
		ui.Text(locales.PlanAnalyzeTitle()).Style(s.FontWeight(s.Bold))
		ui.Text(locales.PlanAnalyzeHint()).
			Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		ui.Text(a.ai.Plan.sql).Style(s.Font("monospace"), s.FontSize(11), s.SingleLine(true)).Tooltip(a.ai.Plan.sql)
		ui.Spacer()
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			// TODO(mygo 1.0): this handler changes a.ai.Plan.confirm, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.CommonCancel()).OnClick(func() {
				a.ai.Plan.confirm = false
			})
			ui.PrimaryButton(locales.PlanRunAnalyze()).OnClick(func() {
				a.ai.Plan.confirm = false
				a.runExplain(true)
			})
		})
	}).Style(s.Width(560), s.Height(240))
}

// diagnosePlan 把计划树发给 AI 面板诊断。
func (a *root) diagnosePlan() {
	if len(a.ai.Plan.nodes) == 0 {
		return
	}
	snap := a.aiSnapshot()
	planText := plan.Text(a.ai.Plan.nodes)
	msgs, rep := ai.BuildPlan(snap, planText, a.ai.Plan.analyze, a.aiBudget("chat", a.aiTaskMaxTokens("chat")))
	a.ai.Chat.open = true
	a.bumpAILayout()
	a.ai.Chat.lastCtx = aiContextNote(rep, locales.PlanContext())
	if err := a.startAIRequest("plan", locales.TopExecPlan(), rep, aiContextNote(rep, locales.PlanTextBytes(len(planText))), locales.PlanDiagnoseAsk(), msgs); err != nil {
		a.ai.Chat.err = err.Error()
	}
}
