package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

// logPasteState 记录结果网格粘贴的前置状态。快捷键没到、到了被拦、或数据
// 不对时，一条 DEBUG 日志就能定位是哪一步，不必再猜。
func (a *root) logPasteState(stage string) {
	var r *engine.QueryResult
	if rt := a.currentRuntime(); rt != nil {
		r = rt.Result()
	}
	rows, cols := -1, -1
	isQuery := false
	if r != nil {
		rows, cols = len(r.Rows), len(r.Columns)
		isQuery = r.IsQuery
	}
	chosen := 0
	if a.grid.chosen != nil {
		chosen = a.grid.chosen.PeekLen()
	}
	app.LogDebug("write", "paste state", "stage", stage,
		"viewer", a.viewerActive(), "runtime", a.currentRuntimeID(),
		"result", r != nil, "is_query", isQuery, "rows", rows, "cols", cols,
		"plan", a.grid.plan != nil, "readonly", a.grid.readonly,
		"chosen", chosen, "row", a.grid.row, "cursor_col", a.cursorDataCol(r),
		"edits", a.editSet().Count())
}

// pasteCells 把剪贴板内容当作单元格改动写进当前結果的待提交改动集（Ctrl+V）：
//   - 单值：填满当前选中的每个单元格（单格选中就是改那一格）；
//   - 多行/多列：必须与选区形状一致；只选中一格时以它为左上角展开；
//   - 值按单格编辑的同一套规则解析（"NULL" → NULL，数字 → 数字）。
//
// 可写性与单格编辑一致：没有编辑计划（无主键、非单表、不支持写事务…）时
// 提示当前无法批量更新；主键/只读列跳过，全部被跳过同样提示。
func (a *root) pasteCells(r *engine.QueryResult) {
	defer a.resultChanged()
	c := ui.Current()
	if app.DebugEnabled() {
		a.logPasteState("pasteCells entry")
	}
	if r == nil || !r.IsQuery {
		return
	}
	if a.grid.plan == nil {
		reason := a.grid.readonly
		if reason == "" {
			reason = locales.EditReadonlyNoWrite()
		}
		a.gridErr(locales.EditBatchUnavailable(reason))
		return
	}
	clip := c.Clipboard().Text()
	values := pasteGridText(clip)
	if len(values) == 0 {
		if app.DebugEnabled() {
			app.LogDebug("write", "paste skipped", "reason", "empty clipboard grid")
		}
		return
	}

	// 选区按显示顺序取：新增行也在显示行里，不能再用 resultSelection 的结果行。
	dataRows := a.grid.view.apply(r)
	inserts := len(a.editSet().Inserts)
	totalRows := len(dataRows) + inserts
	shownRows := make([]int, 0, totalRows)
	for i := range totalRows {
		if a.grid.chosen.Has(i) {
			shownRows = append(shownRows, i)
		}
	}
	if len(shownRows) == 0 {
		if a.grid.row < 0 || a.grid.row >= totalRows {
			if app.DebugEnabled() {
				app.LogDebug("write", "paste skipped", "reason", "no selected row",
					"data_rows", len(dataRows), "inserts", inserts, "row", a.grid.row)
			}
			return
		}
		shownRows = []int{a.grid.row}
	}
	// 列仍按单元格块取；行选中新增行时 resultSelection 不给结果行，但列范围有效。
	_, selCols, _ := a.resultSelection(r)
	if len(selCols) == 0 {
		if col := a.cursorDataCol(r); col >= 0 {
			selCols = []int{col}
		}
	}
	if len(selCols) == 0 {
		if app.DebugEnabled() {
			app.LogDebug("write", "paste skipped", "reason", "no selected column",
				"cells_cursor", a.grid.state.Cells.Cursor)
		}
		return
	}
	if app.DebugEnabled() {
		app.LogDebug("write", "paste target", "clipboard_len", len(clip),
			"values", len(values), "value_width", len(values[0]), "value_len", len(values[0][0]),
			"shown_rows", len(shownRows), "shown_first", shownRows[0],
			"sel_cols", len(selCols), "sel_first", selCols[0],
			"data_rows", len(dataRows), "inserts", inserts)
	}

	// 网格与选区对齐：单值广播，形状一致直接映射，单格选区按左上角展开。
	grid, rows, cols, ok := alignPasteGrid(values, shownRows, selCols, totalRows, len(r.Columns))
	if !ok {
		if app.DebugEnabled() {
			app.LogDebug("write", "paste skipped", "reason", "shape mismatch",
				"values", len(values), "value_width", len(values[0]),
				"shown_rows", len(shownRows), "sel_cols", len(selCols),
				"total_rows", totalRows, "cols", len(r.Columns))
		}
		a.gridErr(locales.EditPasteMismatch(len(shownRows), len(selCols)))
		return
	}
	targets := make([]int, len(rows))
	for i, displayRow := range rows {
		if displayRow < 0 || displayRow >= totalRows {
			return
		}
		if displayRow < len(dataRows) {
			targets[i] = dataRows[displayRow]
		} else {
			targets[i] = -1 - (displayRow - len(dataRows))
		}
	}
	if app.DebugEnabled() {
		app.LogDebug("write", "paste mapping", "display_rows", rows, "result_rows", targets, "cols", cols)
	}

	es := a.editSet()
	changed, skipped := 0, 0
	for i, row := range targets {
		if row < 0 {
			// 新增行没有数据库原值；空文本表示走库默认，主键等列都可填。
			idx := -1 - row
			if idx < 0 || idx >= len(es.Inserts) {
				continue
			}
			for j, col := range cols {
				if col < 0 || col >= len(a.grid.plan.Columns) {
					continue
				}
				text := grid[i][j]
				if strings.TrimSpace(text) == "" {
					if _, ok := es.Inserts[idx][col]; ok {
						es.ClearInsertCell(idx, col)
						changed++
					}
					continue
				}
				next := a.parseCellText(col, text)
				if msg := a.cellTextError(col, next); msg != "" {
					a.gridErr(msg)
					return
				}
				if cur := a.editCellValue(row, col); a.sameCell(col, cur, next) {
					if app.DebugEnabled() {
						app.LogDebug("write", "paste insert cell unchanged", "row", row, "col", col,
							"text_len", len(text), "next_type", fmt.Sprintf("%T", next))
					}
					continue
				}
				es.SetInsertCell(idx, col, next)
				changed++
			}
			continue
		}
		if row >= len(r.Rows) || es.Deletes[row] {
			if app.DebugEnabled() {
				app.LogDebug("write", "paste row skipped", "row", row,
					"out_of_range", row >= len(r.Rows), "deleted", row >= 0 && row < len(es.Deletes) && es.Deletes[row])
			}
			continue
		}
		for j, col := range cols {
			if col < 0 || col >= len(a.grid.plan.Columns) {
				continue
			}
			if !a.grid.plan.Editable[col] {
				skipped++
				continue
			}
			next := a.parseCellText(col, grid[i][j])
			if msg := a.cellTextError(col, next); msg != "" {
				a.gridErr(msg)
				return
			}
			if cur := a.editCellValue(row, col); a.sameCell(col, cur, next) {
				if app.DebugEnabled() {
					app.LogDebug("write", "paste cell unchanged", "row", row, "col", col,
						"text_len", len(grid[i][j]), "next_type", fmt.Sprintf("%T", next),
						"next_len", len(fmt.Sprint(next)), "current_len", len(fmt.Sprint(cur)))
				}
				continue
			}
			if a.sameCell(col, next, cellValueOf(r, row, col)) {
				es.ClearCell(row, col)
				continue
			}
			es.SetCell(row, col, next)
			changed++
		}
	}
	if app.DebugEnabled() {
		app.LogDebug("write", "paste done", "changed", changed, "skipped", skipped,
			"targets", len(targets), "cols", len(cols))
	}
	if changed > 0 {
		a.setEditStatus(locales.EditPastedCells(changed))
		return
	}
	if skipped > 0 {
		a.gridErr(locales.EditBatchUnavailable(locales.EditPkReadonly()))
	}
}

// alignPasteGrid 把剪贴板网格对到选区上，返回按行列展开的值与目标行列。
// 单值广播到整个选区；形状一致直接使用；单格选区按剪贴板形状向右下展开，
// 越界时报不匹配。rowLimit/colLimit 是结果可用的显示行数（含新增行）与数据列数。
func alignPasteGrid(values [][]string, selRows, selCols []int, rowLimit, colLimit int) (grid [][]string, rows, cols []int, ok bool) {
	width := len(values[0])
	for _, line := range values {
		if len(line) != width {
			return nil, nil, nil, false
		}
	}
	if len(values) == 1 && width == 1 {
		grid = make([][]string, len(selRows))
		for i := range grid {
			grid[i] = make([]string, len(selCols))
			for j := range grid[i] {
				grid[i][j] = values[0][0]
			}
		}
		return grid, selRows, selCols, true
	}
	if len(values) == len(selRows) && width == len(selCols) {
		return values, selRows, selCols, true
	}
	if len(selRows) != 1 || len(selCols) != 1 {
		return nil, nil, nil, false
	}
	startRow, startCol := selRows[0], selCols[0]
	rows = make([]int, len(values))
	for i := range rows {
		rows[i] = startRow + i
	}
	cols = make([]int, width)
	for j := range cols {
		cols[j] = startCol + j
	}
	if startRow < 0 || rows[len(rows)-1] >= rowLimit || startCol < 0 || cols[len(cols)-1] >= colLimit {
		return nil, nil, nil, false
	}
	return values, rows, cols, true
}

// pasteGridText 把 TSV 文本切成行×列网格：兼容 CRLF、末尾换行与 Excel 的空行。
func pasteGridText(text string) [][]string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(text, "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		return nil
	}
	out := make([][]string, len(lines))
	for i, line := range lines {
		out[i] = strings.Split(strings.TrimSuffix(line, "\r"), "\t")
	}
	return out
}
