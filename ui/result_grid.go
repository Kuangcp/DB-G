package ui

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"db-g/app"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/engine"
	"db-g/locales"
)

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
			ui.TextInput(a.grid.quickFilterText).Placeholder(locales.ResultQuickFilter()).
				Style(style.Width(170), style.FontSize(12)).OnChange(func() {
				a.handleQuickFilterChange(r)
			})
			if busy := a.grid.filterBusy; busy != nil {
				// 固定宽度占位，筛选中状态出现/消失时右侧按钮不跳动。
				ui.Box().Style(style.Width(84), style.Height(18)).Children(func() {
					ui.DynamicOn(func() bool { return busy.Get() }, func(on bool) {
						if !on {
							return
						}
						ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
							ui.Spinner()
							ui.Text(locales.ResultFiltering()).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
						})
					})
				})
			}
			a.pinButton()
			iconButtonPlain(iconDownload, locales.ExportMenu(), style.Transparent).Disabled(a.exportState.Busy).OnClick(func() {
				a.openExportDialog()
			})
			if a.exportState.Busy {
				ui.Spinner()
				label := locales.ExportRunning(strings.ToUpper(a.exportState.Format.Peek()))
				if a.exportState.Full.Peek() {
					label = locales.ExportFullRunning(strings.ToUpper(a.exportState.Format.Peek()))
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
				iconButtonPlain(iconClose, locales.ExportClearTip(), style.Transparent).OnClick(func() {
					a.exportState.Status = ""
					a.exportState.Path = ""
				})
			}
			if a.edit.Status != "" {
				ui.Text(a.edit.Status).Style(style.FontSize(12), style.TextColor(style.Palette.Success), style.SingleLine(true))
			}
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
			if idx < len(r.Columns) {
				m.Item(locales.CopyColumnName()).OnClick(func() { c.WriteClipboard(r.Columns[idx]) })
			}
			m.Item(locales.SortAsc()).OnClick(func() {
				a.applyGridSorts(r, []ui.SortOrder{{Column: r.Columns[idx]}})
			})
			m.Item(locales.SortDesc()).OnClick(func() {
				a.applyGridSorts(r, []ui.SortOrder{{Column: r.Columns[idx], Descending: true}})
			})
			if len(a.grid.view.sorts) > 0 {
				m.Item(locales.SortClear()).OnClick(func() {
					a.applyGridSorts(r, nil)
				})
			}
			m.Item(locales.FilterMenu()).OnClick(func() {
				a.grid.filterCol = idx
				a.setDialogFlag(&a.grid.filterOpen, true)
				a.grid.filterText.Set(a.grid.view.filters[idx])
			})
			if _, has := a.grid.view.filters[idx]; has {
				m.Item(locales.FilterClearColumn()).OnClick(func() {
					a.grid.view.clearFilter(idx)
					a.resultChanged()
				})
			}
		}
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
				if a.grid.plan.Nullable[dataCol] {
					m.Item(locales.SetNull()).OnClick(func() { a.setCellEdit(-1-insIdx, dataCol, nil) })
				}
				if _, ok := a.editSet().Inserts[insIdx][dataCol]; ok {
					m.Item(locales.RestoreCell()).OnClick(func() {
						a.editSet().ClearInsertCell(insIdx, dataCol)
						a.resultChanged()
					})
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
				c.WriteClipboard(cellStringFor(kind, r, dataCol, a.gridCellValue(r, row, dataCol)))
			})
		}
		m.Item(locales.CopyRow()).OnClick(func() {
			c.WriteClipboard(a.gridRowsTSV(kind, r, []int{row}, dataCols(r), false))
		})
		m.Item(locales.CopyRowInsert()).OnClick(func() {
			if table, ok := a.rowTable(); ok {
				c.WriteClipboard(insertSQLFor(kind, table, r.Columns, r.ColumnTypes, a.gridRowValues(r, row)))
			}
		})
		if rows, cols, multi := a.resultSelection(r); multi {
			m.Submenu(locales.CopySelection(), func(sm *ui.Menu) {
				sm.Item(locales.CopySelectionTSV()).OnClick(func() {
					c.WriteClipboard(a.gridRowsTSV(kind, r, rows, cols, false))
				})
				sm.Item(locales.CopySelectionTSVHeader()).OnClick(func() {
					c.WriteClipboard(a.gridRowsTSV(kind, r, rows, cols, true))
				})
				sm.Item(locales.CopySelectionCSV()).OnClick(func() {
					c.WriteClipboard(a.gridBlockCSV(kind, r, rows, cols, false))
				})
			})
			if mode == gridConsole {
				m.Item(locales.ExportSelection()).OnClick(func() { a.openExportSelectionDialog(rows, cols) })
			}
		}
		if dataCol >= 0 {
			m.Item(locales.ViewFullContent()).OnClick(func() { a.openCellViewer(r, row, dataCol) })
		}
		if a.grid.plan != nil && dataCol >= 0 {
			m.Item(locales.EditCellMenu()).Disabled(!a.grid.plan.Editable[dataCol]).OnClick(func() {
				a.edit.CellRow, a.edit.CellCol = row, dataCol
				a.edit.CellText = editTextFor(kind, r, dataCol, a.editCellValue(row, dataCol))
				a.setDialogFlag(&a.edit.CellOpen, true)
			})
			if a.grid.plan.Editable[dataCol] {
				m.Item(locales.SetNull()).OnClick(func() { a.setCellEdit(row, dataCol, nil) })
			}
			if _, has := a.editSet().Cells[app.CellKey{Row: row, Col: dataCol}]; has {
				m.Item(locales.RestoreCell()).OnClick(func() {
					a.editSet().ClearCell(row, dataCol)
					a.resultChanged()
				})
			}
		}
		if a.grid.plan != nil {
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
	a.grid.ensure()
	a.cancelAsyncFilter(a.grid)
	a.grid.view.clear()
	a.grid.sortOrders.Set(nil)
	a.grid.quickFilterText.Set("")
	a.grid.chosen.Clear()
	a.stopInlineEdit()
	a.grid.state.Cells = ui.ColumnRange{}
	a.grid.cells.Set(ui.ColumnRange{})
	if len(r.Columns) > 0 {
		a.grid.state.Cells = ui.ColumnRange{Cursor: r.Columns[0], Anchor: r.Columns[0]}
		a.grid.cells.Set(a.grid.state.Cells)
	}
}

// gridTable 立即构造一块表格（表视图数据页用；控制台走持久表格）。
// 选区/内联编辑的复位在结果回投或激活标签时做，视图体只读。
func (a *root) gridTable(r *engine.QueryResult, mode int) {
	a.gridControls(r, mode)
	displayRows := a.grid.view.apply(r)
	editSet := a.editSet()
	widths := a.columnWidths(r)
	cols := gridColumns(r, widths, mode == gridConsole)
	locked := a.isRefreshing(a.gridRuntime())
	a.grid.ensure()
	savedX := ui.Untrack(func() float32 { return a.grid.hscroll.X() })
	items := make([]gridRow, len(displayRows)+len(editSet.Inserts))
	for i := range items {
		items[i] = gridRow{Pos: i}
	}
	a.grid.data = gridTableData{result: r, rows: displayRows, inserts: len(editSet.Inserts), cols: cols, timeShapes: resultTimeShapes(r), locked: locked}
	resultTableFor(a, items, cols, locked, nil, savedX, mode == gridConsole)
}

// applyGridSorts 设定客户端排序并同步表头排序信号（列名 → 优先级）。
func (a *root) applyGridSorts(r *engine.QueryResult, orders []ui.SortOrder) {
	a.grid.ensure()
	a.grid.view.setSortOrders(r, orders)
	a.grid.sortOrders.Set(orders)
	a.resultChanged()
}

// buildResultTable 构造控制台的持久结果表格（只建一次，之后只换 items）。
func (a *root) buildResultTable() {
	d := &a.grid.data
	if d.result == nil {
		return
	}
	resultTableFor(a, a.grid.items, d.cols, d.locked, a.grid.hidden, 0, true)
}

// gridColumns 是结果表格的列定义：第 0 列固定行号，其后按结果列名与测量宽度。
// 只有控制台结果支持表头点击排序；表视图的数据排序在服务端 ORDER BY。
func gridColumns(r *engine.QueryResult, widths []float32, sortable bool) []ui.TableColumn {
	cols := make([]ui.TableColumn, 0, len(r.Columns)+1)
	cols = append(cols, ui.TableColumn{Title: "#", ID: "#", Width: rowHeaderWidth, Fixed: true, Align: style.End})
	for i, name := range r.Columns {
		cols = append(cols, ui.TableColumn{Title: name, ID: name, Width: widths[i], MinWidth: minColumnWidth, Sortable: sortable})
	}
	return cols
}

// resultCellsStyle 是结果网格的单元格/选中行/斑马纹配色。
func resultCellsStyle() ui.CellsStyle {
	return ui.CellsStyle{
		Cell:     style.Palette.Accent,
		CellText: style.Palette.AccentText,
		Row:      style.Palette.Accent.Alpha(0.12),
		Stripe:   style.Palette.Text.Alpha(0.035),
	}
}

// resultTableFor 是控制台与表视图共用的表格装配：行数据可以是一次性切片，
// 也可以是控制台的 items 信号；其余单元格、选择、菜单与滚动行为完全一致。
func resultTableFor[V ui.ListValue[gridRow]](a *root, items V, cols []ui.TableColumn, locked bool, hidden *ui.Signal[bool], restoreX float32, sortable bool) {
	c := ui.Current()
	a.grid.ensure()
	kind := a.gridKind()
	accentText, accent := themeOf(c).AccentText, themeOf(c).Accent
	// 持久表格只建一次、行在挂载时读 tb.look；样式必须在建表前就位，
	// 放到 gridControls 里会晚于 buildResultTable，斑马纹就永远画不出来。
	a.grid.state.CellsStyle = resultCellsStyle()
	tbl := ui.Table(items, func(row gridRow) int { return row.Pos }, cols, func(row gridRow, col int) {
		// 每次画单元格都取当前数据/改动集：刷新或丢弃编辑状态后这里可能是
		// 新结果、新 map，不能沿用建表时捕获的快照。
		d := &a.grid.data
		displayRows, r := d.rows, d.result
		if r == nil {
			return
		}
		editSet := a.editSet()
		pos := row.Pos
		// 新增行渲染在数据行之后。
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
		txt := a.withResultFont(ui.Text(cellTextForShape(kind, timeShapeAt(d.timeShapes, col-1), v)).Style(style.SingleLine(true)))
		if editSet.Deletes[ri] {
			txt.Style(style.TextColor(style.Palette.TextMuted))
			return
		}
		if _, dirty := editSet.Cells[app.CellKey{Row: ri, Col: col - 1}]; dirty {
			// 选中格的底色是 Accent；颜色随选择实时解析，焦点/块选变化时
			// 即使单元格内容不重建也能从 Accent 切成 AccentText。
			colID := cols[col].ID
			txt.Style(style.TextColor(func() style.Color {
				if a.grid.cellSelected(pos, col, colID) {
					return accentText
				}
				return accent
			})).Style(style.FontWeight(style.Bold))
		}
	})
	a.grid.headerCells, a.grid.headerIDs = map[int]ui.Element{}, map[int]string{}
	tbl.HeaderCell(func(cell ui.Element, col int) {
		a.grid.headerCells[col] = cell
		if col < len(cols) {
			a.grid.headerIDs[col] = cols[col].ID
		}
	})
	tbl.VirtualColumns().
		CellsStyle(a.grid.state.CellsStyle).
		SelectMany(a.grid.chosen).CellSelect(a.grid.cells).Columns(a.grid.layout).
		OnActivate(func(row gridRow) {
			pos, action := row.Pos, a.mouseActionFor(a.resultClickMods)
			r := a.grid.data.result
			pointerCol := -1
			if a.pointerDouble {
				pointerCol = a.pointerColumn(r)
			}
			ui.Current().After(0, func() { a.activateResultCell(r, pos, pointerCol, action) })
		})
	if sortable {
		tbl.SortBy(a.grid.sortOrders)
		ui.WatchFunc(func() []ui.SortOrder { return a.grid.sortOrders.Get() }, func(orders, _ []ui.SortOrder) {
			r := a.grid.data.result
			if r == nil || slices.Equal(orders, a.grid.view.sortOrders(r)) {
				return
			}
			a.grid.view.setSortOrders(r, orders)
			a.resultChanged()
		}, func(x, y []ui.SortOrder) bool { return slices.Equal(x, y) })
	}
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
	if restoreX > 0 {
		a.grid.hscroll.ScrollTo(restoreX, 0)
	}
	a.grid.table = tbl
	a.grid.state.scrollTo = func(row int, align style.Alignment) { tbl.Rows.ScrollTo(row, align) }
	ui.Effect(func() {
		keys := a.grid.chosen.Keys()
		if len(keys) == 1 {
			a.grid.row = keys[0]
		}
		if app.DebugEnabled() {
			first := -1
			if len(keys) > 0 {
				first = keys[0]
			}
			cursor := a.grid.cells.Get().Cursor
			app.LogDebug("ui", "grid chosen", "rows", len(keys), "first", first, "cursor_col", cursor)
		}
	})
	ui.Effect(func() { a.grid.state.Cells = a.grid.cells.Get() })
	el := a.withResultFont(tbl.Element).Style(style.Grow(1)).IgnoreInput(locked)
	if hidden != nil {
		el.Hidden(hidden)
	}
}

// pointerColumn 用表头单元格的实际边界找指针下的数据列。Ctrl+双击时
// 表格不会移动 CellSelect，只能按指针位置定位，避免沿用旧列。
func (a *root) pointerColumn(r *engine.QueryResult) int {
	for col, cell := range a.grid.headerCells {
		b := cell.Bounds()
		if a.lastPointerX < b.X || a.lastPointerX > b.X+b.W {
			continue
		}
		id := a.grid.headerIDs[col]
		if id == "#" || id == "" {
			return -1
		}
		for i, name := range r.Columns {
			if name == id {
				return i
			}
		}
		return -1
	}
	return -1
}

// activateResultCell 在双击/Enter 激活后按当前单元格选择打开预览或编辑。
// 表格的 CellSelect 在 OnActivate 之后才刷新，直接读会拿到上一个单元格；
// 因此延后到本轮事件处理完再取列。
func (a *root) activateResultCell(r *engine.QueryResult, pos int, pointerCol int, action string) {
	if r == nil || pos < 0 {
		return
	}
	// pos 是表格里的显示行：排序/筛选后要映射回结果行，新增行在数据行之后。
	dataRows := len(a.grid.view.apply(r))
	insert := pos >= dataRows
	row := pos
	if insert {
		idx := pos - dataRows
		if idx < 0 || idx >= len(a.editSet().Inserts) {
			return
		}
		row = -1 - idx
	} else {
		if row = a.displayToResult(r, pos); row < 0 {
			return
		}
	}
	if pointerCol >= 0 && pointerCol < len(r.Columns) {
		// Ctrl+双击不会移动表格选择；进入编辑前把选择落到被双击的单元格，
		// 原单元格的焦点高亮随之消失。
		a.grid.chosen.Clear()
		a.grid.chosen.Add(pos)
		id := r.Columns[pointerCol]
		a.grid.cells.Set(ui.ColumnRange{Anchor: id, Cursor: id})
	}
	col := pointerCol
	if col < 0 {
		if id := a.grid.cells.Peek().Cursor; id != "" && id != "#" {
			for j, name := range r.Columns {
				if name == id {
					col = j
					break
				}
			}
		}
	}
	if col < 0 {
		col = a.cursorDataCol(r)
	}
	if insert {
		// 新增行还没有数据库行，双击一律进入编辑；主键列也允许填写，
		// 不能按已有行的可编辑列回退。
		if a.grid.plan == nil || col < 0 || col >= len(a.grid.plan.Columns) {
			return
		}
		a.beginEditAt(r, row, col)
		return
	}
	if col < 0 || a.grid.plan == nil || col >= len(a.grid.plan.Editable) || !a.grid.plan.Editable[col] {
		if a.grid.plan != nil {
			for j, ok := range a.grid.plan.Editable {
				if ok {
					col = j
					break
				}
			}
		}
	}
	if col < 0 {
		col = 0
	}
	if action == mouseCellPreview {
		a.openCellViewer(r, row, col)
		return
	}
	a.beginEditAt(r, row, col)
}
