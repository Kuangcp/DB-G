package ui

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"db-g/engine"
	"db-g/locales"
)

// pasteCells 把剪贴板内容当作单元格改动写进当前結果的待提交改动集（Ctrl+V）：
//   - 单值：填满当前选中的每个单元格（单格选中就是改那一格）；
//   - 多行/多列：必须与选区形状一致；只选中一格时以它为左上角展开；
//   - 值按单格编辑的同一套规则解析（"NULL" → NULL，数字 → 数字）。
//
// 可写性与单格编辑一致：没有编辑计划（无主键、非单表、不支持写事务…）时
// 提示当前无法批量更新；主键/只读列跳过，全部被跳过同样提示。
func (a *root) pasteCells(r *engine.QueryResult) {
	defer a.bumpResult()
	c := ui.Current()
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
	// TODO(mygo 1.0): c.ReadClipboard is gone: c.Clipboard().Text() (Data for other formats)
	values := pasteGridText(c.Clipboard().Text())
	if len(values) == 0 {
		return
	}

	// 选区按显示顺序取；没有块选就退回光标所在格。
	selRows, selCols, _ := a.resultSelection(r)
	if len(selRows) == 0 || len(selCols) == 0 {
		row := a.displayToResult(r, a.grid.row)
		col := a.cursorDataCol(r)
		if row < 0 || col < 0 {
			return
		}
		selRows, selCols = []int{row}, []int{col}
	}

	// 网格与选区对齐：单值广播，形状一致直接映射，单格选区按左上角展开。
	displayRows := make([]int, len(selRows))
	for i, row := range selRows {
		displayRows[i] = a.resultRowToDisplay(r, row)
	}
	grid, rows, cols, ok := alignPasteGrid(values, displayRows, selCols, len(a.grid.view.apply(r)), len(r.Columns))
	if !ok {
		a.gridErr(locales.EditPasteMismatch(len(selRows), len(selCols)))
		return
	}
	rowsResult := make([]int, len(rows))
	for i, displayRow := range rows {
		rowsResult[i] = a.displayToResult(r, displayRow)
	}

	es := a.editSet()
	changed, skipped := 0, 0
	for i, row := range rowsResult {
		if row < 0 || row >= len(r.Rows) || es.Deletes[row] {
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
			if a.sameCell(col, a.editCellValue(row, col), next) {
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
	if changed > 0 {
		a.setEditStatus(locales.EditPastedCells(changed))
		return
	}
	if skipped > 0 {
		a.gridErr(locales.EditBatchUnavailable(locales.EditPkReadonly()))
	}
}

// resultRowToDisplay 把结果行下标换成显示顺序下标；找不到时返回 -1。
func (a *root) resultRowToDisplay(r *engine.QueryResult, row int) int {
	for i, ri := range a.grid.view.apply(r) {
		if ri == row {
			return i
		}
	}
	return -1
}

// alignPasteGrid 把剪贴板网格对到选区上，返回按行列展开的值与目标行列。
// 单值广播到整个选区；形状一致直接使用；单格选区按剪贴板形状向右下展开，
// 越界时报不匹配。rowLimit/colLimit 是结果可用的显示行数与数据列数。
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
