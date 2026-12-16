package ui

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
	"db-g/sql"
)

// editStateKey 标识「当前结果」的可编辑状态；结果变了就重算。
func (a *root) editStateKey(r *engine.QueryResult) string {
	if r == nil {
		return ""
	}
	return fmt.Sprintf("%s|%p|%d", a.gridRuntimeID(), r, len(r.Rows))
}

// discardEditState 丢弃某个运行态的编辑缓存。执行新语句替换结果时调用；
// 钉住的结果有自己的运行态 id，不会被这里动到。
func (a *root) discardEditState(id string) {
	if a.edit.Sets != nil {
		delete(a.edit.Sets, id)
	}
	if id != a.gridRuntimeID() {
		return
	}
	a.grid.editKey = ""
	a.grid.plan = nil
	a.grid.readonly = ""
	a.stopInlineEdit()
	a.setDialogFlag(&a.edit.CellOpen, false)
	a.setDialogFlag(&a.edit.PreviewOpen, false)
}

// ensureEditState 在结果变化时重算可编辑计划（只读原因也一并算出）。
func (a *root) ensureEditState(r *engine.QueryResult) {
	key := a.editStateKey(r)
	if key == a.grid.editKey {
		return
	}
	a.grid.editKey = key
	if a.edit.Sets == nil {
		a.edit.Sets = map[string]*app.EditSet{}
	}
	a.grid.plan = nil
	a.grid.readonly = ""
	if r == nil || !r.IsQuery {
		return
	}
	id := a.gridRuntimeID()
	if a.edit.Sets[id] == nil {
		a.edit.Sets[id] = app.NewEditSet()
	}
	sess := a.gridSession()
	if sess == nil || !sess.Caps().Has(engine.CapEditableResult) {
		a.grid.readonly = locales.EditReadonlyNoWrite()
		return
	}
	if _, ok := sess.(engine.Transactional); !ok {
		a.grid.readonly = locales.EditReadonlyNoTx()
		return
	}
	var table, schema string
	connID := a.gridConnID()
	if t := a.activeViewerTab(); t != nil {
		// 表视图总是浏览一个已知对象：直接用它，不必从 SQL 里反推关系名。
		// 编辑 SQL 用裸表名（会话当前 schema）；浏览别的 schema 时按跨 schema 只读处理。
		if cur := a.tree.ConnSchema[connID]; t.schema != "" && cur != "" && t.schema != cur {
			a.grid.readonly = locales.EditReadonlyCrossSchema()
			return
		}
		table, schema = t.obj.Name, t.schema
	} else {
		rels := sql.Relations(sql.StatementScopeOnly(a.gridSQL(), 0))
		seen := map[string]string{}
		for _, rel := range rels {
			if rel.Table != "" {
				seen[strings.ToLower(rel.Table)] = rel.Table
			}
		}
		if len(seen) != 1 {
			a.grid.readonly = locales.EditReadonlySingleTable()
			return
		}
		for _, rel := range rels {
			if rel.Table != "" && rel.Schema != "" {
				a.grid.readonly = locales.EditReadonlyCrossSchema()
				return
			}
		}
		for _, name := range seen {
			table = name
		}
		schema = a.tree.ConnSchema[connID]
	}
	scopeKey := catalogKey(connID, schema)
	cols, all := a.session.Catalog.getColumnsMany(scopeKey, []string{table})
	if !all {
		a.ensureColumnsKey(scopeKey, connID, schema, table)
		// headless（无窗口）下加载是同步的，这里再读一次即可立刻判定。
		cols, all = a.session.Catalog.getColumnsMany(scopeKey, []string{table})
		if !all {
			a.grid.readonly = locales.EditReadonlyLoadingColumns()
			a.grid.editKey = "" // 列加载完成后重算
			return
		}
	}
	infos := make([]app.ColumnInfo, 0, len(cols[0]))
	for _, c := range cols[0] {
		infos = append(infos, app.ColumnInfo{Name: c.Name, Type: c.Type, Nullable: c.Nullable, PrimaryKey: c.PrimaryKey})
	}
	plan, err := app.BuildEditPlan(a.gridKind(), table, r.Columns, infos)
	if err != nil {
		a.grid.readonly = err.Error()
		return
	}
	a.grid.plan = plan
}

// editSet 返回当前结果的本地改动集。
func (a *root) editSet() *app.EditSet {
	id := a.gridRuntimeID()
	if a.edit.Sets == nil {
		a.edit.Sets = map[string]*app.EditSet{}
	}
	if a.edit.Sets[id] == nil {
		a.edit.Sets[id] = app.NewEditSet()
	}
	return a.edit.Sets[id]
}

// rowsForPlan 返回当前结果的数据行（编辑用的行下标是结果行下标）。
func (a *root) rowsForPlan() [][]any {
	if r := a.gridRuntime().Result(); r != nil {
		return r.Rows
	}
	return nil
}

// setCellEdit 暂存一格改动（结果行下标 + 结果列下标；row < 0 为新增行 -row-1）。
func (a *root) setCellEdit(row, col int, v any) {
	defer a.resultChanged()
	if a.grid.plan == nil || col < 0 || col >= len(a.grid.plan.Columns) {
		return
	}
	if row >= 0 && !a.grid.plan.Editable[col] {
		return
	}
	if row < 0 {
		a.editSet().SetInsertCell(-row-1, col, v)
		return
	}
	a.editSet().SetCell(row, col, v)
}

// setSelectedNull 把当前选中的所有单元格标成 NULL（本地待提交改动）。
// 主键/只读列与 NOT NULL 列跳过；一格都没改动时在顶栏说明原因。
func (a *root) setSelectedNull(r *engine.QueryResult) {
	if r == nil || !r.IsQuery {
		return
	}
	if a.grid.plan == nil {
		if a.grid.readonly != "" {
			a.gridErr(locales.EditReadonlyPrefix(a.grid.readonly))
		}
		return
	}
	rows, cols, _ := a.resultSelection(r)
	if len(rows) == 0 || len(cols) == 0 {
		row := a.displayToResult(r, a.grid.row)
		col := a.cursorDataCol(r)
		if row < 0 || col < 0 {
			return
		}
		rows, cols = []int{row}, []int{col}
	}
	es := a.editSet()
	changed, readonly, nullCol := 0, 0, ""
	for _, row := range rows {
		if row < 0 || row >= len(r.Rows) || es.Deletes[row] {
			continue
		}
		for _, col := range cols {
			if col < 0 || col >= len(a.grid.plan.Columns) {
				continue
			}
			if !a.grid.plan.Editable[col] {
				readonly++
				continue
			}
			if col >= len(a.grid.plan.Nullable) || !a.grid.plan.Nullable[col] {
				if nullCol == "" {
					nullCol = a.grid.plan.Columns[col]
				}
				continue
			}
			key := app.CellKey{Row: row, Col: col}
			if cur, ok := es.Cells[key]; ok {
				if cur == nil {
					continue // 已经是 NULL
				}
			} else if cellValueOf(r, row, col) == nil {
				continue
			}
			es.SetCell(row, col, nil)
			changed++
		}
	}
	if changed > 0 {
		a.resultChanged()
		return
	}
	switch {
	case nullCol != "":
		a.gridErr(locales.EditColumnNotNull(nullCol))
	case readonly > 0:
		a.gridErr(locales.EditPkNotNull())
	}
}

// clearRowEdit 还原一行（取消删除标记或丢弃该行改格）。
func (a *root) clearRowEdit(row int) {
	defer a.resultChanged()
	es := a.editSet()
	es.RestoreRow(row)
	for k := range es.Cells {
		if k.Row == row {
			delete(es.Cells, k)
		}
	}
}

// addInsertRow 追加一行待新增，选中它并直接编辑第一个可编辑列。
func (a *root) addInsertRow(r *engine.QueryResult) int {
	defer a.resultChanged()
	es := a.editSet()
	idx := es.AddInsert()
	if r != nil {
		row := len(a.grid.view.apply(r)) + idx
		a.grid.row = row
		a.grid.state.ScrollTo(row, style.End)
		if a.grid.plan != nil {
			for col, editable := range a.grid.plan.Editable {
				if editable {
					a.beginEditAt(r, -1-idx, col)
					break
				}
			}
		}
	}
	return idx
}

// removeInsertRow 删掉一条新增行，并修正选中行。
func (a *root) removeInsertRow(r *engine.QueryResult, idx int) {
	defer a.resultChanged()
	es := a.editSet()
	if idx < 0 || idx >= len(es.Inserts) {
		return
	}
	es.RemoveInsert(idx)
	dataRows := len(a.grid.view.apply(r))
	if a.grid.row >= dataRows+idx {
		a.grid.row--
	}
	if a.grid.row < dataRows+len(es.Inserts) {
		return
	}
	a.grid.row = dataRows + len(es.Inserts) - 1
	if a.grid.row < 0 {
		a.grid.row = 0
	}
}

// deleteSelectedRow 删除当前选中行：数据行打删除标记，新增行直接移除。
func (a *root) deleteSelectedRow(r *engine.QueryResult) {
	dataRows := len(a.grid.view.apply(r))
	if a.grid.row >= dataRows {
		a.removeInsertRow(r, a.grid.row-dataRows)
		return
	}
	a.deleteRow(a.displayToResult(r, a.grid.row))
}

// deleteRow 标记删除某结果行。
func (a *root) deleteRow(row int) {
	defer a.resultChanged()
	if a.grid.plan == nil || row < 0 || row >= len(a.rowsForPlan()) {
		return
	}
	a.editSet().MarkDeleted(row)
}

// previewEdits 生成提交预览（只读 SQL 列表）。
func (a *root) previewEdits() ([]string, error) {
	if a.grid.plan == nil {
		return nil, errors.New(a.grid.readonly)
	}
	es := a.editSet()
	if es.Count() == 0 {
		return nil, errors.New(locales.EditNothingToCommit())
	}
	return es.Preview(a.grid.plan, a.rowsForPlan())
}

// applyEditsSync 在事务里执行全部改动（测试与提交共用；调用方保证不在 UI 线程做长活）。
func (a *root) applyEditsSync() error {
	plan := a.grid.plan
	if plan == nil {
		return errors.New(a.grid.readonly)
	}
	es := a.editSet()
	ops, err := es.BuildOps(plan, a.rowsForPlan())
	if err != nil {
		return err
	}
	if len(ops) == 0 {
		return errors.New(locales.EditNoEffectiveChange())
	}
	if err := a.applyOps(a.gridSession(), plan.Table, ops); err != nil {
		return err
	}
	es.Clear()
	return nil
}

// applyOps 在事务里执行快照好的写操作。调用方保证不在 UI 线程做长活；
// sess/table/ops 都由调用方在 UI 线程先取好，后台不再读 root 状态。
func (a *root) applyOps(sess engine.Session, table string, ops []app.Op) error {
	txer, ok := sess.(engine.Transactional)
	if !ok {
		return errors.New(locales.EditReadonlyNoTx())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tx, err := txer.Begin(ctx)
	if err != nil {
		return err
	}
	if err := app.ApplyOps(ctx, tx, ops); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	app.LogInfo("write", "committed", "table", table, "ops", len(ops))
	return nil
}

// commitEdits 打开预览确认弹窗。
func (a *root) commitEdits() {
	defer a.resultChanged()
	lines, err := a.previewEdits()
	if err != nil {
		a.gridErr(err.Error())
		return
	}
	a.edit.PreviewLines = lines
	a.setDialogFlag(&a.edit.PreviewOpen, true)
}

// setEditStatus 在结果工具条显示一条短状态，3 秒后自动消失。
// 只用于提交成功这类非错误反馈；失败走 gridErr（控制台顶栏 / 表视图浮窗）。
func (a *root) setEditStatus(msg string) {
	a.edit.Status = msg
	seq := a.edit.StatusSeq.Add(1)
	a.resultChanged() // 工具条按 resultVersion 重建，状态变化必须 bump
	if msg == "" || a.headless() {
		return
	}
	win := a.win
	time.AfterFunc(3*time.Second, func() {
		if a.edit.StatusSeq.Load() != seq {
			return
		}
		a.safeUpdate(win, func() {
			if a.edit.StatusSeq.Load() == seq {
				a.edit.Status = ""
			}
		})
	})
}

// applyConfirmedEdits 在确认后执行：写操作先在 UI 线程快照好，事务放到后台；
// 弹窗保持打开并显示提交中，完成后关闭，避免长事务期间窗口看起来卡住。
func (a *root) applyConfirmedEdits() {
	if a.edit.Busy.Peek() {
		return
	}
	plan := a.grid.plan
	es := a.editSet()
	if plan == nil || es.Count() == 0 {
		a.setDialogFlag(&a.edit.PreviewOpen, false)
		return
	}
	ops, err := es.BuildOps(plan, a.rowsForPlan())
	if err != nil {
		a.setDialogFlag(&a.edit.PreviewOpen, false)
		a.gridErr(app.ErrorText(err))
		return
	}
	if len(ops) == 0 {
		a.setDialogFlag(&a.edit.PreviewOpen, false)
		a.gridErr(locales.EditNoEffectiveChange())
		return
	}
	sess := a.gridSession()
	table := plan.Table
	started := time.Now()
	a.edit.Busy.Set(true)
	a.resultChanged()
	app.LogInfo("write", "commit start", "table", table, "ops", len(ops))
	done := func(err error) {
		a.edit.Busy.Set(false)
		a.setDialogFlag(&a.edit.PreviewOpen, false)
		app.LogInfo("write", "commit done", "table", table, "ops", len(ops),
			"dur_ms", time.Since(started).Milliseconds(), "ok", err == nil)
		if err != nil {
			a.setEditStatus("")
			a.gridErr(locales.EditCommitFailed(app.ErrorText(err)))
			app.LogWarn("write", "commit failed", "err", err.Error())
			a.resultChanged()
			return
		}
		es.Clear()
		a.gridErr("")
		a.grid.editKey = ""
		a.refreshGrid(func() { a.setEditStatus(locales.EditCommitOK()) })
		a.resultChanged()
	}
	var applyErr error
	a.runBackground(func() {
		applyErr = a.applyOps(sess, table, ops)
	}, func() {
		done(applyErr)
	})
}

// refreshResult 重跑最近一次语句（刷新结果，保持排序/筛选与分页状态）。
// onDone 在结果回投并更新状态后调用，可为 nil。
func (a *root) refreshResult(onDone func()) {
	sql := a.gridSQL()
	sess := a.gridSession()
	if sql == "" || sess == nil {
		if onDone != nil {
			onDone()
		}
		return
	}
	id := a.gridRuntimeID()
	rt := a.runtimeFor(id)
	rt.SetPageSize(a.settings.ResultPrefs.PageSize)
	rt.SetOnDone(func(res *engine.QueryResult, errMsg string, dur time.Duration) {
		apply := func() {
			a.endRefreshing(rt, res != nil && res.IsQuery)
			a.recordPageState(id, sql, res)
			a.grid.editKey = ""
			a.refreshStmtMarks()
			if onDone != nil {
				onDone()
			}
		}
		a.postUI(apply)
	})
	a.markRefreshing(rt, a.grid)
	if !rt.Run(sess, sql) {
		a.endRefreshing(rt, false)
	}
}

// editCellModal 渲染单元格编辑弹窗；尺寸与查看弹窗一致，长文本用多行编辑器。
func (a *root) editCellModal() {
	c := ui.Current()
	ui.Dialog(a.dialogFlag(&a.edit.CellOpen), func(panel ui.Element) {
		// 与查看弹窗一样：面板尺寸走信号，拖拽手柄才能实时改大小。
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
		pos := locales.EditRowPos(a.edit.CellRow + 1)
		if a.edit.CellRow < 0 {
			pos = locales.EditNewRowPos(-a.edit.CellRow)
		}
		ui.Text(locales.EditCellTitle(a.grid.plan.Columns[a.edit.CellCol], pos)).Style(style.FontWeight(style.Bold))
		// 用代码编辑器而不是 TextArea：它的滚动条可以按住拖动，长文本也能跟随光标。
		if a.edit.CellEditor != nil {
			a.cellEditorView(locales.EditCellTitle(a.grid.plan.Columns[a.edit.CellCol], pos))
		}
		ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
			ui.Button(locales.CommonCancel()).OnClick(func() {
				a.setDialogFlag(&a.edit.CellOpen, false)
			})
			ui.Button(locales.SetNull()).OnClick(func() {
				a.setCellEdit(a.edit.CellRow, a.edit.CellCol, nil)
				a.setDialogFlag(&a.edit.CellOpen, false)
			})
			ui.PrimaryButton(locales.CommonSave()).OnClick(func() {
				text := a.edit.CellText
				if st := a.edit.CellEditor; st != nil && st.Buffer != nil {
					text = st.Buffer.String()
				}
				a.commitCellEdit(a.edit.CellRow, a.edit.CellCol, text)
				a.setDialogFlag(&a.edit.CellOpen, false)
			})
		})
		a.cellModalGrip(panel)
	})
}

// cellEditorView 挂载编辑弹窗里的多行编辑器。弹窗层可能被重建，编辑器
// State 和主编辑器一样每次重挂换一份，避免旧清理清空新挂载的 Context。
func (a *root) cellEditorView(label string) ui.Element {
	st := a.edit.CellEditor
	var sels []myeditor.Selection
	var scrollX float32
	var scrollY float64
	focused := false
	if a.edit.CellEditorMounted {
		old := st
		_ = ui.Untrack(func() bool {
			sels = old.Selections()
			scrollX, scrollY = old.ScrollX(), old.ScrollY()
			focused = old.Focused()
			return true
		})
		st = cloneEditorState(old)
		a.edit.CellEditor = st
	}
	a.edit.CellEditorMounted = true
	ui.OnCleanup(func() {
		if a.edit.CellEditor == st {
			a.edit.CellEditorMounted = false
		}
	})
	el := myeditor.View(st).Label(label).Style(style.Grow(1), style.Width(style.Fill)).AutoFocus()
	if len(sels) > 0 || scrollX != 0 || scrollY != 0 || focused {
		ui.Current().Post(func() {
			if len(sels) > 0 {
				st.SetSelections(sels...)
			}
			st.SetScrollX(scrollX)
			st.SetScrollY(scrollY)
			if focused {
				el.Focus(ui.FocusOptions{PreventScroll: true})
			}
		})
	}
	return el
}

// previewModal 渲染提交预览。
func (a *root) previewModal() {
	ui.Dialog(a.dialogFlag(&a.edit.PreviewOpen), func(panel ui.Element) {
		ui.Text(locales.EditPreviewTitle(len(a.edit.PreviewLines))).Style(style.FontWeight(style.Bold))
		ui.ScrollView().Style(style.Overflow(style.ScrollBoth), style.Height(320)).Children(func() {
			ui.Text(strings.Join(a.edit.PreviewLines, "\n")).Style(style.Font("monospace"), style.FontSize(12))
		})
		ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
			cancel := func() { a.setDialogFlag(&a.edit.PreviewOpen, false) }
			ui.Show(a.edit.Busy, func() {
				ui.Button(locales.CommonCancel()).Disabled(true).OnClick(cancel)
				btn := ui.PrimaryButton("").Disabled(true)
				btn.Label(locales.EditCommitting())
				btn.Children(func() {
					ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
						ui.Spinner()
						ui.Text(locales.EditCommitting())
					})
				})
			}, func() {
				ui.Button(locales.CommonCancel()).OnClick(cancel)
				ui.PrimaryButton(locales.EditConfirmCommit()).OnClick(func() {
					a.applyConfirmedEdits()
				})
			})
		})
	})
}

// parseCellText 按列类型解析编辑框文本：数字列得到数字、文本列永远得到字符串
// （TEXT 列里输入 123 不该变成数字）、布尔列认 true/false/0/1，时间列保留原文
// 由提交时的按列规范化处理。"NULL" 视为 NULL。
//
// 列类型来自表的 DDL，而不是用户输入的样子——这是写回 SQL 时类型正确的要点。
func (a *root) parseCellText(col int, text string) any {
	if text == "NULL" {
		return nil
	}
	if a.grid.plan != nil && col >= 0 && col < len(a.grid.plan.Types) {
		return app.InputValue(a.grid.plan.Types[col], text)
	}
	return parseEditValue(text)
}

// sameCell 比较两格的值是否等价：先各自按列类型规范化，再比较。
// 否则 SQLite 的 BOOLEAN 存成整数时，原值 1 与编辑框解析出的 true 会被当成“变了”。
func (a *root) sameCell(col int, x, y any) bool {
	if a.grid.plan == nil || col < 0 || col >= len(a.grid.plan.Columns) {
		return app.EqualCell(x, y)
	}
	dbType := ""
	if col < len(a.grid.plan.Types) {
		dbType = a.grid.plan.Types[col]
	}
	cx, errX := app.CoerceValue(a.gridKind(), dbType, x)
	cy, errY := app.CoerceValue(a.gridKind(), dbType, y)
	if errX != nil || errY != nil {
		return app.EqualCell(x, y)
	}
	return app.EqualCell(cx, cy)
}

// cellTextError 在提交前按列类型试算一次；不合法（数字列里的 abc、NOT NULL 列
// 的空白）就当场提示，而不是等预览/数据库报错。
func (a *root) cellTextError(col int, v any) string {
	if a.grid.plan == nil || col < 0 || col >= len(a.grid.plan.Columns) {
		return ""
	}
	dbType := ""
	if col < len(a.grid.plan.Types) {
		dbType = a.grid.plan.Types[col]
	}
	if _, err := app.CoerceValue(a.gridKind(), dbType, v); err != nil {
		return locales.EditInvalidValue(a.grid.plan.Columns[col], dbType, fmt.Sprint(v))
	}
	return ""
}

// parseEditValue 把输入的文本变成值：整串是数字才数字，否则字符串；"NULL" 视为 NULL。
// 没有列类型信息时的兜底（例如没有编辑计划的场景）。
// 必须用 strconv 而不是 fmt.Sscan：Sscan 会把 "2026-10-09 19:17:45" 只解析出开头的 2026。
func parseEditValue(s string) any {
	if s == "NULL" {
		return nil
	}
	t := strings.TrimSpace(s)
	if n, err := strconv.ParseInt(t, 10, 64); err == nil {
		return n
	}
	if f, err := strconv.ParseFloat(t, 64); err == nil {
		return f
	}
	return s
}

// editToolbar 渲染写操作按钮；只读时禁用并显示原因。
func (a *root) editToolbar(r *engine.QueryResult) {
	es := a.editSet()
	n := es.Count()
	editable := a.grid.plan != nil
	if editable {
		iconButtonPlain(iconSquarePen, locales.EditCurrentCell(), style.Transparent).OnClick(func() {
			a.beginEditCurrent(r)
		})
		iconButtonPlain(iconPlus, locales.EditAddRow(), style.Transparent).OnClick(func() {
			a.addInsertRow(r)
		})
		iconButtonPlain(iconMinus, locales.EditDeleteRow(), style.Palette.Danger).
			Disabled(len(a.rowsForPlan()) == 0 && len(es.Inserts) == 0).OnClick(func() {
			a.deleteSelectedRow(r)
		})
		// 没有待提交改动时撤销/提交没有意义：只在真正改过数据后出现。
		if n > 0 {
			busy := a.edit.Busy.Peek()
			iconButtonPlain(iconUndo, locales.EditUndoChanges(), style.Transparent).Disabled(busy).OnClick(func() {
				a.editSet().Clear()
				a.grid.editKey = ""
				a.resultChanged()
			})
			if busy {
				ui.Spinner()
				ui.Text(locales.EditCommitting()).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			} else {
				iconButtonPlain(iconCheck, locales.EditCommitN(n), style.Palette.Accent).OnClick(func() {
					a.commitEdits()
				})
			}
		}
	} else if a.grid.readonly != "" {
		ui.Text(locales.EditReadonlyPrefix(a.grid.readonly)).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
	}
}

// inlineEditMaxRunes 是行内编辑的上限；超过或含换行就改用弹窗。
const inlineEditMaxRunes = 60

// inlineEditable 报告内容是否短到适合直接在表格里编辑。
func inlineEditable(text string) bool {
	return !strings.ContainsAny(text, "\r\n") && utf8.RuneCountInString(text) <= inlineEditMaxRunes
}

// editTextFor 是编辑框的预填文本：NULL 显示为空（不能把 "NULL" 当成可编辑内容），
// 其余值沿用结果的显示格式。
func editTextFor(kind string, r *engine.QueryResult, col int, v any) string {
	if v == nil {
		return ""
	}
	return cellStringFor(kind, r, col, v)
}

// beginEditAt 按内容长度选择行内编辑或弹窗编辑。
// row >= 0 是结果行下标；row < 0 表示新增行，编号为 -row-1。
func (a *root) beginEditAt(r *engine.QueryResult, row, col int) {
	defer a.resultChanged()
	if a.grid.plan == nil || col < 0 || col >= len(a.grid.plan.Editable) {
		if a.grid.readonly != "" {
			a.gridErr(locales.EditReadonlyPrefix(a.grid.readonly))
		}
		return
	}
	if row >= 0 && !a.grid.plan.Editable[col] {
		a.gridErr(locales.EditPkReadonly())
		return
	}
	kind := a.gridKind()
	var text string
	if row < 0 {
		idx := -row - 1
		if idx < 0 || idx >= len(a.editSet().Inserts) {
			return
		}
		if v, ok := a.editSet().Inserts[idx][col]; ok {
			text = editTextFor(kind, r, col, v)
		}
	} else {
		if r == nil || row >= len(r.Rows) {
			return
		}
		text = editTextFor(kind, r, col, cellValueOf(r, row, col))
		if pending, ok := a.editSet().Cells[app.CellKey{Row: row, Col: col}]; ok {
			text = editTextFor(kind, r, col, pending)
		}
	}
	if a.edit.InlineOn {
		a.stopInlineEdit()
	}
	if inlineEditable(text) {
		a.startInlineEdit(row, col, text)
		return
	}
	a.edit.CellRow, a.edit.CellCol, a.edit.CellText = row, col, text
	a.fitCellModal(text, false)
	// 编辑弹窗不用内容自适应出来的窄长比例，给一个更舒服的起点。
	a.cellView.ModalW = max(a.cellView.ModalW, 900)
	a.cellView.ModalH = max(a.cellView.ModalH, 560)
	a.edit.CellEditorMounted = false
	a.edit.CellEditor = &myeditor.State{
		Buffer:          myeditor.NewBuffer(text),
		LineNumbers:     myeditor.LineNumbersOff,
		NoFolding:       true,
		NoAutoClose:     true,
		SoftWrap:        true,
		NoIndentGuides:  true,
		NoScrollPastEnd: true,
	}
	a.setDialogFlag(&a.edit.CellOpen, true)
}

// startInlineEdit 进入表格内联编辑（短内容）。时间列的单元格另外准备一个
// 日期/时间选择浮层，输入框照旧可以直接改文本。
func (a *root) startInlineEdit(row, col int, text string) {
	if app.DebugEnabled() {
		app.LogDebug("write", "inline edit start", "row", row, "col", col, "text_len", len(text))
	}
	a.edit.InlineOn, a.edit.InlineRow, a.edit.InlineCol = true, row, col
	a.edit.InlineText.Set(text)
	a.edit.InlineHadFocus = false
	if shape := a.columnTimeShape(col); shape != app.TimeShapeNone {
		a.startInlinePick(text, shape)
	} else {
		a.stopInlinePick()
	}
}

// stopInlineEdit 退出内联编辑，不提交。
func (a *root) stopInlineEdit() {
	defer a.resultChanged()
	if app.DebugEnabled() {
		app.LogDebug("write", "inline edit stop", "row", a.edit.InlineRow, "col", a.edit.InlineCol)
	}
	a.edit.InlineOn = false
	a.edit.InlineRow, a.edit.InlineCol = -1, -1
	a.edit.InlineText.Set("")
	a.edit.InlineHadFocus = false
	a.stopInlinePick()
}

// commitCellEdit 把编辑框文本写进待提交改动：
// 与当前值相同就什么都不改（NULL 格打开再保存不会产生空改动）；改回数据库原值则撤掉改动。
// 新增行没有“原值”：空文本表示该列走库默认，其余文本按普通值解析。
func (a *root) commitCellEdit(row, col int, text string) {
	if col < 0 || a.grid.plan == nil || col >= len(a.grid.plan.Columns) {
		return
	}
	if row >= 0 && !a.grid.plan.Editable[col] {
		return
	}
	if row < 0 {
		idx := -row - 1
		if idx < 0 || idx >= len(a.editSet().Inserts) {
			return
		}
		if strings.TrimSpace(text) == "" {
			a.editSet().ClearInsertCell(idx, col)
			return
		}
		next := a.parseCellText(col, text)
		if msg := a.cellTextError(col, next); msg != "" {
			a.gridErr(msg)
			return
		}
		a.setCellEdit(row, col, next)
		return
	}
	cur := a.editCellValue(row, col)
	next := a.parseCellText(col, text)
	if cur == nil && text == "" {
		next = nil
	}
	if msg := a.cellTextError(col, next); msg != "" {
		a.gridErr(msg)
		return
	}
	if a.sameCell(col, cur, next) {
		return
	}
	if a.sameCell(col, next, cellValueOf(a.gridRuntime().Result(), row, col)) {
		a.editSet().ClearCell(row, col)
		a.resultChanged()
		return
	}
	a.setCellEdit(row, col, next)
}

// editCellValue 返回某格当前生效的值（优先本地待提交改动）。
func (a *root) editCellValue(row, col int) any {
	if row < 0 {
		idx := -row - 1
		if v, ok := a.editSet().Inserts[idx][col]; ok {
			return v
		}
		return nil
	}
	if pending, ok := a.editSet().Cells[app.CellKey{Row: row, Col: col}]; ok {
		return pending
	}
	return cellValueOf(a.gridRuntime().Result(), row, col)
}

// commitInlineEdit 把内联编辑写进待提交改动。
func (a *root) commitInlineEdit() {
	defer a.resultChanged()
	a.commitCellEdit(a.edit.InlineRow, a.edit.InlineCol, a.edit.InlineText.Peek())
	a.stopInlineEdit()
}

// inlineCellEditor 在结果表格的单元格里渲染输入框：Enter/失焦提交，Escape 取消。
// 输入框绝对定位铺满单元格的边框盒（Insets 相对表格单元格的 padding box），
// 不吃单元格的行内边距，字号与字体跟随结果区设置，内容才不会被裁得看不清。
func (a *root) inlineCellEditor() {
	// 水平内边距与 table 单元格一致（减去输入框 1px 边框），文字不跳位。
	// 时间列在右侧留一条给日历按钮，输入框仍然铺满其余部分。
	c := ui.Current()
	padX := max(themeOf(c).Space(2.5)-1, 0)
	right := float32(0)
	if a.edit.PickShape != app.TimeShapeNone {
		right = inlinePickButtonW
	}
	in := ui.TextInput(a.edit.InlineText)
	in.Style(style.Position(style.Absolute), style.Left(0), style.Right(right), style.Top(0), style.Bottom(0), style.Radius(0), style.Padding(0, padX))
	if !a.edit.InlineHadFocus {
		in.Focus()
	}
	if in.Focused() {
		a.edit.InlineHadFocus = true
	}
	if a.edit.PickShape != app.TimeShapeNone {
		a.inlinePickButton()
	}
	in.OnSubmit(func() { a.commitInlineEdit() })
	in.OnKey(func(ev ui.KeyEvent) bool {
		if ev.Key == ui.KeyEscape {
			a.stopInlineEdit()
			return true
		}
		return false
	})
	in.OnFocusLeave(func() {
		if !a.edit.PickOpen.Peek() {
			a.commitInlineEdit()
		}
	})
}

// beginEditCurrent 打开「编辑格」（当前选中单元格），按内容长度选择行内/弹窗。
func (a *root) beginEditCurrent(r *engine.QueryResult) {
	col := a.cursorDataCol(r)
	dataRows := len(a.grid.view.apply(r))
	row := a.displayToResult(r, a.grid.row)
	if a.grid.row >= dataRows {
		row = -1 - (a.grid.row - dataRows)
	}
	a.beginEditAt(r, row, col)
}

func cellValueOf(r *engine.QueryResult, row, col int) any {
	if r == nil || row < 0 || row >= len(r.Rows) || col < 0 || col >= len(r.Rows[row]) {
		return nil
	}
	return r.Rows[row][col]
}
