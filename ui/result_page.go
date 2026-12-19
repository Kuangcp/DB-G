package ui

import (
	"fmt"
	"strings"
	"time"

	"db-g/app"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/engine"
	"db-g/locales"
)

// pageToolbar 渲染分页控件：上一页/下一页、每页行数与统计总行数。
func (a *root) pageToolbar(r *engine.QueryResult) {
	ps := a.tabs.PageStates[a.currentRuntimeID()]
	if ps == nil || r == nil || !r.IsQuery {
		return
	}
	busy := a.pageBusy(ps)
	dirty := a.editSet().Count() > 0
	disabled := busy || dirty
	if ps.Loading {
		ui.Spinner()
		ui.Text(locales.PagingLoading()).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
	}
	iconButtonFlat(iconChevronLeft, locales.PagingPrev(), style.Transparent).
		Disabled(disabled || ps.Page <= 0).OnClick(func() {
		a.changePage(-1)
	})
	ui.Text(locales.PagingPage(ps.Page+1)).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
	iconButtonFlat(iconChevronRight, locales.PagingNext(), style.Transparent).
		Disabled(disabled || !a.canNextPage(ps)).OnClick(func() {
		a.changePage(1)
	})
	pages := int64(1)
	if ps.TotalKnown && ps.Total > 0 {
		pages = (ps.Total + int64(ps.Size) - 1) / int64(ps.Size)
	}
	if ps.TotalKnown {
		ui.Text(locales.PagingPages(int(pages))).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
	}
	ui.Text(locales.PagingPerPage(ps.Size)).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
	if ps.CountLoading {
		ui.Spinner()
		ui.Text(locales.PagingCounting()).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
	} else if !ps.TotalKnown {
		iconButtonFlat(iconHash, locales.PagingCountRows(), style.Transparent).Disabled(busy).OnClick(func() {
			a.countRows()
		})
	} else {
		ui.Text(locales.PagingTotal(int(ps.Total))).Style(style.FontSize(11.5), style.TextColor(style.Palette.Accent), style.SingleLine(true))
	}
}

// pageBusy 报告分页/统计是否正在执行。
func (a *root) pageBusy(ps *pageState) bool {
	if ps == nil {
		return false
	}
	if ps.Loading || ps.CountLoading {
		return true
	}
	if ps.PageRuntime != "" && a.runtimeFor(ps.PageRuntime).Running() {
		return true
	}
	return ps.CountRuntime != "" && a.runtimeFor(ps.CountRuntime).Running()
}

// canNextPage 报告是否还有下一页：未知总数时看驱动是否还有更多行。
func (a *root) canNextPage(ps *pageState) bool {
	if ps == nil || ps.Loading || ps.CountLoading {
		return false
	}
	if ps.TotalKnown {
		return int64(ps.Page+1)*int64(ps.Size) < ps.Total
	}
	return ps.HasMore
}

// changePage 加载上一页/下一页；成功后才替换当前结果行。
func (a *root) changePage(delta int) {
	id := a.currentRuntimeID()
	ps := a.tabs.PageStates[id]
	base := a.currentRuntime()
	if ps == nil || base == nil || a.pageBusy(ps) || a.activeSession() == nil {
		return
	}
	if a.editSet().Count() > 0 {
		a.consoleErr = locales.PageDirty()
		return
	}
	target := ps.Page + delta
	if target < 0 {
		return
	}
	if ps.TotalKnown && int64(target)*int64(ps.Size) >= ps.Total {
		return
	}
	sql, ok := app.PageSQLFor(a.connKind(), ps.BaseSQL, target*ps.Size, ps.Size)
	if !ok {
		a.consoleErr = locales.PageUnsupported()
		return
	}
	expected := base.Result()
	rtID := id + "#page"
	rt := a.runtimeFor(rtID)
	if rt.Running() {
		return
	}
	ps.Loading, ps.PageRuntime = true, rtID
	rt.SetPageSize(ps.Size)
	rt.SetOnDone(func(res *engine.QueryResult, errMsg string, _ time.Duration) {
		apply := func() {
			ps.Loading = false
			if errMsg != "" {
				a.consoleErr = locales.PageFailed(errMsg)
				return
			}
			if a.tabs.PageStates[id] != ps || base.Result() != expected {
				return
			}
			r := base.Result()
			if res == nil || !res.IsQuery || r == nil {
				a.consoleErr = locales.PageNoResult()
				return
			}
			r.Rows = res.Rows
			r.Truncated = res.Truncated
			r.HasMore = res.HasMore
			r.ExecDuration = res.ExecDuration
			r.FetchDuration = res.FetchDuration
			// 结果行被原地替换：控制台网格的视图缓存与行纪元都要失效，
			// 即使翻页完成时用户正停在别的标签上。
			if cg := a.tabs.ConsoleGrid; cg != nil {
				cg.view.invalidate()
				cg.rowEpoch++
			}
			ps.Page = target
			ps.HasMore = res.HasMore && !res.Truncated
			if a.currentRuntimeID() == id {
				// 网格/内联编辑属于窗口 UI；headless 下这里可能跑在 Console
				// 的 goroutine 里，写 reactive 信号会 panic（跨线程写）。
				if a.hasWindow() {
					a.grid.view.clear()
					a.grid.row = 0
					a.stopInlineEdit()
				}
				a.editSet().Clear()
			}
		}
		a.postUI(apply)
	})
	if !rt.RunTimeout(a.activeSession(), sql, a.queryTimeoutFor()) {
		ps.Loading = false
		a.consoleErr = locales.PageStartFailed()
	}
}

// countRows 用 COUNT(*) 包住原始查询统计总行数；显式点击才执行。
func (a *root) countRows() {
	id := a.currentRuntimeID()
	ps := a.tabs.PageStates[id]
	if ps == nil || ps.TotalKnown || a.pageBusy(ps) {
		return
	}
	sql, ok := app.PageCountSQL(a.connKind(), ps.BaseSQL)
	if !ok {
		a.consoleErr = locales.CountUnsupported()
		return
	}
	rtID := id + "#count"
	rt := a.runtimeFor(rtID)
	if rt.Running() {
		return
	}
	ps.CountLoading, ps.CountRuntime = true, rtID
	rt.SetPageSize(1)
	rt.SetOnDone(func(res *engine.QueryResult, errMsg string, _ time.Duration) {
		apply := func() {
			if a.tabs.PageStates[id] != ps {
				return
			}
			ps.CountLoading = false
			if errMsg != "" {
				a.consoleErr = locales.CountFailed(errMsg)
				return
			}
			n, ok := countResult(res)
			if !ok {
				a.consoleErr = locales.CountBadResult()
				return
			}
			ps.Total, ps.TotalKnown = n, true
		}
		a.postUI(apply)
	})
	if !rt.RunTimeout(a.activeSession(), sql, a.queryTimeoutFor()) {
		ps.CountLoading = false
		a.consoleErr = locales.CountStartFailed()
	}
}

func countResult(res *engine.QueryResult) (int64, bool) {
	if res == nil || len(res.Rows) == 0 || len(res.Rows[0]) == 0 {
		return 0, false
	}
	switch v := res.Rows[0][0].(type) {
	case int64:
		return v, true
	case int:
		return int64(v), true
	case uint64:
		if v > 1<<63-1 {
			return 0, false
		}
		return int64(v), true
	case float64:
		return int64(v), v >= 0
	case []byte:
		var n int64
		if _, err := fmt.Sscan(string(v), &n); err == nil && n >= 0 {
			return n, true
		}
	case string:
		var n int64
		if _, err := fmt.Sscan(v, &n); err == nil && n >= 0 {
			return n, true
		}
	}
	return 0, false
}

// filterModal 渲染每列筛选输入。
func (a *root) filterModal() {
	ui.Dialog(a.dialogFlag(&a.grid.filterOpen), func(panel ui.Element) {
		title := locales.FilterTitle()
		if r := a.currentRuntime().Result(); r != nil && a.grid.filterCol >= 0 && a.grid.filterCol < len(r.Columns) {
			title = locales.FilterTitleColumn(r.Columns[a.grid.filterCol])
		}
		ui.Text(title).Style(style.FontWeight(style.Bold))
		ui.TextInput(a.grid.filterText).Placeholder(locales.FilterPlaceholder()).AutoFocus()
		ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
			ui.Button(locales.CommonCancel()).OnClick(func() {
				a.setDialogFlag(&a.grid.filterOpen, false)
			})
			ui.PrimaryButton(locales.FilterApply()).OnClick(func() {
				a.grid.view.setFilter(a.grid.filterCol, a.grid.filterText.Peek())
				a.setDialogFlag(&a.grid.filterOpen, false)
				a.resultChanged()
			})
		})
	})
}

// recordPageState 在语句执行成功后记录分页状态。
func (a *root) recordPageState(runtimeID, sql string, res *engine.QueryResult) {
	delete(a.tabs.PageStates, runtimeID)
	if res == nil || !res.IsQuery {
		return
	}
	size := a.settings.ResultPrefs.PageSize
	if size <= 0 {
		size = app.DefaultResultPageSize
	}
	if rt := a.runtimeFor(runtimeID); rt != nil {
		if n := rt.PageSize(); n > 0 {
			size = n
		}
	}
	if _, ok := app.PageSQLFor(a.connKind(), sql, 0, size); !ok {
		return
	}
	a.tabs.PageStates[runtimeID] = &pageState{
		Size: size, BaseSQL: sql,
		HasMore: res.HasMore && !res.Truncated,
	}
	a.grid.view.invalidate()
}

// canStream 报告能否全量流式导出（驱动实现 RowStreamer 且有可重放的 SQL）。
func (a *root) canStream() bool {
	sess := a.activeSession()
	if sess == nil || strings.TrimSpace(a.tabs.LastExecSQL) == "" {
		return false
	}
	_, ok := sess.(engine.RowStreamer)
	return ok
}
