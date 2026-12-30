package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

// viewerPage 是表视图标签的三个子页。
type viewerPage int

const (
	viewerData viewerPage = iota
	viewerStructure
	viewerDDL
)

// viewerRuntimeID 是表视图网格状态的桶键（与控制台运行态 id 区分开）。
func viewerRuntimeID(id string) string { return "vw:" + id }

// viewerQuery 是数据页的查询状态。
type viewerQuery struct {
	whereIn string         // 输入中的条件
	where   string         // 已应用的条件
	sortBy  []ui.SortOrder // 服务端 ORDER BY（列名）
	offset  int            // 分页偏移
	loading bool
	err     string
	sql     string // 当前结果对应的 SQL（编辑计划用）
}

// viewerTab 是一个临时的表/视图浏览标签：不落盘，应用退出即丢。
// 同一个 (connID, schema, name, kind) 只有一个标签，重复双击只激活已有标签。
type viewerTab struct {
	id     string
	connID string
	schema string
	obj    engine.DBObject

	page     viewerPage
	pageSig  *ui.Signal[int]
	whereSig *ui.Signal[string]
	rt       *app.Console // 数据页的独立运行态（进度/停止/结果都复用它）
	grid     *gridState

	query viewerQuery
	seq   uint64 // 请求轮次：刷新/翻页后旧结果作废

	cols        []engine.Column
	colsErr     string
	colsLoading bool

	idx        []engine.Index
	idxErr     string
	idxLoading bool

	ddl        string
	ddlErr     string
	ddlLoading bool
	ddlView    *myeditor.State
}

// tempID/tempConnID 实现 tempTab；键查看器将来同样实现这两个方法。
func (t *viewerTab) tempID() string     { return t.id }
func (t *viewerTab) tempConnID() string { return t.connID }

// viewerTabID 是表视图标签的稳定 id。
func viewerTabID(connID, schema string, o engine.DBObject) string {
	return connID + "|" + schema + "|" + o.Name + "|" + kindKey(o.Kind)
}

// openViewerTab 打开（或激活）一个表/视图浏览标签。
func (a *root) openViewerTab(p app.ConnProfile, o engine.DBObject) {
	defer a.tabsChanged()
	if o.Kind != engine.ObjectTable && o.Kind != engine.ObjectView && o.Kind != engine.ObjectMaterializedView {
		return
	}
	id := viewerTabID(p.ID, o.Schema, o)
	if a.tabs.TempTabs == nil {
		a.tabs.TempTabs = map[string]tempTab{}
	}
	t := a.viewerByID(id)
	if t == nil {
		t = &viewerTab{
			id: id, connID: p.ID, schema: o.Schema, obj: o,
			page: viewerData, pageSig: ui.NewSignal(int(viewerData)),
			grid: newGridState(),
		}
		a.tabs.TempTabs[id] = t
		a.tabs.TempOrder = append(a.tabs.TempOrder, id)
		app.LogInfo("catalog", "viewer open", "conn", p.Name, "object", o.Name)
	}
	a.activateViewer(id)
}

// activateViewer 切到表视图标签：只把当前网格指针切到该标签自己的状态。
func (a *root) activateViewer(id string) {
	defer a.tabsChanged()
	defer a.resultChanged()
	t := a.viewerByID(id)
	if t == nil {
		return
	}
	if a.tabs.ActiveTemp == id {
		a.ensureViewerPage(t)
		return
	}
	if a.activeViewerTab() == nil {
		if err := a.flushActive(); err != nil {
			a.externalFlushFailed(err)
			return
		}
		a.tabs.ConsoleGrid = a.grid
	}
	a.tabs.ActiveTemp = id
	if t.grid == nil {
		t.grid = newGridState()
	}
	a.grid = t.grid
	a.stopInlineEdit()
	if r := a.gridRuntimeResult(t); r != nil {
		a.resetGridSelection(r)
	}
	a.edit.CellOpen, a.edit.PreviewOpen = false, false
	a.setDialogFlag(&a.grid.filterOpen, false)
	a.touchConsoleMRU(viewerRuntimeID(id))
	a.ensureViewerPage(t)
}

// leaveViewer 离开表视图回到控制台（换回控制台自己的网格指针）。
func (a *root) leaveViewer() {
	if a.tabs.ActiveTemp == "" {
		return
	}
	a.tabs.ActiveTemp = ""
	if a.tabs.ConsoleGrid == nil {
		a.tabs.ConsoleGrid = newGridState()
	}
	a.grid = a.tabs.ConsoleGrid
	a.stopInlineEdit()
	a.edit.CellOpen, a.edit.PreviewOpen = false, false
	a.setDialogFlag(&a.grid.filterOpen, false)
}

// closeViewerTab 关闭一个表视图标签；关的是当前标签时回落到控制台。
func (a *root) closeViewerTab(id string) {
	defer a.tabsChanged()
	t := a.viewerByID(id)
	if t == nil {
		return
	}
	if t.rt != nil {
		t.rt.Cancel()
	}
	delete(a.tabs.TempTabs, id)
	delete(a.edit.Sets, viewerRuntimeID(id))
	for i, v := range a.tabs.TempOrder {
		if v == id {
			a.tabs.TempOrder = append(a.tabs.TempOrder[:i], a.tabs.TempOrder[i+1:]...)
			break
		}
	}
	if a.tabs.ActiveTemp == id {
		a.tabs.ActiveTemp = ""
		if a.tabs.ConsoleGrid == nil {
			a.tabs.ConsoleGrid = newGridState()
		}
		a.grid = a.tabs.ConsoleGrid
	}
	app.LogInfo("catalog", "viewer close", "object", t.obj.Name)
}

// closeViewersOf 关掉某数据源的全部临时标签（删连接/同步刷新时用）。
func (a *root) closeViewersOf(connID string) {
	defer a.tabsChanged()
	for _, id := range append([]string(nil), a.tabs.TempOrder...) {
		if t := a.viewerByID(id); t != nil && t.connID == connID {
			a.closeViewerTab(id)
		}
		if t := a.dbByID(id); t != nil && t.connID == connID {
			a.closeDBTab(id)
		}
		if t := a.monitorByID(id); t != nil && t.connID == connID {
			a.closeMonitorTabID(id)
		}
	}
}

// viewerKind 返回表视图数据源的种类（引用符/格式化用）。
func (a *root) viewerKind(t *viewerTab) string {
	if k := a.connKindOf(t.connID); k != "" {
		return k
	}
	return "sqlite"
}

// viewerSQL 拼数据页的查询；withLimit=false 时给复制/带走用（不带分页）。
func (a *root) viewerSQL(t *viewerTab, withLimit bool) (string, error) {
	kind := a.viewerKind(t)
	q := "SELECT * FROM " + qualifiedName(kind, t.obj)
	if w := strings.TrimSpace(t.query.where); w != "" {
		q += " WHERE " + w
	}
	if len(t.query.sortBy) > 0 {
		var order []string
		for _, s := range t.query.sortBy {
			o := app.QuoteIdent(kind, s.Column)
			if s.Descending {
				o += " DESC"
			}
			order = append(order, o)
		}
		q += " ORDER BY " + strings.Join(order, ", ")
	}
	if withLimit {
		size := a.settings.ResultPrefs.PageSize
		if size <= 0 {
			size = app.DefaultResultPageSize
		}
		q += fmt.Sprintf(" LIMIT %d OFFSET %d", size, max(t.query.offset, 0))
	}
	// WHERE 是用户输入的片段：拼好后必须仍是一条语句，挡住 `;` 追加语句。
	if n := len(app.SplitStatements(q)); n != 1 {
		return "", errors.New(locales.ViewerWhereInvalid())
	}
	return q, nil
}

// ensureViewerPage 在子页第一次打开时按需加载数据/结构/DDL。
func (a *root) ensureViewerPage(t *viewerTab) {
	switch t.page {
	case viewerData:
		a.ensureViewerData(t)
	case viewerStructure:
		a.viewerLoadColumns(t)
		a.viewerLoadIndexes(t)
	case viewerDDL:
		a.viewerLoadDDL(t)
	}
}

// ensureViewerData 保证连着数据源并读到数据页内容。
func (a *root) ensureViewerData(t *viewerTab) {
	if t.rt != nil && (t.rt.Running() || t.rt.Result() != nil) {
		return
	}
	if t.query.loading {
		return
	}
	a.ensureViewerSession(t, func() { a.viewerReload(t, nil) })
}

// ensureViewerSession 保证该标签的数据源连着；没连就后台连（失败会 toast）。
func (a *root) ensureViewerSession(t *viewerTab, then func()) {
	if a.sessionFor(t.connID) != nil {
		then()
		return
	}
	p, ok := a.store.Get(t.connID)
	if !ok {
		t.query.err = locales.RunConnDeleted()
		return
	}
	t.query.loading = true
	a.connectAsync(p, func(err error) {
		if a.tabs.TempTabs[t.id] != t {
			return
		}
		t.query.loading = false
		if err != nil {
			t.query.err = app.ErrorText(err)
			return
		}
		then()
	})
}

// viewerReload 重新执行数据页查询；after 在结果回投后调用（可为 nil）。
func (a *root) viewerReload(t *viewerTab, after func()) {
	if a.tabs.TempTabs[t.id] != t {
		return
	}
	if t.rt != nil && t.rt.Running() {
		return // 上一次还没结束，别把它顶掉
	}
	sql, err := a.viewerSQL(t, true)
	if err != nil {
		t.query.loading = false
		t.query.err = err.Error()
		a.toastError(err.Error())
		return
	}
	sess := a.sessionFor(t.connID)
	if sess == nil {
		a.ensureViewerSession(t, func() { a.viewerReload(t, after) })
		return
	}
	if t.rt == nil {
		t.rt = a.newConsole()
	}
	t.seq++
	seq := t.seq
	t.query.sql = sql
	t.query.loading, t.query.err = true, ""
	size := a.settings.ResultPrefs.PageSize
	if size <= 0 {
		size = app.DefaultResultPageSize
	}
	t.rt.SetPageSize(size)
	t.rt.SetOnDone(func(_ *engine.QueryResult, errMsg string, _ time.Duration) {
		apply := func() {
			a.endRefreshing(t.rt, errMsg == "")
			if a.tabs.TempTabs[t.id] != t || seq != t.seq {
				return
			}
			t.query.loading = false
			t.query.err = errMsg
			if errMsg != "" {
				// 查询失败只弹浮窗，保留上一份结果与工具条，不让错误占满数据页。
				a.toastError(errMsg)
			}
			if a.viewerActive() && a.tabs.ActiveTemp == t.id {
				a.grid.editKey = "" // 结果变了，可编辑计划重算
				// 无窗口（headless 测试）时回调在 Console goroutine 上，
				// 不写 reactive 信号；下一次激活/渲染由测试辅助同步。
				if a.hasWindow() {
					if r := a.gridRuntimeResult(t); r != nil {
						a.resetGridSelection(r)
					}
				}
			}
			if after != nil {
				after()
			}
		}
		a.postUI(apply)
	})
	timeout := a.viewerQueryTimeout(t)
	a.markRefreshing(t.rt, t.grid)
	if !t.rt.RunTimeout(sess, sql, timeout) {
		a.endRefreshing(t.rt, false)
		t.query.loading = false
		t.query.err = locales.ViewerStartFailed()
	}
}

// viewerQueryTimeout 返回该数据源配置的查询超时（0 = 运行态默认 30s）。
func (a *root) viewerQueryTimeout(t *viewerTab) time.Duration {
	if a.store == nil {
		return 0
	}
	if p, ok := a.store.Get(t.connID); ok && p.QueryTimeout > 0 {
		return time.Duration(p.QueryTimeout) * time.Second
	}
	return 0
}

// refreshGrid 在提交改动/刷新后重跑当前网格（控制台或表视图）。
func (a *root) refreshGrid(after func()) {
	if t := a.activeViewerTab(); t != nil {
		a.viewerReload(t, after)
		return
	}
	a.refreshResult(after)
}

// viewerLoadColumns 读字段清单（结构页）。
func (a *root) viewerLoadColumns(t *viewerTab) {
	if t.cols != nil || t.colsLoading {
		return
	}
	sess := a.sessionFor(t.connID)
	if sess == nil {
		a.ensureViewerSession(t, func() { a.viewerLoadColumns(t) })
		return
	}
	if !sess.Caps().Has(engine.CapColumns) {
		t.colsErr = locales.ViewerColumnsUnsupported()
		return
	}
	t.colsLoading = true
	load := func() ([]engine.Column, error) {
		ctx, cancel := context.WithTimeout(context.Background(), openTimeout)
		defer cancel()
		cols, err := engine.ColumnsOf(ctx, sess, metadataSchema(t.schema, t.obj), t.obj.Name)
		if errors.Is(err, engine.ErrUnsupported) {
			return nil, nil
		}
		return cols, err
	}
	done := func(cols []engine.Column, err error) {
		t.colsLoading = false
		if a.tabs.TempTabs[t.id] != t {
			return
		}
		if err != nil {
			t.colsErr = app.ErrorText(err)
			return
		}
		t.cols = cols
	}
	var (
		cols []engine.Column
		err  error
	)
	a.runBackground(func() {
		cols, err = load()
	}, func() {
		done(cols, err)
	})
}

// viewerLoadIndexes 读索引清单（结构页）。
func (a *root) viewerLoadIndexes(t *viewerTab) {
	if t.idx != nil || t.idxLoading {
		return
	}
	sess := a.sessionFor(t.connID)
	if sess == nil {
		a.ensureViewerSession(t, func() { a.viewerLoadIndexes(t) })
		return
	}
	if !sess.Caps().Has(engine.CapIndexes) {
		t.idxErr = locales.ViewerIndexesUnsupported()
		return
	}
	t.idxLoading = true
	load := func() ([]engine.Index, error) {
		ctx, cancel := context.WithTimeout(context.Background(), openTimeout)
		defer cancel()
		idx, err := engine.IndexesOf(ctx, sess, metadataSchema(t.schema, t.obj), t.obj.Name)
		if errors.Is(err, engine.ErrUnsupported) {
			return nil, nil
		}
		return idx, err
	}
	done := func(idx []engine.Index, err error) {
		t.idxLoading = false
		if a.tabs.TempTabs[t.id] != t {
			return
		}
		if err != nil {
			t.idxErr = app.ErrorText(err)
			return
		}
		if idx == nil {
			idx = []engine.Index{}
		}
		t.idx = idx
	}
	var (
		idx []engine.Index
		err error
	)
	a.runBackground(func() {
		idx, err = load()
	}, func() {
		done(idx, err)
	})
}

// viewerLoadDDL 读对象 DDL（与 Ctrl+Q 弹窗同源）。
func (a *root) viewerLoadDDL(t *viewerTab) {
	if t.ddl != "" || t.ddlErr != "" || t.ddlLoading {
		return
	}
	sess := a.sessionFor(t.connID)
	if sess == nil {
		a.ensureViewerSession(t, func() { a.viewerLoadDDL(t) })
		return
	}
	t.ddlLoading = true
	load := func() (string, bool, error) {
		ctx, cancel := context.WithTimeout(context.Background(), openTimeout)
		defer cancel()
		return fetchObjectDDL(ctx, sess, t.obj)
	}
	done := func(ddl string, supported bool, err error) {
		t.ddlLoading = false
		if a.tabs.TempTabs[t.id] != t {
			return
		}
		switch {
		case !supported:
			t.ddlErr = locales.ViewerDDLUnsupported()
		case err != nil:
			t.ddlErr = locales.TreeDDLFailed(app.ErrorText(err))
		default:
			t.ddl = ddl
		}
	}
	var (
		ddl string
		ok  bool
		err error
	)
	a.runBackground(func() {
		ddl, ok, err = load()
	}, func() {
		done(ddl, ok, err)
	})
}

// viewerPane 渲染表视图标签的内容区。
func (a *root) viewerPane() {
	t := a.activeViewerTab()
	if t == nil {
		return
	}
	if t.pageSig == nil {
		t.pageSig = ui.NewSignal(int(t.page))
	}
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Gap(6)).Children(func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Segmented(t.pageSig, locales.ViewerData(), locales.ViewerStructure(), locales.ViewerDDL()).
				OnChange(func() {
					t.page = viewerPage(t.pageSig.Get())
					a.ensureViewerPage(t)
				})
			ui.Spacer()
			if icon := objectKindIcon(t.obj.Kind); icon != nil {
				ui.Icon(icon).Style(style.FontSize(14), style.TextColor(style.Palette.TextMuted))
			}
			label := t.obj.Name
			if t.schema != "" {
				label = t.schema + "." + t.obj.Name
			}
			ui.Text(label).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.SingleLine(true)).
				Tooltip(locales.ViewerTabTooltip(a.connName(t.connID), label))
		})
		ui.DynamicOn(func() [2]int {
			return [2]int{a.resultVersion.Get(), t.pageSig.Get()}
		}, func([2]int) {
			t.page = viewerPage(t.pageSig.Peek())
			switch t.page {
			case viewerData:
				a.viewerDataPage(t)
			case viewerStructure:
				a.viewerStructurePage(t)
			case viewerDDL:
				a.viewerDDLPage(t)
			}
		})
	})
}

// connName 返回数据源展示名（连接已删除时为空）。
func (a *root) connName(connID string) string {
	if a.store == nil {
		return ""
	}
	if p, ok := a.store.Get(connID); ok {
		return p.Name
	}
	return ""
}
