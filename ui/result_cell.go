package ui

import (
	"bytes"
	"encoding/csv"
	"strings"

	"db-g/app"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"db-g/engine"
	"db-g/locales"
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

// gridCellValue 返回复制用的单元格值：有未提交的编辑时取编辑值，否则取原结果。
func (a *root) gridCellValue(r *engine.QueryResult, row, col int) any {
	if pending, ok := a.editSet().Cells[app.CellKey{Row: row, Col: col}]; ok {
		return pending
	}
	return cellAt(r.Rows[row], col)
}

// gridRowsTSV 把选中的结果行与列拼成 TSV，包含未提交的单元格编辑。
func (a *root) gridRowsTSV(kind string, r *engine.QueryResult, rows, cols []int, header bool) string {
	return rowsTSVForValues(kind, r, rows, cols, header, func(row, col int) any {
		return a.gridCellValue(r, row, col)
	})
}

// gridRowValues 返回一行当前值（含未提交编辑），用于「复制本行 → INSERT」。
func (a *root) gridRowValues(r *engine.QueryResult, row int) []any {
	if r == nil || row < 0 || row >= len(r.Rows) {
		return nil
	}
	vals := make([]any, len(r.Rows[row]))
	for col := range vals {
		vals[col] = a.gridCellValue(r, row, col)
	}
	return vals
}

// copyCurrentCell 复制当前选区（多格时按 TSV）或光标所在单元格（Ctrl+C 与「复制」按钮共用）。
// 复制的是单元格当前值：已编辑但未提交的格子取编辑后的值。
func (a *root) copyCurrentCell(r *engine.QueryResult) {
	c := ui.Current()
	kind := a.gridKind()
	if rows, cols, multi := a.resultSelection(r); multi {
		c.WriteClipboard(a.gridRowsTSV(kind, r, rows, cols, false))
		return
	}
	col := a.cursorDataCol(r)
	row := a.displayToResult(r, a.grid.row)
	if r == nil || row < 0 || col < 0 || col >= len(r.Columns) {
		return
	}
	c.WriteClipboard(cellStringFor(kind, r, col, a.gridCellValue(r, row, col)))
}

// resultSelection 返回当前单元格块选中的结果行与数据列下标（都按显示顺序），
// 以及块是否大于 1×1。行号列（#）不算数据列。
func (a *root) resultSelection(r *engine.QueryResult) (rows, cols []int, multi bool) {
	if r == nil {
		return nil, nil, false
	}
	chosen := make(map[int]bool)
	for _, k := range a.grid.chosen.PeekKeys() {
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
	return blockCSVValues(kind, r, rows, cols, header, func(row, col int) any {
		return cellAt(r.Rows[row], col)
	})
}

// blockCSVValues 同 blockCSV，但单元格值由 value 提供（复制待提交的编辑值用）。
func blockCSVValues(kind string, r *engine.QueryResult, rows, cols []int, header bool, value func(row, col int) any) string {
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
			rec[i] = cellStringFor(kind, r, col, value(row, col))
		}
		_ = w.Write(rec)
	}
	w.Flush()
	return strings.TrimSuffix(b.String(), "\n")
}

// gridBlockCSV 把选中的结果行与列写成 CSV，包含未提交的单元格编辑。
func (a *root) gridBlockCSV(kind string, r *engine.QueryResult, rows, cols []int, header bool) string {
	return blockCSVValues(kind, r, rows, cols, header, func(row, col int) any {
		return a.gridCellValue(r, row, col)
	})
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
	tz := ""
	if hint, ok := app.TimeZoneHint(a.gridKind(), resultColumnType(r, col), v); ok {
		tz = locales.CellViewerTimeZone(hint)
	}
	a.showCellViewerFormat(r.Columns[col], cellStringFor(a.gridKind(), r, col, v), tz, keyFormatText)
}

// showCellViewer 弹出完整内容查看器，格式沿用文本（自动识别 JSON 对象/数组）；
// 结果网格与资源记录弹窗用它。
func (a *root) showCellViewer(title, raw, timeZone string) {
	a.showCellViewerFormat(title, raw, timeZone, keyFormatText)
}

// showCellViewerFormat 按指定格式打开查看器：文本（自动识别 JSON）、JSON、XML、二进制或 Markdown。
func (a *root) showCellViewerFormat(title, raw, timeZone, format string) {
	cv := &a.cellView
	cv.BaseTitle = title
	cv.Raw = raw
	cv.TimeZone = timeZone
	cv.Format = normalizeKeyFormat(format)
	if cv.FormatSig == nil {
		cv.FormatSig = ui.NewSignal(cv.Format)
	} else {
		cv.FormatSig.Set(cv.Format)
	}
	a.resetCellView(true)
	a.setDialogFlag(&cv.Open, true)
}

// resetCellView 按当前格式重建查看器内容；拟合尺寸只在打开时做，
// 切换格式时保留用户拖出来的窗口大小。
func (a *root) resetCellView(fit bool) {
	cv := &a.cellView
	text := cv.Raw
	wantJSON := false
	cv.Notice = ""
	switch cv.Format {
	case keyFormatBinary:
		text = keyHexDump([]byte(cv.Raw))
	case keyFormatJSON:
		if pretty, ok := keyPrettyJSON(cv.Raw); ok {
			text, wantJSON = pretty, true
		} else {
			cv.Notice = locales.KeyFormatJSONInvalid()
		}
	case keyFormatXML:
		if pretty, ok := keyPrettyXML(cv.Raw); ok {
			text = pretty
		} else {
			cv.Notice = locales.KeyFormatXMLInvalid()
		}
	case keyFormatMarkdown:
		// Markdown 按原文渲染，复制仍取源文本。
		text = cv.Raw
	default:
		// 文本格式保持原有体验：合法 JSON 对象/数组直接按树展示。
		var auto bool
		text, auto = formatCellText(cv.Raw)
		wantJSON = auto
	}
	cv.Text = text
	cv.Title = cv.BaseTitle
	if cv.Format == keyFormatJSON || (cv.Format == keyFormatText && wantJSON) {
		cv.Title += "（JSON）"
	}
	cv.JSONOK = false
	cv.JSON.reset()
	cv.FindOpen = false
	cv.FindQuery.Set("")
	cv.FindLast = ""
	cv.FindHits, cv.FindCur = nil, 0
	// 避免对超大文本做树解析（解析与节点量都随大小爆炸），超出就退回纯文本。
	if wantJSON && len(text) <= 1<<20 {
		if root, truncated, err := buildJSONTree([]byte(text)); err == nil &&
			(root.kind == "object" || root.kind == "array") {
			a.applyCellJSON(root, truncated)
			cv.JSONOK = true
		}
	}
	if fit {
		a.fitCellModal(text, cv.JSONOK)
	}
	a.bumpCellView()
}

// normalizeKeyFormat 把未知格式收敛到文本，避免持久化/外部调用传进怪值。
func normalizeKeyFormat(format string) string {
	switch format {
	case keyFormatBinary, keyFormatJSON, keyFormatXML, keyFormatMarkdown:
		return format
	}
	return keyFormatText
}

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

// paintCellModalGrip 画右下角的调整大小手柄。
func paintCellModalGrip(p *ui.Painter, r ui.Rect, col style.Color) {
	var path ui.Path
	path.MoveTo(r.X+r.W-4, r.Y+r.H-11).LineTo(r.X+r.W-11, r.Y+r.H-4)
	path.MoveTo(r.X+r.W-4, r.Y+r.H-6).LineTo(r.X+r.W-6, r.Y+r.H-4)
	p.StrokePath(&path, 1.5, col)
}

// cellModalGrip 是弹窗右下角的拖拽调整大小手柄。面板在窗口里居中，
// 所以右下角要跟住指针，宽高按两倍增量变化。
func (a *root) cellModalGrip(panel ui.Element) {
	c := ui.Current()
	a.cellModalSize()
	grip := ui.Box().Style(style.Position(style.Absolute), style.Right(2), style.Bottom(2), style.Width(18), style.Height(18), style.Cursor(style.CursorResizeNWSE)).
		Label(locales.CellViewerResize()).Tooltip(locales.CellViewerResizeTip())
	grip.Draw(func(p *ui.Painter, r ui.Rect) {
		paintCellModalGrip(p, r, style.Palette.TextMuted)
	})
	// 悬停时叠加 accent 手柄：只读视图体里靠 s.Hover 响应，不轮询指针状态。
	grip.Children(func() {
		ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0), style.Bottom(0),
			style.Opacity(0), style.Hover(style.Opacity(1))).Draw(func(p *ui.Painter, r ui.Rect) {
			paintCellModalGrip(p, r, style.Palette.Accent)
		})
	})
	var dragging bool
	var lastX, lastY float32
	grip.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			// 弹窗居中缩放时右下角会跟着移动；用窗口坐标，元素内坐标会反馈抖动。
			dragging, lastX, lastY = true, ev.Window.X, ev.Window.Y
		case ui.PointerMove:
			if !dragging {
				return
			}
			dx, dy := ev.Window.X-lastX, ev.Window.Y-lastY
			lastX, lastY = ev.Window.X, ev.Window.Y
			sz := ui.Untrack(func() ui.Size { return c.Size().Get() })
			maxW := max(sz.Width-40, cellModalMinW)
			maxH := max(sz.Height-40, cellModalMinH)
			a.cellView.ModalW = min(max(a.cellView.ModalW+2*dx, cellModalMinW), maxW)
			a.cellView.ModalH = min(max(a.cellView.ModalH+2*dy, cellModalMinH), maxH)
			panel.Style(style.Width(a.cellView.ModalW), style.Height(a.cellView.ModalH))
		case ui.PointerRelease, ui.PointerCancel:
			dragging = false
		}
	})
}

// viewerToolbar 是单元格查看器的标题栏：标题在左，JSON 折叠控制与复制/关闭在右。
func (a *root) viewerToolbar() {
	c := ui.Current()
	ui.Row().Style(style.Align(style.Center), style.Gap(4)).Children(func() {
		ui.Text(a.cellView.Title).Style(style.FontWeight(style.Bold), style.SingleLine(true))
		if a.cellView.TimeZone != "" {
			ui.Text(a.cellView.TimeZone).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		}
		if a.cellView.JSONOK && a.cellView.JSON.truncated {
			ui.Text(locales.JsonTooManyNodes(maxJSONTreeRows)).
				Style(style.FontSize(11), style.TextColor(style.Palette.Warning), style.SingleLine(true))
		}
		if a.cellView.Notice != "" {
			ui.Text(a.cellView.Notice).
				Style(style.FontSize(11), style.TextColor(style.Palette.Danger), style.SingleLine(true)).
				Tooltip(a.cellView.Notice)
		}
		ui.Spacer()
		if a.cellView.FormatSig == nil {
			a.cellView.FormatSig = ui.NewSignal(normalizeKeyFormat(a.cellView.Format))
		}
		ui.SelectNamed(a.cellView.FormatSig, keyFormatOptions(), keyFormatLabel).
			Label(locales.CellFormat()).
			Style(style.Width(96)).
			OnChange(func() {
				a.cellView.Format = normalizeKeyFormat(a.cellView.FormatSig.Peek())
				a.resetCellView(false)
			})
		if a.cellView.JSONOK {
			iconButtonPlain(iconSearch, locales.CellViewerFind(), style.Transparent).OnClick(func() {
				a.cellView.FindOpen = !a.cellView.FindOpen
				if a.cellView.FindOpen {
					a.refreshCellFind()
				}
				a.bumpCellView()
			})
			iconButtonPlain(iconCollapseAll, locales.JsonCollapseAll(), style.Transparent).OnClick(func() {
				a.expandAllJSON(false)
			})
			iconButtonPlain(iconExpandAll, locales.JsonExpandAll(), style.Transparent).OnClick(func() {
				a.expandAllJSON(true)
			})
		} else if a.cellView.Format != keyFormatMarkdown {
			label := locales.JsonWrapOn()
			col := style.Palette.Accent
			if !a.cellView.Wrap {
				label, col = locales.JsonWrapOff(), style.Transparent
			}
			iconButtonPlain(iconWrapText, label, col).OnClick(func() {
				a.cellView.Wrap = !a.cellView.Wrap
				a.bumpCellView()
			})
		}
		iconButtonPlain(iconCopy, locales.JsonCopyRaw(), style.Transparent).Tooltip(locales.JsonCopyRawTip()).OnClick(func() {
			c.WriteClipboard(a.cellView.Text)
		})
		iconButtonPlain(iconClose, locales.CommonClose(), style.Transparent).OnClick(func() {
			a.setDialogFlag(&a.cellView.Open, false)
		})
	})
}

// cellViewer 渲染长文本查看弹窗；JSON 时画可展开/折叠的树。
func (a *root) cellViewer() {
	c := ui.Current()
	w, h := a.cellModalSize()
	if sz := ui.Untrack(func() ui.Size { return c.Size().Get() }); sz.Width > 0 && sz.Height > 0 {
		cw, ch := sz.Width, sz.Height
		t := themeOf(c)
		w = min(w, cw-t.Space(10))
		h = min(h, ch-t.Space(10))
		a.cellView.ModalW, a.cellView.ModalH = w, h
	}
	ui.Dialog(a.dialogFlag(&a.cellView.Open), func(panel ui.Element) {
		// 尺寸随拖拽手柄变化；内容只在打开时建一次，所以用信号驱动面板
		// 样式与工具条/正文，而不是重建整个弹窗。
		panel.Style(
			style.Width(func() float32 { a.cellView.Version.Get(); return a.cellView.ModalW }),
			style.Height(func() float32 { a.cellView.Version.Get(); return a.cellView.ModalH }),
			style.MinWidth(cellModalMinW), style.MinHeight(cellModalMinH),
			style.MaxWidth(func() float32 {
				sz := c.Size().Get()
				return max(min(sz.Width-40, cellModalMaxW), cellModalMinW)
			}),
			style.MaxHeight(func() float32 {
				sz := c.Size().Get()
				return max(min(sz.Height-40, cellModalMaxH), cellModalMinH)
			}),
		)
		ui.Shortcut(ui.Ctrl, ui.KeyF, func() {
			if a.cellView.JSONOK {
				a.cellView.FindOpen = true
				a.refreshCellFind()
				a.bumpCellView()
			}
		})
		ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			ui.Dynamic(func() {
				a.cellView.Version.Get()
				a.viewerToolbar()
			})
			ui.Dynamic(func() {
				a.cellView.Version.Get()
				if a.cellView.JSONOK && a.cellView.FindOpen {
					a.cellViewFindBar()
				}
				switch {
				case a.cellView.JSONOK:
					a.jsonRowsView()
				case a.cellView.Format == keyFormatMarkdown:
					ui.ScrollView().Style(style.Grow(1)).Children(func() {
						ui.Column().Style(style.Width(style.Fill)).Children(func() {
							markdown.View(a.cellView.Text, &a.cellView.MD).Style(style.Width(style.Fill))
						})
					})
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
			})
		})
		a.cellModalGrip(panel)
	})
}
