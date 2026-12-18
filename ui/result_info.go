package ui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/locales"
)

// resultMode 是结果区上方信息栏的形态；切换形态才重建，进度/错误/行数只更新绑定。
type resultMode uint8

const (
	resultModeEmptyConnect resultMode = iota
	resultModeEmptyHint
	resultModePlan
	resultModeRunning
	resultModeError
	resultModeNonQuery
	resultModeQuery
)

// resultInfo 是信息栏的扁平视图模型。字段都可比较，Store 只唤醒真正变化的绑定。
type resultInfo struct {
	Mode           resultMode
	Running        bool
	Canceling      bool
	Rows           int
	Bytes          int64
	Err            string
	Affected       int64
	Truncated      bool
	StmtRuns       int
	HasPinned      bool
	CommandConsole bool
}

// syncResultInfo 把当前运行态/网格整理成信息栏模型；由 resultChanged 在 UI 线程调用。
func (a *root) syncResultInfo() {
	if a.resultInfo == nil {
		return
	}
	info := resultInfo{
		StmtRuns:       len(a.tabs.StmtRuns),
		HasPinned:      a.hasPinned(),
		CommandConsole: a.commandConsole(),
	}
	switch {
	case a.ai.Plan.open:
		info.Mode = resultModePlan
	default:
		rt := a.currentRuntime()
		switch {
		case rt != nil && rt.Running():
			info.Mode = resultModeRunning
			info.Running = true
			info.Canceling = rt.Canceling()
			info.Rows, info.Bytes = rt.Progress()
		case rt != nil && rt.Err() != "":
			info.Mode = resultModeError
			info.Err = rt.Err()
		case rt != nil && rt.Result() != nil:
			r := rt.Result()
			if r.IsQuery {
				info.Mode = resultModeQuery
				info.Truncated = r.Truncated
			} else {
				info.Mode = resultModeNonQuery
				info.Affected = r.Affected
			}
		case a.activeSession() == nil:
			info.Mode = resultModeEmptyConnect
		default:
			info.Mode = resultModeEmptyHint
		}
	}
	a.resultInfo.Set(info)
}

// resultStatusBar 是结果区上方常驻的信息栏：只建一次，形态用 Show 切换，
// 进度/错误/受影响行数通过 Store 的 Select 局部更新。
func (a *root) resultStatusBar() {
	st := a.resultInfo
	mode := st.Select(func(s *resultInfo) resultMode { return s.Mode })
	ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
		showStmt := st.Select(func(s *resultInfo) bool {
			return s.Mode != resultModePlan && (s.StmtRuns > 1 || s.HasPinned)
		})
		ui.Show(showStmt, func() {
			ui.DynamicOn(func() int { return a.resultVersion.Get() }, func(int) {
				a.stmtTabs()
			})
		})
		ui.Show(func() bool { return mode.Get() == resultModePlan }, func() {
			ui.DynamicOn(func() int { return a.resultVersion.Get() }, func(int) {
				a.planPane()
			})
		})
		ui.Show(func() bool { return mode.Get() == resultModeRunning }, func() { a.resultRunningInfo(st) })
		ui.Show(func() bool { return mode.Get() == resultModeError }, func() { a.resultErrorInfo(st) })
		ui.Show(func() bool { return mode.Get() == resultModeQuery }, func() { a.resultQueryInfo(st) })
		ui.Show(func() bool { return mode.Get() == resultModeNonQuery }, func() { a.resultAffectedInfo(st) })
		ui.Show(func() bool { return mode.Get() == resultModeEmptyConnect }, func() {
			ui.Text(locales.ResultConnectFirst()).Style(style.TextColor(style.Palette.TextMuted))
		})
		ui.Show(func() bool { return mode.Get() == resultModeEmptyHint }, func() {
			ui.Text(locales.ResultRunHint()).Style(style.TextColor(style.Palette.TextMuted))
		})
	})
}

// resultRunningInfo 是执行中的一行：状态、已收行数/字节与停止按钮。
func (a *root) resultRunningInfo(st *ui.Store[resultInfo]) {
	canceling := st.Select(func(s *resultInfo) bool { return s.Canceling })
	rows := st.Select(func(s *resultInfo) int { return s.Rows })
	bytes := st.Select(func(s *resultInfo) int64 { return s.Bytes })
	status := ui.NewMemo(func() string {
		if canceling.Get() {
			return locales.ResultCanceling()
		}
		return locales.ResultRunning()
	})
	detail := ui.NewMemo(func() string {
		n := rows.Get()
		if n <= 0 {
			return ""
		}
		out := locales.ResultReceivedRows(n)
		if b := bytes.Get(); b > 0 {
			out += " · " + humanBytes(b)
		}
		return out
	})
	hasDetail := ui.NewMemo(func() bool { return detail.Get() != "" })
	ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
		ui.Spinner()
		ui.Text(status)
		ui.Show(hasDetail, func() {
			ui.Text(detail).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		})
		ui.Show(func() bool { return !canceling.Get() }, func() {
			ui.Button(locales.ResultStop()).OnClick(func() { a.stopActiveRuns() })
		})
	})
}

// resultErrorInfo 是失败态：错误正文与 AI 修复入口。
func (a *root) resultErrorInfo(st *ui.Store[resultInfo]) {
	errText := st.Select(func(s *resultInfo) string { return s.Err })
	command := st.Select(func(s *resultInfo) bool { return s.CommandConsole })
	ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
		ui.Text(locales.ResultFailed()).Style(style.FontWeight(style.Bold))
		ui.Spacer()
		ui.Show(func() bool { return !command.Get() }, func() {
			ui.Button(locales.ResultAIFix()).OnClick(func() { a.fixErrorSQL() })
		})
	})
	a.withResultFont(ui.Text(errText).Style(style.TextColor(style.Palette.Danger), style.Font("monospace")))
}

// resultQueryInfo 是查询结果的信息行：截断提示。
func (a *root) resultQueryInfo(st *ui.Store[resultInfo]) {
	truncated := st.Select(func(s *resultInfo) bool { return s.Truncated })
	ui.Show(truncated, func() {
		ui.Badge(locales.ResultTruncated(a.settings.ResultPrefs.BudgetMB))
	})
}

// resultAffectedInfo 是写语句的信息行：受影响行数。
func (a *root) resultAffectedInfo(st *ui.Store[resultInfo]) {
	affected := st.Select(func(s *resultInfo) int64 { return s.Affected })
	label := ui.NewMemo(func() string { return locales.ResultAffected(int(affected.Get())) })
	ui.Text(label)
}

// resultToolbarHost 是结果工具条：交互项多，仍按 resultVersion 重建，
// 但与信息栏分离，状态变化不再重建整块信息区。
func (a *root) resultToolbarHost() {
	ui.DynamicOn(func() int { return a.resultVersion.Get() }, func(int) {
		if a.ai.Plan.open {
			return
		}
		if a.grid.hidden.Peek() || a.grid.data.result == nil {
			return
		}
		a.gridControls(a.grid.data.result, gridConsole)
	})
}
