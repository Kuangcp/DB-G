package ui

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"

	"db-g/app"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/engine"
	"db-g/locales"
	"db-g/sql"
)

// displayToResult 把显示顺序的行号换成结果行下标（排序/筛选后两者不同）。
func (a *root) displayToResult(r *engine.QueryResult, displayRow int) int {
	rows := a.grid.view.apply(r)
	if displayRow < 0 || displayRow >= len(rows) {
		return -1
	}
	return rows[displayRow]
}

// cursorDataCol 把 Cells.Cursor（列 ID）换成结果里的数据列下标；行号列或未知列返回 -1。
func (a *root) cursorDataCol(r *engine.QueryResult) int {
	id := a.grid.state.Cells.Cursor
	if id == "" || id == "#" || r == nil {
		return -1
	}
	for i, name := range r.Columns {
		if name == id {
			return i
		}
	}
	return -1
}

// copyCurrentCell 复制当前选区（多格时按 TSV）或光标所在单元格（Ctrl+C 与「复制」按钮共用）。
func (a *root) copyCurrentCell(r *engine.QueryResult) {
	c := ui.Current()
	kind := a.gridKind()
	if rows, cols, multi := a.resultSelection(r); multi {
		c.WriteClipboard(rowsTSVFor(kind, r, rows, cols, false))
		return
	}
	col := a.cursorDataCol(r)
	row := a.displayToResult(r, a.grid.row)
	if r == nil || row < 0 || col < 0 || col >= len(r.Columns) {
		return
	}
	c.WriteClipboard(cellStringFor(kind, r, col, r.Rows[row][col]))
}

// resultSelection 返回当前单元格块选中的结果行与数据列下标（都按显示顺序），
// 以及块是否大于 1×1。行号列（#）不算数据列。
func (a *root) resultSelection(r *engine.QueryResult) (rows, cols []int, multi bool) {
	if r == nil {
		return nil, nil, false
	}
	chosen := make(map[int]bool)
	for k := range a.grid.sel.All() {
		chosen[k] = true
	}
	for i, ri := range a.grid.view.apply(r) {
		if chosen[i] {
			rows = append(rows, ri)
		}
	}
	a.grid.ensure()
	rng := a.grid.state.Cells
	if rng == (ui.ColumnRange{}) {
		rng = a.grid.cells.Peek()
	}
	if rng.All {
		for j := range r.Columns {
			cols = append(cols, j)
		}
	} else {
		anchor, cursor := -1, -1
		for j, name := range r.Columns {
			if name == rng.Anchor {
				anchor = j
			}
			if name == rng.Cursor {
				cursor = j
			}
		}
		if anchor >= 0 || cursor >= 0 {
			if anchor < 0 {
				anchor = cursor
			}
			if cursor < 0 {
				cursor = anchor
			}
			if anchor > cursor {
				anchor, cursor = cursor, anchor
			}
			for j := anchor; j <= cursor; j++ {
				cols = append(cols, j)
			}
		}
	}
	return rows, cols, len(rows) > 1 || len(cols) > 1
}

// blockCSV 把选区写成 CSV（与导出同一套转义；二进制给 base64 摘要）。
func blockCSV(kind string, r *engine.QueryResult, rows, cols []int, header bool) string {
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	if header {
		names := make([]string, len(cols))
		for i, col := range cols {
			names[i] = r.Columns[col]
		}
		_ = w.Write(names)
	}
	for _, row := range rows {
		rec := make([]string, len(cols))
		for i, col := range cols {
			rec[i] = cellStringFor(kind, r, col, cellAt(r.Rows[row], col))
		}
		_ = w.Write(rec)
	}
	w.Flush()
	return strings.TrimSuffix(b.String(), "\n")
}

func (a *root) resultPane() {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Gap(6)).Children(func() {
		// 状态/工具条随 resultVersion 重建；网格节点在下面单独保留，
		// 刷新换数据时横向滚动与列布局不走。
		ui.Dynamic(func() {
			a.resultVersion.Get()
			a.resultInfoNow()
		})
		a.resultGridHost()
	})
}

// resultGridHost 只按「运行态 + 列签名」重建表格：同一份查询刷新时只更新
// items 信号，表格节点（以及它的横向滚动位置）保持不动。
func (a *root) resultGridHost() {
	ui.DynamicOn(func() string { return a.grid.tableSig.Get() }, func(sig string) {
		if sig == "" {
			return
		}
		a.buildResultTable()
	})
}

// resultInfoNow 画结果区上方那部分：结果页签、运行/错误/空态、受影响行数。
// 查询结果本身由持久表格显示。
func (a *root) resultInfoNow() {
	a.syncGridTable()
	if a.ai.Plan.open {
		a.planPane()
		return
	}
	ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
		// 多语句或存在钉住结果时显示结果 tab：pinned 在左，新结果在右。
		if len(a.tabs.StmtRuns) > 1 || a.hasPinned() {
			a.stmtTabs()
		}
		switch {
		case a.currentRuntime().Running():
			rt := a.currentRuntime()
			rows, bytes := rt.Progress()
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Spinner()
				status := locales.ResultRunning()
				if rt.Canceling() {
					status = locales.ResultCanceling()
				}
				ui.Text(status)
				if rows > 0 {
					detail := locales.ResultReceivedRows(rows)
					if bytes > 0 {
						detail += " · " + humanBytes(bytes)
					}
					ui.Text(detail).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
				}
				if !rt.Canceling() {
					ui.Button(locales.ResultStop()).OnClick(func() { a.stopActiveRuns() })
				}
			})
		case a.currentRuntime().Err() != "":
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(locales.ResultFailed()).Style(style.FontWeight(style.Bold))
				ui.Spacer()
				if !a.commandConsole() {
					ui.Button(locales.ResultAIFix()).OnClick(func() {
						a.fixErrorSQL()
					})
				}
			})
			a.withResultFont(ui.Text(a.currentRuntime().Err()).Style(style.TextColor(style.Palette.Danger), style.Font("monospace")))
		case a.currentRuntime().Result() != nil:
			r := a.currentRuntime().Result()
			if !r.IsQuery {
				ui.Text(locales.ResultAffected(int(r.Affected)))
				return
			}
			if r.Truncated {
				ui.Badge(locales.ResultTruncated(a.settings.ResultPrefs.BudgetMB))
			}
		default:
			switch {
			case a.activeSession() == nil:
				ui.Text(locales.ResultConnectFirst()).Style(style.TextColor(style.Palette.TextMuted))
			case true:
				ui.Text(locales.ResultRunHint()).Style(style.TextColor(style.Palette.TextMuted))
			default:
				ui.Text(locales.ResultRunSelectionHint()).Style(style.TextColor(style.Palette.TextMuted))
			}
		}
		if !a.grid.hidden.Peek() && a.grid.data.result != nil {
			a.gridControls(a.grid.data.result, gridConsole)
		}
	})
}

const (
	// resultRestoreRight 是悬浮恢复按钮距窗口右边框的距离。
	resultRestoreRight float32 = 16
	// resultRestoreBottom 是它距状态栏上分隔线的距离。
	resultRestoreBottom float32 = 20
)

// resultRestoreButton 是结果区隐藏后停在右下角的悬浮入口；图标与工具栏里的
// 「隐藏结果区」一致，点击把结果区恢复为普通分屏。
func (a *root) resultRestoreButton() {
	ui.Row().Style(style.Position(style.Absolute), style.Right(resultRestoreRight), style.Bottom(resultFooterHeight+resultRestoreBottom)).Children(func() {
		// TODO(mygo 1.0): this handler changes a.resultsHidden, a.resultsMaximized, a.resultsIntroHidden, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		iconButtonPlain(iconPanelClose, locales.ResultShow(), style.Transparent).OnClick(func() {
			a.resultsHidden = false
			a.resultsMaximized = false
			a.resultsIntroHidden = false
			a.bumpLayout()
			a.bumpResult()
		})
	})
}

// resultDockButtons 是结果区工具栏最右侧的两个按钮：最大化/还原结果区、
// 隐藏结果区。隐藏后的悬浮入口复用同一个隐藏图标。
func (a *root) resultDockButtons() {
	icon, label := iconMaximize, locales.ResultMaximize()
	if a.resultsMaximized {
		icon, label = iconMinimize, locales.ResultRestore()
	}
	// TODO(mygo 1.0): this handler changes a.resultsMaximized, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	iconButtonPlain(icon, label, style.Transparent).OnClick(func() {
		a.resultsMaximized = !a.resultsMaximized
		a.bumpLayout()
		a.bumpResult()
	})
	// TODO(mygo 1.0): this handler changes a.resultsHidden, a.resultsIntroHidden, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	iconButtonPlain(iconPanelClose, locales.ResultHide(), style.Transparent).OnClick(func() {
		a.resultsHidden = true
		a.resultsMaximized = false
		a.resultsIntroHidden = false
		a.bumpLayout()
		a.bumpResult()
	})
}

// 结果网格的列宽：按值自适应，带下限与硬上限。
const (
	rowHeaderWidth = 56  // 行号列固定宽
	minColumnWidth = 56  // 每列下限，避免空列挤成缝
	maxColumnWidth = 320 // 自动测量的初始宽度上限；手动拖拽不受此限制
	charWidth      = 8   // 一个半角字符的估算宽度（DIP）
	cellPad        = 24  // 单元格左右内边距
)

// stmtTabs 是结果区的 Tab 条（结果 N · 状态）：pinned 固定在最左，新执行追加到右侧。
// 点击切换当前展示的结果；钉住的结果带图钉标记（对照 db-k 的 ResultChip）。
func (a *root) stmtTabs() {
	c := ui.Current()
	t := c.Theme()
	ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX)).Children(func() {
		ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for i := range a.tabs.StmtRuns {
				run := a.tabs.StmtRuns[i]
				rt := a.runtimeFor(run.runtimeID)
				active := i == a.tabs.ActiveStmt
				label := locales.ResultTab(run.tabNo)
				state := locales.ResultStateSuccess()
				switch {
				case !run.started:
					state = locales.ResultStateNotRun()
				case rt.Running():
					state = locales.ResultStateRunning()
				case rt.Err() != "":
					state = locales.ResultStateFailed()
				}
				// TODO(mygo 1.0): .Radius(t.Space(1.25)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, style.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				btn := ui.ButtonBase().Label(label+" · "+state).Style(style.Gap(4), style.Padding(2, 7), style.Radius(t.Space(1.25)))
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				if active {
					// TODO(mygo 1.0): .Background is an attribute now: put style.Background(…) in the element's Style, given a signal or a function of the state
					btn.Style(style.Background(style.Palette.Accent.Alpha(0.14)))
				} else if legacyHovered(btn) {
					// TODO(mygo 1.0): .Background is an attribute now: put style.Background(…) in the element's Style, given a signal or a function of the state
					btn.Style(style.Background(style.Palette.SurfaceHover))
				}
				btn.Children(func() {
					if run.pinned {
						ui.Icon(iconPin).Style(style.FontSize(12), style.TextColor(style.Palette.Accent))
					}
					if state == locales.ResultStateNotRun() || state == locales.ResultStateRunning() {
						ui.Text(label+" · "+state).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
						return
					}
					txt := ui.Text(label).Style(style.FontSize(12))
					switch {
					case active:
						// TODO(mygo 1.0): .TextColor is an attribute now: put style.TextColor(…) in the element's Style, given a signal or a function of the state
						// TODO(mygo 1.0): .Bold is an attribute now: put style.FontWeight(style.Bold) in the element's Style, given a signal or a function of the state
						txt.Style(style.FontWeight(style.Bold)).Style(style.TextColor(style.Palette.Accent))
					case rt.Err() != "":
						// TODO(mygo 1.0): .TextColor is an attribute now: put style.TextColor(…) in the element's Style, given a signal or a function of the state
						txt.Style(style.TextColor(style.Palette.Danger))
					default:
						// TODO(mygo 1.0): .TextColor is an attribute now: put style.TextColor(…) in the element's Style, given a signal or a function of the state
						txt.Style(style.TextColor(style.Palette.TextMuted))
					}
					// 结束时用状态点代替文案：绿=成功，红=失败。
					switch state {
					case locales.ResultStateFailed():
						dot := ui.Text("●").Style(style.FontSize(10), style.TextColor(style.Palette.Danger))
						if err := rt.Err(); err != "" {
							dot.Tooltip(err)
						}
					default:
						ui.Text("●").Style(style.FontSize(10), style.TextColor(style.Palette.Success))
					}
				})
				// TODO(mygo 1.0): this handler changes a.tabs.ActiveStmt, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				btn.OnClick(func() {
					a.tabs.ActiveStmt = i
					a.refreshStmtMarks()
				})
			}
		})
	})
}

// dataCols 返回结果数据列的下标（0..n-1）。
func dataCols(r *engine.QueryResult) []int {
	out := make([]int, len(r.Columns))
	for i := range out {
		out[i] = i
	}
	return out
}

// rowTable 返回「复制本行 → INSERT」用的表名：从最近执行语句里取唯一的关系名。
func (a *root) rowTable() (string, bool) {
	rels := sql.Relations(a.gridSQL())
	seen := map[string]string{}
	for _, r := range rels {
		if r.Table != "" {
			seen[strings.ToLower(r.Table)] = r.Table
		}
	}
	if len(seen) != 1 {
		return "", false
	}
	for _, name := range seen {
		return name, true
	}
	return "", false
}

// connKind 返回当前连接的种类（决定引用符），无连接按 sqlite。
func (a *root) connKind() string {
	if k := a.connKindOf(a.activeConnID()); k != "" {
		return k
	}
	return "sqlite"
}

// openCellViewer 打开单元格完整内容弹窗：合法 JSON 对象/数组渲染成可折叠树，
// 其它内容按原文本显示。
func (a *root) openCellViewer(r *engine.QueryResult, row, col int) {
	if r == nil || row < 0 || row >= len(r.Rows) || col < 0 || col >= len(r.Columns) {
		return
	}
	v := r.Rows[row][col]
	if pending, ok := a.editSet().Cells[app.CellKey{Row: row, Col: col}]; ok {
		v = pending
	}
	text, isJSON := formatCellText(cellStringFor(a.gridKind(), r, col, v))
	a.cellView.Title = r.Columns[col]
	if isJSON {
		a.cellView.Title += "（JSON）"
	}
	a.cellView.Text = text
	a.fitCellModal(text, isJSON)
	a.cellView.TimeZone = ""
	if hint, ok := app.TimeZoneHint(a.gridKind(), resultColumnType(r, col), v); ok {
		a.cellView.TimeZone = locales.CellViewerTimeZone(hint)
	}
	a.cellView.JSONOK = false
	a.cellView.JSONRoot, a.cellView.JSONRows = nil, nil
	a.cellView.JSONExpanded, a.cellView.JSONTruncated = nil, false
	// TODO(mygo 1.0): legacyListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
	a.cellView.JSONList = legacyListState{}
	a.cellView.FindOpen = false
	a.cellView.FindQuery, a.cellView.FindLast = "", ""
	a.cellView.FindHits, a.cellView.FindCur = nil, 0
	// 避免对超大文本做树解析（解析与节点量都随大小爆炸），超出就退回纯文本。
	if isJSON && len(a.cellView.Text) <= 1<<20 {
		if root, truncated, err := buildJSONTree([]byte(a.cellView.Text)); err == nil &&
			(root.kind == "object" || root.kind == "array") {
			a.applyCellJSON(root, truncated)
			a.cellView.JSONOK = true
		}
	}
	a.cellView.Open = true
	a.bumpResult()
}

// humanBytes 把字节数缩成 KB/MB，结果区的进度提示用。
func humanBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// 单元格查看/编辑弹窗的默认、最小与期望最大尺寸；窗口再小时由 Modal 的
// MaxWidth/MaxHeight 兜底，fitCellModal 负责按内容给出初始值。
const (
	cellModalDefaultW = 880
	cellModalDefaultH = 660
	cellModalMinW     = 520
	cellModalMinH     = 360
	cellModalMaxW     = 1280
	cellModalMaxH     = 900
)

// cellModalSize 返回查看/编辑弹窗当前尺寸；首次使用时补默认值。
func (a *root) cellModalSize() (float32, float32) {
	if a.cellView.ModalW <= 0 {
		a.cellView.ModalW = cellModalDefaultW
	}
	if a.cellView.ModalH <= 0 {
		a.cellView.ModalH = cellModalDefaultH
	}
	return a.cellView.ModalW, a.cellView.ModalH
}

// fitCellModal 按内容给查看/编辑弹窗一个合适的初始尺寸：短文本用最小窗口，
// 大段文本/复杂 JSON 按显示宽度与行数放大，最多到期望上限；用户仍可拖拽调整。
func (a *root) fitCellModal(text string, isJSON bool) {
	const (
		charW      = 7.5 // 半角字符在 12px 等宽字体下的估算宽度
		lineH      = 20  // 一行文本的高度
		chromeW    = 120 // 弹窗左右留白、滚动条与工具条
		chromeH    = 120 // 标题栏、上下留白与底部按钮
		tabColumns = 4
	)
	minW, minH := float32(cellModalMinW), float32(cellModalMinH)
	if isJSON {
		minW, minH = 600, 420
	}
	lines := strings.Split(text, "\n")
	maxUnits, totalLines := 0, 0
	for _, line := range lines {
		units := 0
		for _, r := range line {
			if r == '\t' {
				units += tabColumns - units%tabColumns
				continue
			}
			units += runeWidth(r)
		}
		if units > maxUnits {
			maxUnits = units
		}
		totalLines++
	}
	if totalLines == 0 {
		a.cellView.ModalW, a.cellView.ModalH = minW, minH
		return
	}
	w := min(max(float32(maxUnits)*charW+chromeW, minW), cellModalMaxW)
	perLine := max(int((w-chromeW/2)/charW), 8)
	wrapped := 0
	for _, line := range lines {
		units := 0
		for _, r := range line {
			if r == '\t' {
				units += tabColumns - units%tabColumns
				continue
			}
			units += runeWidth(r)
		}
		wrapped += max((units+perLine-1)/perLine, 1)
	}
	h := min(max(float32(wrapped)*lineH+chromeH, minH), cellModalMaxH)
	a.cellView.ModalW, a.cellView.ModalH = w, h
}

// cellModalGrip 是弹窗右下角的拖拽调整大小手柄。面板在窗口里居中，
// 所以右下角要跟住指针，宽高按两倍增量变化。
func (a *root) cellModalGrip() {
	c := ui.Current()
	a.cellModalSize()
	grip := ui.Box().Style(style.Position(style.Absolute), style.Right(2), style.Bottom(2), style.Width(18), style.Height(18), style.Cursor(style.CursorResizeNWSE)).
		Label(locales.CellViewerResize()).Tooltip(locales.CellViewerResizeTip())
	col := style.Palette.TextMuted
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	if legacyHovered(grip) || legacyPressed(grip) {
		col = style.Palette.Accent
	}
	grip.Draw(func(p *ui.Painter, r ui.Rect) {
		var path ui.Path
		path.MoveTo(r.X+r.W-4, r.Y+r.H-11).LineTo(r.X+r.W-11, r.Y+r.H-4)
		path.MoveTo(r.X+r.W-4, r.Y+r.H-6).LineTo(r.X+r.W-6, r.Y+r.H-4)
		p.StrokePath(&path, 1.5, col)
	})
	var dragging bool
	var lastX, lastY float32
	grip.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			dragging, lastX, lastY = true, ev.X, ev.Y
		case ui.PointerMove:
			if !dragging {
				return
			}
			dx, dy := ev.X-lastX, ev.Y-lastY
			lastX, lastY = ev.X, ev.Y
			sz := ui.Untrack(func() ui.Size { return c.Size().Get() })
			a.cellView.ModalW = min(max(a.cellView.ModalW+2*dx, cellModalMinW), sz.Width-40)
			a.cellView.ModalH = min(max(a.cellView.ModalH+2*dy, cellModalMinH), sz.Height-40)
			a.bumpResult()
		case ui.PointerRelease:
			dragging = false
		}
	})
}

// viewerToolbar 是单元格查看器的标题栏：标题在左，JSON 折叠控制与复制/关闭在右。
func (a *root) viewerToolbar() {
	c := ui.Current()
	ui.Row().Style(style.Align(style.Center), style.Gap(4)).Children(func() {
		ui.Text(a.cellView.Title).Style(style.FontWeight(style.Bold), style.SingleLine(true))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.cellView.TimeZone != "" {
			ui.Text(a.cellView.TimeZone).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.cellView.JSONOK && a.cellView.JSONTruncated {
			ui.Text(locales.JsonTooManyNodes(maxJSONTreeRows)).
				Style(style.FontSize(11), style.TextColor(style.Palette.Warning), style.SingleLine(true))
		}
		ui.Spacer()
		if a.cellView.JSONOK {
			// TODO(mygo 1.0): this handler changes a.cellView.FindOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			iconButtonPlain(iconSearch, locales.CellViewerFind(), style.Transparent).OnClick(func() {
				a.cellView.FindOpen = !a.cellView.FindOpen
				if a.cellView.FindOpen {
					a.refreshCellFind()
				}
			})
			iconButtonPlain(iconCollapseAll, locales.JsonCollapseAll(), style.Transparent).OnClick(func() {
				a.expandAllJSON(false)
			})
			iconButtonPlain(iconExpandAll, locales.JsonExpandAll(), style.Transparent).OnClick(func() {
				a.expandAllJSON(true)
			})
		} else {
			label := locales.JsonWrapOn()
			col := style.Palette.Accent
			if !a.cellView.Wrap {
				label, col = locales.JsonWrapOff(), style.Transparent
			}
			// TODO(mygo 1.0): this handler changes a.cellView.Wrap, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			iconButtonPlain(iconWrapText, label, col).OnClick(func() {
				a.cellView.Wrap = !a.cellView.Wrap
			})
		}
		iconButtonPlain(iconCopy, locales.JsonCopyRaw(), style.Transparent).Tooltip(locales.JsonCopyRawTip()).OnClick(func() {
			c.WriteClipboard(a.cellView.Text)
		})
		// TODO(mygo 1.0): this handler changes a.cellView.Open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		iconButtonPlain(iconClose, locales.CommonClose(), style.Transparent).OnClick(func() {
			a.cellView.Open = false
		})
	})
}

// cellViewer 渲染长文本查看弹窗；JSON 时画可展开/折叠的树。
func (a *root) cellViewer() {
	c := ui.Current()
	if !a.cellView.Open {
		return
	}
	w, h := a.cellModalSize()
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	if sz := ui.Untrack(func() ui.Size { return c.Size().Get() }); sz.Width > 0 && sz.Height > 0 {
		cw, ch := sz.Width, sz.Height
		t := c.Theme()
		w = min(w, cw-t.Space(10))
		h = min(h, ch-t.Space(10))
		a.cellView.ModalW, a.cellView.ModalH = w, h
	}
	// TODO(mygo 1.0): legacyModal takes a signal in 1.0, not a pointer: keep a.cellView.Open in a *ui.Signal and pass it
	// TODO(mygo 1.0): .Width(w) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, style.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Height(h) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, style.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): legacyModal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	legacyModal(&a.cellView.Open, func() {
		ui.Shortcut(ui.Ctrl, ui.KeyF, func() {
			if a.cellView.JSONOK {
				a.cellView.FindOpen = true
				a.refreshCellFind()
				a.bumpResult()
			}
		})
		a.viewerToolbar()
		if a.cellView.JSONOK && a.cellView.FindOpen {
			a.cellViewFindBar()
		}
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case a.cellView.JSONOK:
			a.jsonRowsView()
		case a.cellView.Wrap:
			// 纵向滚动容器里再套一层 FillWidth，文本才会拿到视口宽度并折行。
			ui.ScrollView().Style(style.Grow(1)).Children(func() {
				ui.Column().Style(style.Width(style.Fill)).Children(func() {
					a.withResultFont(ui.Text(a.cellView.Text).Style(style.Font("monospace"), style.FontSize(12)))
				})
			})
		default:
			// 不折行：整行保留自然宽度，交给横向滚动查看。
			ui.ScrollView().Style(style.Overflow(style.ScrollBoth), style.Grow(1)).Children(func() {
				a.withResultFont(ui.Text(a.cellView.Text).Style(style.Font("monospace"), style.FontSize(12), style.NoWrap(true)))
			})
		}
		a.cellModalGrip()
	}).Style(style.Width(w), style.Height(h))
	// TODO(mygo 1.0): an element's shortcuts are .OnShortcut(mods, key, fn) in 1.0, or .OnKey(func(ev ui.KeyEvent) bool { … }) returning whether it took the key; window-wide, ui.Shortcut(mods, key, fn)

}

const (
	gridConsole = iota
	gridViewer
)

// resultActions 渲染结果区/表视图的那组操作按钮。语义上仍是 toolbar（读屏认、
// 键盘左右移动），但不用 ui.Toolbar：它总会附带一个溢出菜单按钮，结果区没有
// 需要它回收的控件，那个按钮只会是个点开没内容的空壳。
func (a *root) resultActions(fn func()) {
	c := ui.Current()
	// TODO(mygo 1.0): .Gap(c.Theme().Space(0.5)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, style.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(style.Gap(c.Theme().Space(0.5)), style.Align(style.Center), style.NoShrink(true)).
		FocusGroup(ui.Horizontal).Role(ui.RoleToolbar).Label(locales.ResultActions()).
		Children(fn)
}

func (a *root) gridControls(r *engine.QueryResult, mode int) {
	c := ui.Current()
	locked := a.isRefreshing(a.gridRuntime())
	kind := a.gridKind()

	// 顶部操作条：刷新/取更多/钉住/编辑。按钮悬停前没有面孔。
	if mode == gridConsole {
		ui.Row().Style(style.Gap(6), style.Align(style.Center)).IgnoreInput(locked).Children(func() {
			a.resultActions(func() {
				if sql, ok := a.rerunnableSQL(); ok {
					iconButtonFlat(iconRefresh, locales.ResultRerun(), style.Transparent).
						Disabled(a.anyRunRunning() || a.activeSession() == nil).OnClick(func() {
						a.rerunQuery(sql)
					})
				}
				a.pageToolbar(r)
				a.editToolbar(r)
			})
			ui.Divider()
			a.pinButton()
			iconButtonPlain(iconDownload, locales.ExportMenu(), style.Transparent).Disabled(a.exportState.Busy).OnClick(func() {
				a.openExportDialog()
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if a.exportState.Busy {
				ui.Spinner()
				label := locales.ExportRunning(strings.ToUpper(a.exportState.Format))
				if a.exportState.Full {
					label = locales.ExportFullRunning(strings.ToUpper(a.exportState.Format))
				}
				if n := a.exportState.Rows.Load(); n > 0 {
					label += locales.ExportWritten(int(n))
				}
				ui.Text(label).Style(style.FontSize(12), style.TextColor(style.Palette.Accent), style.SingleLine(true))
			} else if a.exportState.Status != "" {
				status := ui.Text(a.exportState.Status).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
				if a.exportState.Path != "" {
					status.Tooltip(locales.ExportOpenFolderTip())
					status.OnPointer(func(ev ui.PointerEvent) {
						if ev.Kind != ui.PointerPress {
							return
						}
						now := c.Now()
						if !a.exportState.LastClick.IsZero() && now.Sub(a.exportState.LastClick) < 500*time.Millisecond {
							a.exportState.LastClick = time.Time{}
							a.openExportFolder()
							return
						}
						a.exportState.LastClick = now
					})
				}
				// TODO(mygo 1.0): this handler changes a.exportState.Status, a.exportState.Path, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				iconButtonPlain(iconClose, locales.ExportClearTip(), style.Transparent).OnClick(func() {
					a.exportState.Status = ""
					a.exportState.Path = ""
				})
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if a.edit.Status != "" {
				ui.Text(a.edit.Status).Style(style.FontSize(12), style.TextColor(style.Palette.Success), style.SingleLine(true))
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if n := len(a.grid.view.filters); n > 0 {
				ui.Text(locales.FilterColumns(n)).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			}
			ui.Spacer()
			a.resultDockButtons()
		})
	}

	a.grid.state.HeaderMenu = nil
	if mode == gridConsole {
		a.grid.state.HeaderMenu = func(m *ui.Menu, col int) {
			if col <= 0 {
				return
			}
			idx := col - 1
			// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
			if idx < len(r.Columns) {
				m.Item(locales.CopyColumnName()).OnClick(func() { c.WriteClipboard(r.Columns[idx]) })
			}
			m.Item(locales.SortAsc()).OnClick(func() {
				a.grid.view.sortBy(r, idx, false)
			})
			m.Item(locales.SortDesc()).OnClick(func() {
				a.grid.view.sortBy(r, idx, true)
			})
			m.Item(locales.SortClear()).OnClick(func() {
				a.grid.view.sortBy(r, -1, false)
			})
			// TODO(mygo 1.0): this handler changes a.grid.filterOpen, a.grid.filterCol, a.grid.filterText, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			m.Item(locales.FilterMenu()).OnClick(func() {
				a.grid.filterOpen, a.grid.filterCol, a.grid.filterText = true, idx, a.grid.view.filters[idx]
			})
			if _, has := a.grid.view.filters[idx]; has {
				m.Item(locales.FilterClearColumn()).OnClick(func() {
					a.grid.view.clearFilter(idx)
				})
			}
		}
	}

	a.grid.state.Selection = &a.grid.sel
	a.grid.state.CellSelect = true
	a.grid.state.Selected = &a.grid.row
	a.grid.state.CellsStyle = ui.CellsStyle{
		Cell:     style.Palette.Accent,
		CellText: style.Palette.AccentText,
		Row:      style.Palette.Accent.Alpha(0.12),
		Stripe:   style.Palette.Text.Alpha(0.035),
	}
	a.grid.state.CellMenu = func(m *ui.Menu, row, col int) {
		// resultRow 与 Table 一致，存「显示顺序」；取数据时再映射到结果行。
		displayRow := row
		a.grid.row = displayRow
		dataRows := len(a.grid.view.apply(r))
		dataCol := col - 1 // 第 0 列是行号
		if displayRow >= dataRows {
			insIdx := displayRow - dataRows
			if a.grid.plan != nil && dataCol >= 0 && dataCol < len(a.grid.plan.Columns) && dataCol < len(a.grid.plan.Nullable) {
				m.Item(locales.EditCellMenu()).OnClick(func() {
					a.beginEditAt(r, -1-insIdx, dataCol)
				})
				// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
				if a.grid.plan.Nullable[dataCol] {
					m.Item(locales.SetNull()).OnClick(func() { a.setCellEdit(-1-insIdx, dataCol, nil) })
				}
				// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
				if _, ok := a.editSet().Inserts[insIdx][dataCol]; ok {
					m.Item(locales.RestoreCell()).OnClick(func() { a.editSet().ClearInsertCell(insIdx, dataCol) })
				}
			}
			m.Item(locales.DeleteInsertedRow()).OnClick(func() {
				a.removeInsertRow(r, insIdx)
			})
			return
		}
		row = a.displayToResult(r, displayRow)
		if row < 0 {
			return
		}
		a.menuShortcut(m.Item(locales.MenuCopy()), "copyCell").OnClick(func() { a.copyCurrentCell(r) })
		a.menuShortcut(m.Item(locales.MenuPaste()), "pasteCells").OnClick(func() { a.pasteCells(r) })
		m.Separator()
		if dataCol >= 0 && dataCol < len(r.Columns) {
			m.Item(locales.CopyCell()).OnClick(func() {
				c.WriteClipboard(cellStringFor(kind, r, dataCol, r.Rows[row][dataCol]))
			})
		}
		m.Item(locales.CopyRow()).OnClick(func() {
			c.WriteClipboard(rowsTSVFor(kind, r, []int{row}, dataCols(r), false))
		})
		m.Item(locales.CopyRowInsert()).OnClick(func() {
			if table, ok := a.rowTable(); ok {
				c.WriteClipboard(insertSQLFor(kind, table, r.Columns, r.ColumnTypes, r.Rows[row]))
			}
		})
		if rows, cols, multi := a.resultSelection(r); multi {
			m.Submenu(locales.CopySelection(), func(sm *ui.Menu) {
				sm.Item(locales.CopySelectionTSV()).OnClick(func() {
					c.WriteClipboard(rowsTSVFor(kind, r, rows, cols, false))
				})
				sm.Item(locales.CopySelectionTSVHeader()).OnClick(func() {
					c.WriteClipboard(rowsTSVFor(kind, r, rows, cols, true))
				})
				sm.Item(locales.CopySelectionCSV()).OnClick(func() {
					c.WriteClipboard(blockCSV(kind, r, rows, cols, false))
				})
			})
			// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
			if mode == gridConsole {
				m.Item(locales.ExportSelection()).OnClick(func() { a.openExportSelectionDialog(rows, cols) })
			}
		}
		// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
		if dataCol >= 0 {
			m.Item(locales.ViewFullContent()).OnClick(func() { a.openCellViewer(r, row, dataCol) })
		}
		if a.grid.plan != nil && dataCol >= 0 {
			m.Item(locales.EditCellMenu()).Disabled(!a.grid.plan.Editable[dataCol]).OnClick(func() {
				a.edit.CellRow, a.edit.CellCol = row, dataCol
				a.edit.CellText = editTextFor(kind, r, dataCol, a.editCellValue(row, dataCol))
				a.edit.CellOpen = true
			})
			// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
			if a.grid.plan.Editable[dataCol] {
				m.Item(locales.SetNull()).OnClick(func() { a.setCellEdit(row, dataCol, nil) })
			}
			if _, has := a.editSet().Cells[app.CellKey{Row: row, Col: dataCol}]; has {
				m.Item(locales.RestoreCell()).OnClick(func() {
					a.editSet().ClearCell(row, dataCol)
				})
			}
		}
		if a.grid.plan != nil {
			// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
			if a.editSet().Deletes[row] {
				m.Item(locales.RestoreRow()).OnClick(func() {
					a.clearRowEdit(row)
				})
			} else {
				m.Item(locales.DeleteRow()).OnClick(func() { a.deleteRow(row) })
			}
		}
	}
}

// resetGridSelection 在换成新结果时清掉筛选/选择，并把列光标放回第一列。
func (a *root) resetGridSelection(r *engine.QueryResult) {
	if a.grid.last == r {
		return
	}
	a.grid.last = r
	a.grid.view.clear()
	a.grid.sel.Clear()
	a.stopInlineEdit()
	a.grid.state.Cells = ui.ColumnRange{}
	a.grid.cells.Set(ui.ColumnRange{})
	if len(r.Columns) > 0 {
		a.grid.state.Cells = ui.ColumnRange{Cursor: r.Columns[0], Anchor: r.Columns[0]}
		a.grid.cells.Set(a.grid.state.Cells)
	}
}

// gridTable 立即构造一块表格（表视图数据页用；控制台走持久表格）。
func (a *root) gridTable(r *engine.QueryResult, mode int) {
	a.resetGridSelection(r)
	a.gridControls(r, mode)
	displayRows := a.grid.view.apply(r)
	editSet := a.editSet()
	totalRows := len(displayRows) + len(editSet.Inserts)
	widths := a.columnWidths(r)
	cols := make([]ui.TableColumn, 0, len(r.Columns)+1)
	cols = append(cols, ui.TableColumn{Title: "#", ID: "#", Width: rowHeaderWidth, Fixed: true, Align: style.End})
	for i, name := range r.Columns {
		cols = append(cols, ui.TableColumn{Title: name, ID: name, Width: widths[i], MinWidth: minColumnWidth})
	}
	locked := a.isRefreshing(a.gridRuntime())
	c := ui.Current()
	accentText := c.Theme().AccentText
	accent := c.Theme().Accent
	kind := a.gridKind()
	a.grid.ensure()
	savedX := a.grid.hscroll.X()
	items := make([]gridRow, totalRows)
	for i := range items {
		items[i] = gridRow{Pos: i, Gen: 1}
	}
	tbl := ui.Table(items, func(row gridRow) int { return row.Pos }, cols, func(row gridRow, col int) {
		pos := row.Pos
		// 新增行渲染在数据行之后。
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if pos >= len(displayRows) {
			insIdx := pos - len(displayRows)
			if insIdx >= len(editSet.Inserts) {
				return
			}
			if col == 0 {
				ui.Text("+").Style(style.TextColor(style.Palette.Success))
				return
			}
			if a.edit.InlineOn && a.edit.InlineRow == -1-insIdx && a.edit.InlineCol == col-1 {
				a.inlineCellEditor()
				return
			}
			v, ok := editSet.Inserts[insIdx][col-1]
			if !ok {
				ui.Text("").Style(style.SingleLine(true))
				return
			}
			ui.Text(cellTextDisplay(v)).Style(style.SingleLine(true), style.TextColor(style.Palette.Success))
			return
		}
		ri := displayRows[pos]
		if col == 0 {
			label := strconv.Itoa(ri + 1)
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if editSet.Deletes[ri] {
				ui.Text("−" + label).Style(style.TextColor(style.Palette.Danger))
				return
			}
			ui.Text(label).Style(style.TextColor(style.Palette.TextMuted))
			return
		}
		if col-1 >= len(r.Rows[ri]) {
			return
		}
		if a.edit.InlineOn && a.edit.InlineRow == ri && a.edit.InlineCol == col-1 {
			a.inlineCellEditor()
			return
		}
		v := r.Rows[ri][col-1]
		if pending, ok := editSet.Cells[app.CellKey{Row: ri, Col: col - 1}]; ok {
			v = pending
		}
		txt := a.withResultFont(ui.Text(cellTextFor(kind, r, col-1, v)).Style(style.SingleLine(true)))
		if editSet.Deletes[ri] {
			// TODO(mygo 1.0): .TextColor is an attribute now: put style.TextColor(…) in the element's Style, given a signal or a function of the state
			txt.Style(style.TextColor(style.Palette.TextMuted))
			return
		}
		if _, dirty := editSet.Cells[app.CellKey{Row: ri, Col: col - 1}]; dirty {
			if a.grid.cellSelected(pos, col, cols[col].ID) && a.grid.emphasized() {
				// TODO(mygo 1.0): .Bold is an attribute now: put style.FontWeight(style.Bold) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .TextColor is an attribute now: put style.TextColor(…) in the element's Style, given a signal or a function of the state
				txt.Style(style.TextColor(accentText)).Style(style.FontWeight(style.Bold))
			} else {
				// TODO(mygo 1.0): .Bold is an attribute now: put style.FontWeight(style.Bold) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .TextColor is an attribute now: put style.TextColor(…) in the element's Style, given a signal or a function of the state
				txt.Style(style.TextColor(accent)).Style(style.FontWeight(style.Bold))
			}
		}
	})
	tbl.CellsStyle(a.grid.state.CellsStyle).
		SelectMany(a.grid.chosen).CellSelect(a.grid.cells).Columns(a.grid.layout).
		OnActivate(func(row gridRow) {
			col := -1
			if id := a.grid.cells.Peek().Cursor; id != "" && id != "#" {
				for j, name := range r.Columns {
					if name == id {
						col = j
						break
					}
				}
			}
			if col < 0 {
				col = a.cursorDataCol(r)
			}
			if col < 0 || a.grid.plan == nil || col >= len(a.grid.plan.Editable) || !a.grid.plan.Editable[col] {
				for j, ok := range a.grid.plan.Editable {
					if ok {
						col = j
						break
					}
				}
			}
			if col < 0 {
				col = 0
			}
			if a.mouseActionFor(a.resultClickMods) == mouseCellPreview {
				a.openCellViewer(r, row.Pos, col)
				return
			}
			a.beginEditAt(r, row.Pos, col)
		})
	if a.grid.state.HeaderMenu != nil {
		header := a.grid.state.HeaderMenu
		tbl.HeaderMenu(func(m *ui.Menu, col int) { header(m, col) })
	}
	if a.grid.state.CellMenu != nil {
		menu := a.grid.state.CellMenu
		tbl.CellMenu(func(m *ui.Menu, row gridRow, col int) { menu(m, row.Pos, col) })
	}
	tbl.Element.TrackScroll(a.grid.hscroll)
	if savedX > 0 {
		a.grid.hscroll.ScrollTo(savedX, 0)
	}
	a.grid.table = tbl
	a.grid.state.scrollTo = func(row int, align style.Alignment) { tbl.Rows.ScrollTo(row, align) }
	ui.Effect(func() {
		keys := a.grid.chosen.Keys()
		a.grid.sel.keys = map[int]bool{}
		for _, k := range keys {
			a.grid.sel.keys[k] = true
		}
		if len(keys) == 1 {
			a.grid.row = keys[0]
		}
	})
	ui.Effect(func() { a.grid.state.Cells = a.grid.cells.Get() })
	a.withResultFont(tbl.Element).Style(style.Grow(1)).IgnoreInput(locked)

}

// buildResultTable 构造控制台的持久结果表格（只建一次，之后只换 items）。
func (a *root) buildResultTable() {
	c := ui.Current()
	d := &a.grid.data
	r := d.result
	if r == nil {
		return
	}
	editSet := a.editSet()
	kind := a.gridKind()
	tbl := ui.Table(a.grid.items, func(row gridRow) int { return row.Pos }, d.cols, func(row gridRow, col int) {
		displayRows := d.rows
		if row.Pos >= len(displayRows) {
			insIdx := row.Pos - len(displayRows)
			if insIdx >= len(editSet.Inserts) {
				return
			}
			if col == 0 {
				ui.Text("+").Style(style.TextColor(style.Palette.Success))
				return
			}
			if a.edit.InlineOn && a.edit.InlineRow == -1-insIdx && a.edit.InlineCol == col-1 {
				a.inlineCellEditor()
				return
			}
			v, ok := editSet.Inserts[insIdx][col-1]
			if !ok {
				ui.Text("").Style(style.SingleLine(true))
				return
			}
			ui.Text(cellTextDisplay(v)).Style(style.SingleLine(true), style.TextColor(style.Palette.Success))
			return
		}
		ri := displayRows[row.Pos]
		if col == 0 {
			label := strconv.Itoa(ri + 1)
			if editSet.Deletes[ri] {
				ui.Text("−" + label).Style(style.TextColor(style.Palette.Danger))
				return
			}
			ui.Text(label).Style(style.TextColor(style.Palette.TextMuted))
			return
		}
		if col-1 >= len(d.result.Rows[ri]) {
			return
		}
		if a.edit.InlineOn && a.edit.InlineRow == ri && a.edit.InlineCol == col-1 {
			a.inlineCellEditor()
			return
		}
		v := d.result.Rows[ri][col-1]
		if pending, ok := editSet.Cells[app.CellKey{Row: ri, Col: col - 1}]; ok {
			v = pending
		}
		txt := a.withResultFont(ui.Text(cellTextFor(kind, d.result, col-1, v)).Style(style.SingleLine(true)))
		if editSet.Deletes[ri] {
			txt.Style(style.TextColor(style.Palette.TextMuted))
			return
		}
		if _, dirty := editSet.Cells[app.CellKey{Row: ri, Col: col - 1}]; dirty {
			if a.grid.cellSelected(row.Pos, col, d.cols[col].ID) && a.grid.emphasized() {
				txt.Style(style.TextColor(c.Theme().AccentText)).Style(style.FontWeight(style.Bold))
			} else {
				txt.Style(style.TextColor(c.Theme().Accent)).Style(style.FontWeight(style.Bold))
			}
		}
	})
	tbl.CellsStyle(a.grid.state.CellsStyle).
		SelectMany(a.grid.chosen).CellSelect(a.grid.cells).Columns(a.grid.layout).
		OnActivate(func(row gridRow) {
			col := -1
			if id := a.grid.cells.Peek().Cursor; id != "" && id != "#" {
				for j, name := range d.result.Columns {
					if name == id {
						col = j
						break
					}
				}
			}
			if col < 0 {
				col = a.cursorDataCol(d.result)
			}
			if col < 0 || a.grid.plan == nil || col >= len(a.grid.plan.Editable) || !a.grid.plan.Editable[col] {
				for j, ok := range a.grid.plan.Editable {
					if ok {
						col = j
						break
					}
				}
			}
			if col < 0 {
				col = 0
			}
			if a.mouseActionFor(a.resultClickMods) == mouseCellPreview {
				a.openCellViewer(d.result, row.Pos, col)
				return
			}
			a.beginEditAt(d.result, row.Pos, col)
		})
	tbl.HeaderMenu(func(m *ui.Menu, col int) {
		if header := a.grid.state.HeaderMenu; header != nil {
			header(m, col)
		}
	})
	tbl.CellMenu(func(m *ui.Menu, row gridRow, col int) {
		if menu := a.grid.state.CellMenu; menu != nil {
			menu(m, row.Pos, col)
		}
	})
	tbl.Element.TrackScroll(a.grid.hscroll)
	a.grid.table = tbl
	a.grid.state.scrollTo = func(row int, align style.Alignment) { tbl.Rows.ScrollTo(row, align) }
	ui.Effect(func() {
		keys := a.grid.chosen.Keys()
		a.grid.sel.keys = map[int]bool{}
		for _, k := range keys {
			a.grid.sel.keys[k] = true
		}
		if len(keys) == 1 {
			a.grid.row = keys[0]
		}
	})
	ui.Effect(func() { a.grid.state.Cells = a.grid.cells.Get() })
	a.withResultFont(tbl.Element).Style(style.Grow(1)).IgnoreInput(d.locked).Hidden(a.grid.hidden)
}

// pinButton 显示钉住按钮：当前结果已钉住时图标上强调色，再点一次取消。
func (a *root) pinButton() {
	pinned := len(a.tabs.StmtRuns) > 0 && a.tabs.ActiveStmt < len(a.tabs.StmtRuns) && a.tabs.StmtRuns[a.tabs.ActiveStmt].pinned
	label := locales.PinResult()
	col := style.Transparent
	if pinned {
		label = locales.UnpinResult()
		col = style.Palette.Accent
	}
	iconButtonPlain(iconPin, label, col).OnClick(func() {
		a.togglePin()
	})
}

func cellText(v any) string {
	switch t := v.(type) {
	case nil:
		return "NULL"
	case []byte:
		// []byte 既可能是 MySQL 的 TEXT/VARCHAR（应渲染文本），也可能是真正的二进制
		// （BLOB）。合法 UTF-8 且无 NUL 时按文本渲染，否则给字节数摘要。
		if isTextBytes(t) {
			return string(t)
		}
		return fmt.Sprintf("[%d bytes]", len(t))
	case string:
		return t
	case time.Time:
		if text, ok := app.TimeTextFor("", "", t); ok {
			return text
		}
		return fmt.Sprint(t)
	default:
		return fmt.Sprint(t)
	}
}

// isTextBytes 判断字节串是否可以当文本显示：合法 UTF-8，且不含 NUL 等控制字符
// （制表/换行除外，它们由表格单行渲染处理）。
func isTextBytes(b []byte) bool {
	if len(b) == 0 {
		return true
	}
	if !utf8.Valid(b) {
		return false
	}
	for _, r := range string(b) {
		if r == 0 {
			return false
		}
		if r < 0x20 && r != '\t' && r != '\n' && r != '\r' {
			return false
		}
	}
	return true
}

func cutRunes(s string, n int) string {
	i := 0
	for k := 0; k < n; k++ {
		if i >= len(s) {
			return s
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
	}
	if i >= len(s) {
		return s
	}
	return s[:i] + "…"
}

// columnWidths 返回结果各列的宽度（按值自适应，带缓存：同一结果只量一次）。
// 刷新时沿用刷新前的宽度（列名一致才复用），避免刷新后列横向跳动。
func (a *root) columnWidths(r *engine.QueryResult) []float32 {
	if a.grid.widthsFor == r && len(a.grid.widths) == len(r.Columns) {
		return a.grid.widths
	}
	if a.grid.keepWidths && a.grid.widthsFor != nil && slices.Equal(a.grid.widthsCols, r.Columns) {
		a.grid.keepWidths = false
		a.grid.widthsFor = r
		return a.grid.widths
	}
	a.grid.keepWidths = false
	a.grid.widthsFor = r
	a.grid.widthsCols = append(a.grid.widthsCols[:0], r.Columns...)
	a.grid.widths = resultWidths(r)
	return a.grid.widths
}

// resultWidths 按表头与每一行渲染后的文本量出各列宽度。
func resultWidths(r *engine.QueryResult) []float32 {
	out := make([]float32, len(r.Columns))
	for i := range r.Columns {
		units := displayWidth(r.Columns[i])
		for _, row := range r.Rows {
			if i >= len(row) {
				continue
			}
			if u := displayWidth(cutRunes(cellTextDisplay(row[i]), 128)); u > units {
				units = u
			}
		}
		w := float32(units*charWidth + cellPad)
		out[i] = min(max(w, minColumnWidth), maxColumnWidth)
	}
	return out
}

// displayWidth 估算字符串的显示宽度：半角 1 个单位，中日韩/全角 2 个单位。
func displayWidth(s string) int {
	n := 0
	for _, r := range s {
		n += runeWidth(r)
	}
	return n
}

func runeWidth(r rune) int {
	switch {
	case r == 0 || r == '\n' || r == '\r' || r == '\t':
		return 0
	case r < 0x20 || (r >= 0x7f && r < 0xa0):
		return 0
	case r >= 0x1100 && (r <= 0x115f || // Hangul Jamo
		(r >= 0x2e80 && r <= 0xa4cf && r != 0x303f) || // CJK 部首/假名/汉字
		(r >= 0xac00 && r <= 0xd7a3) || // Hangul 音节
		(r >= 0xf900 && r <= 0xfaff) || // CJK 兼容汉字
		(r >= 0xfe30 && r <= 0xfe6f) || // CJK 兼容形式
		(r >= 0xff00 && r <= 0xff60) || // 全角 ASCII
		(r >= 0xffe0 && r <= 0xffe6) ||
		(r >= 0x1f300 && r <= 0x1f9ff) || // emoji
		(r >= 0x20000 && r <= 0x3fffd)): // CJK 扩展
		return 2
	}
	return 1
}

// pageToolbar 渲染分页控件：上一页/下一页、每页行数与统计总行数。
func (a *root) pageToolbar(r *engine.QueryResult) {
	ps := a.tabs.PageStates[a.currentRuntimeID()]
	if ps == nil || r == nil || !r.IsQuery {
		return
	}
	busy := a.pageBusy(ps)
	dirty := a.editSet().Count() > 0
	disabled := busy || dirty
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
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
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if ps.TotalKnown {
		ui.Text(locales.PagingPages(int(pages))).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
	}
	ui.Text(locales.PagingPerPage(ps.Size)).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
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
	sql, ok := app.PageSQL(ps.BaseSQL, target*ps.Size, ps.Size)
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
		if a.hasWindow() {
			win := a.win
			a.safeUpdate(win, apply)
			return
		}
		apply()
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
		if a.hasWindow() {
			win := a.win
			a.safeUpdate(win, apply)
			return
		}
		apply()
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
	if !a.grid.filterOpen {
		return
	}
	// TODO(mygo 1.0): legacyModal takes a signal in 1.0, not a pointer: keep a.grid.filterOpen in a *ui.Signal and pass it
	// TODO(mygo 1.0): legacyModal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	legacyModal(&a.grid.filterOpen, func() {
		title := locales.FilterTitle()
		if r := a.currentRuntime().Result(); r != nil && a.grid.filterCol >= 0 && a.grid.filterCol < len(r.Columns) {
			title = locales.FilterTitleColumn(r.Columns[a.grid.filterCol])
		}
		ui.Text(title).Style(style.FontWeight(style.Bold))
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.grid.filterText in a *ui.Signal and pass it
		ui.TextInput(ptrSignal(&a.grid.filterText)).Placeholder(locales.FilterPlaceholder()).AutoFocus()
		ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
			// TODO(mygo 1.0): this handler changes a.grid.filterOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.CommonCancel()).OnClick(func() {
				a.grid.filterOpen = false
			})
			ui.PrimaryButton(locales.FilterApply()).OnClick(func() {
				a.grid.view.setFilter(a.grid.filterCol, a.grid.filterText)
				a.grid.filterOpen = false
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
	if _, ok := app.PageSQL(sql, 0, size); !ok {
		return
	}
	a.tabs.PageStates[runtimeID] = &pageState{
		Size: size, BaseSQL: sql,
		HasMore: res.HasMore && !res.Truncated,
	}
	a.grid.view.key = ""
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

// exportCloseModal 在导出进行中阻止关窗时给用户选择。
func (a *root) exportCloseModal() {
	if !a.exportState.CloseConfirm {
		return
	}
	// TODO(mygo 1.0): legacyModal takes a signal in 1.0, not a pointer: keep a.exportState.CloseConfirm in a *ui.Signal and pass it
	// TODO(mygo 1.0): legacyModal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	legacyModal(&a.exportState.CloseConfirm, func() {
		ui.Text(locales.ExportExitTitle()).Style(style.FontWeight(style.Bold))
		ui.Text(locales.ExportExitHint()).Style(style.TextColor(style.Palette.TextMuted))
		ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
			// TODO(mygo 1.0): this handler changes a.exportState.CloseConfirm, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.ExportContinue()).OnClick(func() {
				a.exportState.CloseConfirm = false
			})
			// TODO(mygo 1.0): this handler changes a.exportState.Busy, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.ExportExitAnyway()).Style(style.TextColor(style.Palette.Danger)).OnClick(func() {
				a.exportState.CloseConfirm = false
				a.exportState.Busy = false
				if a.hasWindow() {
					a.win.Close()
				}
			})
		})
	})
}

// openExportFolder 用系统文件管理器定位最近导出的文件。
func (a *root) openExportFolder() {
	if a.exportState.Path == "" {
		return
	}
	reveal := app.RevealPath
	if a.revealPath != nil {
		reveal = a.revealPath
	}
	if err := reveal(a.exportState.Path); err != nil {
		a.exportState.Status = locales.ExportOpenFolderFailed(err.Error())
	}
}

// exportDefaultName 是导出保存框的默认文件名：YYYYMMDD-HHMM + 扩展名。
func exportDefaultName(now time.Time, ext string) string {
	return now.Format("20060102-1504") + ext
}

// pickExport 弹保存对话框（goroutine），选定后后台导出。
func (a *root) pickExport(format string, full bool, opt app.ExportOptions) {
	win := a.win
	if win == nil {
		return
	}
	go func() {
		ext := "." + format
		if format == "insert" {
			ext = ".sql"
		}
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent:      win,
			Title:       locales.ExportDialogTitle(),
			DefaultPath: exportDefaultName(time.Now(), ext),
		})
		if err != nil || path == "" {
			return
		}
		a.safeUpdate(win, func() {
			a.exportState.Status = ""
			a.exportState.Path = ""
			a.exportState.Busy = true
			a.exportState.Full = full
			a.exportState.Format = format
			a.exportState.Rows.Store(0)
			a.exportState.CloseConfirm = false
		})
		var progress func(int)
		if full {
			progress = func(n int) {
				a.exportState.Rows.Store(int64(n))
				a.safeUpdate(win, func() {})
			}
		}
		n, err := a.exportToProgress(path, format, full, opt, progress)
		a.safeUpdate(win, func() {
			a.exportState.Busy = false
			a.exportState.CloseConfirm = false
			if err != nil {
				a.exportState.Path = ""
				a.exportState.Status = locales.ExportFailed(err.Error())
				app.LogError("export", "failed", "path", path, "format", format, "err", err.Error())
				return
			}
			a.exportState.Path = path
			a.exportState.Status = locales.ExportDone(n, path)
			app.LogInfo("export", "done", "path", path, "format", format, "rows", n, "full", full)
		})
	}()
}

// pickExportSelection 弹保存对话框导出当前选区（行/列为结果下标）。
func (a *root) pickExportSelection(format string, rows, cols []int, opt app.ExportOptions) {
	win := a.win
	if win == nil {
		return
	}
	go func() {
		ext := "." + format
		if format == "insert" {
			ext = ".sql"
		}
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent:      win,
			Title:       locales.ExportSelectionDialogTitle(),
			DefaultPath: exportDefaultName(time.Now(), ext),
		})
		if err != nil || path == "" {
			return
		}
		a.safeUpdate(win, func() {
			a.exportState.Status = ""
			a.exportState.Path = ""
			a.exportState.Busy = true
			a.exportState.Full = false
			a.exportState.Format = format
			a.exportState.Rows.Store(0)
			a.exportState.CloseConfirm = false
		})
		n, err := a.exportSelectionTo(path, format, rows, cols, opt)
		a.safeUpdate(win, func() {
			a.exportState.Busy = false
			a.exportState.CloseConfirm = false
			if err != nil {
				a.exportState.Path = ""
				a.exportState.Status = locales.ExportFailed(err.Error())
				app.LogError("export", "selection failed", "path", path, "format", format, "err", err.Error())
				return
			}
			a.exportState.Path = path
			a.exportState.Status = locales.ExportSelectionDone(n, path)
			app.LogInfo("export", "selection done", "path", path, "format", format, "rows", n)
		})
	}()
}

// exportSelectionTo 同步导出选区（对话框之外的实现；测试直接调用）。
func (a *root) exportSelectionTo(path, format string, rows, cols []int, opt app.ExportOptions) (int, error) {
	r := a.currentRuntime().Result()
	if r == nil || !r.IsQuery {
		return 0, errors.New(locales.ExportNoResult())
	}
	table := ""
	if t, ok := a.rowTable(); ok {
		table = t
	}
	if format == "insert" && table == "" {
		return 0, errors.New(locales.ExportNoTable())
	}
	names := make([]string, len(cols))
	for i, col := range cols {
		names[i] = r.Columns[col]
	}
	data := make([][]any, len(rows))
	for i, row := range rows {
		rec := make([]any, len(cols))
		for j, col := range cols {
			rec[j] = cellAt(r.Rows[row], col)
		}
		data[i] = rec
	}
	return app.ExportRows(path, format, a.connKind(), table, names, data, opt)
}

// exportTo 同步导出（对话框之外的实现；测试直接调用）。
func (a *root) exportTo(path, format string, full bool, opt app.ExportOptions) (int, error) {
	return a.exportToProgress(path, format, full, opt, nil)
}

// exportToProgress 是 exportTo 的带进度版本；progress 在流式全量导出时按行数回调，
// 用于在界面上显示「正在导出」。非全量导出不回调。
func (a *root) exportToProgress(path, format string, full bool, opt app.ExportOptions, progress func(int)) (int, error) {
	kind := a.connKind()
	table := ""
	if _, ok := app.PageBody(a.tabs.LastExecSQL); ok {
		if t, ok := a.rowTable(); ok {
			table = t
		}
	}
	if format == "insert" && table == "" {
		return 0, errors.New(locales.ExportNoTable())
	}
	if full {
		streamer, ok := a.activeSession().(engine.RowStreamer)
		if !ok {
			return 0, errors.New(locales.ExportNoStream())
		}
		sql := a.tabs.LastExecSQL
		written := 0
		last := time.Now()
		stream := func(onCols func([]string) error, onRow func([]any) error) error {
			return streamer.Stream(context.Background(), sql, onCols, func(row []any) error {
				if err := onRow(row); err != nil {
					return err
				}
				written++
				if progress != nil && (written%500 == 0 || time.Since(last) >= 200*time.Millisecond) {
					last = time.Now()
					progress(written)
				}
				return nil
			})
		}
		n, err := app.ExportStream(path, format, kind, table, opt, stream)
		if progress != nil {
			progress(n)
		}
		return n, err
	}
	r := a.currentRuntime().Result()
	if r == nil || !r.IsQuery {
		return 0, errors.New(locales.ExportNoResult())
	}
	rows := make([][]any, len(r.Rows))
	copy(rows, r.Rows)
	return app.ExportRows(path, format, kind, table, r.Columns, rows, opt)
}
