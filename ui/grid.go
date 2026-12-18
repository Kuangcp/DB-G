package ui

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	my "github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
)

// gridState 是一块结果网格的界面状态。控制台与每个表视图标签各自持有一份，
// 切换标签只换 root.grid 指针，不再逐字段 stash/load。
// gridRow 是持久表格的一行：Pos 是显示顺序（行键），Gen 随数据变化递增，
// 让 Table 在数据更新时重建该行的单元格，而表格节点本身（及其横向滚动）不动。
type gridRow struct {
	Pos int
	Gen uint64
}

// gridTableData 是持久表格最近一次同步的数据快照，单元格闭包读取它。
type gridTableData struct {
	result  *engine.QueryResult
	rows    []int
	inserts int
	cols    []my.TableColumn
	locked  bool
}

// tableState 是结果/表视图表格的持久配置：菜单、单元格范围与滚动入口。
type tableState struct {
	scrollTo   func(int, style.Alignment)
	Cells      my.ColumnRange
	HeaderMenu func(*my.Menu, int)
	CellMenu   func(*my.Menu, int, int)
	CellsStyle my.CellsStyle
}

func (t *tableState) ScrollTo(row int, align style.Alignment) {
	if t.scrollTo != nil {
		t.scrollTo(row, align)
	}
}

type gridState struct {
	state       tableState
	row         int
	chosen      *my.Set[int]
	cells       *my.Signal[my.ColumnRange]
	table       *my.TableElement[gridRow, int]
	headerCells map[int]my.Element
	headerIDs   map[int]string
	layout      *my.Signal[my.TableLayout]
	hscroll     *my.ScrollState
	items       *my.Signal[[]gridRow]
	tableSig    *my.Signal[string]
	hidden      *my.Signal[bool]
	tableGen    uint64
	data        gridTableData
	view        *resultView
	last        *engine.QueryResult
	widthsFor   *engine.QueryResult
	widths      []float32
	widthsCols  []string // widths 对应的列名，刷新时据此判断能否沿用
	keepWidths  bool     // 本次刷新沿用刷新前的列宽，避免列横向跳动
	editKey     string
	plan        *app.EditPlan
	readonly    string

	filterOpen bool
	filterCol  int
	filterText *my.Signal[string]

	sortOrders      *my.Signal[[]my.SortOrder]
	quickFilterText *my.Signal[string]
}

// newGridState 返回一块空网格的状态。
func newGridState() *gridState {
	g := &gridState{view: newResultView()}
	g.ensure()
	return g
}

func (g *gridState) ensure() {
	if g.chosen == nil {
		g.chosen = my.NewSet[int]()
	}

	if g.cells == nil {
		g.cells = my.NewSignal(my.ColumnRange{})
	}
	if g.layout == nil {
		g.layout = my.NewSignalFunc(my.TableLayout{}, my.TableLayout.Equal)
	}
	if g.hscroll == nil {
		g.hscroll = my.NewScrollState()
	}
	if g.items == nil {
		g.items = my.NewSignalFunc([]gridRow(nil), slices.Equal)
	}
	if g.tableSig == nil {
		g.tableSig = my.NewSignal("")
	}
	if g.hidden == nil {
		g.hidden = my.NewSignal(true)
	}
	if g.filterText == nil {
		g.filterText = my.NewSignal("")
	}
	if g.sortOrders == nil {
		g.sortOrders = my.NewSignalFunc([]my.SortOrder(nil), slices.Equal)
	}
	if g.quickFilterText == nil {
		g.quickFilterText = my.NewSignal("")
	}
}

// cellSelected 报告某格是否在表选择块里。读取 selected 的响应式状态，
// 单元格文字颜色可以跟着选择变化而不用重建整行。
func (g *gridState) cellSelected(row, col int, id string) bool {
	if g.chosen == nil || !g.chosen.Has(row) {
		return false
	}
	rng := g.cells.Get()
	if rng == (my.ColumnRange{}) {
		rng = g.state.Cells
	}
	if rng.All || id == "" {
		return true
	}
	// 块选中间列的格子同样有 Accent 背景，不能只认锚点/光标两列。
	lo, hi := -1, -1
	for i, c := range g.data.cols {
		switch c.ID {
		case rng.Anchor:
			lo = i
		case rng.Cursor:
			hi = i
		}
	}
	if lo < 0 || hi < 0 {
		return id == rng.Anchor || id == rng.Cursor
	}
	if lo > hi {
		lo, hi = hi, lo
	}
	return col >= lo && col <= hi
}

// syncGridTable 把当前控制台/表视图的结果同步到持久表格：行数据放进 items
// 信号（表格节点不动，横向滚动保持），只有列签名变化才让表格重建。
func (a *root) syncGridTable() {
	g := a.grid
	rt := a.gridRuntime()
	if rt == nil {
		g.hidden.Set(true)
		return
	}
	refreshing := a.isRefreshing(rt)
	r := rt.Result()
	if refreshing {
		if lr := rt.LastResult(); lr != nil {
			r = lr
		}
	}
	visible := r != nil && r.IsQuery && !a.ai.Plan.open
	if rt.Running() && !refreshing {
		visible = false
	}
	if rt.Err() != "" && !refreshing {
		visible = false
	}
	g.hidden.Set(!visible)
	if !visible || r == nil {
		return
	}
	a.ensureEditState(r)
	a.resetGridSelection(r)
	widths := a.columnWidths(r)
	cols := make([]my.TableColumn, 0, len(r.Columns)+1)
	cols = append(cols, my.TableColumn{Title: "#", ID: "#", Width: rowHeaderWidth, Fixed: true, Align: style.End})
	for i, name := range r.Columns {
		cols = append(cols, my.TableColumn{Title: name, ID: name, Width: widths[i], MinWidth: minColumnWidth, Sortable: true})
	}
	g.data = gridTableData{result: r, rows: g.view.apply(r), inserts: len(a.editSet().Inserts), cols: cols, locked: refreshing}
	sig := a.gridRuntimeID() + "\x00" + strings.Join(r.Columns, "\x00")
	if sig != g.tableSig.Peek() {
		g.tableSig.Set(sig)
	}
	g.tableGen++
	gen := g.tableGen
	total := len(g.data.rows) + g.data.inserts
	items := make([]gridRow, total)
	for i := range items {
		items[i] = gridRow{Pos: i, Gen: gen}
	}
	g.items.Set(items)
}

// viewerActive 报告当前展示的是否是表视图标签。
func (a *root) viewerActive() bool {
	return a.activeViewerTab() != nil
}

// viewerByID 从统一临时标签表里取表视图；不存在的返回 nil。
func (a *root) viewerByID(id string) *viewerTab {
	if id == "" {
		return nil
	}
	t, _ := a.tabs.tempTabOf(id).(*viewerTab)
	return t
}

// activeViewerTab 返回当前展示的表视图标签；没有返回 nil。
func (a *root) activeViewerTab() *viewerTab {
	return a.viewerByID(a.tabs.ActiveTemp)
}

// gridRuntime 返回网格展示结果对应的运行态：表视图用它的临时运行态。
func (a *root) gridRuntime() *app.Console {
	if t := a.activeViewerTab(); t != nil {
		if t.rt == nil {
			t.rt = a.newConsole()
		}
		return t.rt
	}
	return a.currentRuntime()
}

// gridRuntimeID 返回网格状态的桶键：控制台用运行态 id，表视图用 "vw:"+标签 id。
func (a *root) gridRuntimeID() string {
	if t := a.activeViewerTab(); t != nil {
		return viewerRuntimeID(t.id)
	}
	return a.currentRuntimeID()
}

// gridSession 返回网格数据所在数据源的会话。
func (a *root) gridSession() engine.Session {
	if t := a.activeViewerTab(); t != nil {
		return a.sessionFor(t.connID)
	}
	return a.activeSession()
}

// gridSQL 返回生成当前结果的 SQL（编辑计划、复制 INSERT 用）。
func (a *root) gridSQL() string {
	if t := a.activeViewerTab(); t != nil {
		return t.query.sql
	}
	return a.tabs.LastExecSQL
}

// gridKind 返回网格数据源的种类（引用符/格式化用）。
func (a *root) gridKind() string {
	if t := a.activeViewerTab(); t != nil {
		if k := a.connKindOf(t.connID); k != "" {
			return k
		}
		return "sqlite"
	}
	return a.connKind()
}

// gridConnID 返回网格数据源的连接 id。
func (a *root) gridConnID() string {
	if t := a.activeViewerTab(); t != nil {
		return t.connID
	}
	return a.activeConsoleConnID()
}

// gridErr 在网格上方提示错误：控制台写顶栏，表视图弹浮窗（顶栏属于控制台）。
func (a *root) gridErr(msg string) {
	if a.viewerActive() {
		if msg != "" {
			a.toastError(msg)
		}
		return
	}
	a.consoleErr = msg
}

// markRefreshing 标记某个运行态正在进行「刷新」：刷新时结果区保留上一份结果
// 直到新结果回来，表节点不拆，横向滚动位置和列布局因此保持不动。
func (a *root) markRefreshing(rt *app.Console, grid *gridState) {
	if rt == nil {
		return
	}
	if a.refreshing == nil {
		a.refreshing = map[*app.Console]*gridState{}
	}
	a.refreshing[rt] = grid
	if grid != nil {
		grid.keepWidths = true
	}
}

// endRefreshing 结束刷新标记。hasResult 为真时保留 keepWidths，让新结果的第一次
// 布局沿用它；刷新失败/放弃则丢掉，免得影响下一次普通查询。
func (a *root) endRefreshing(rt *app.Console, hasResult bool) {
	if rt == nil {
		return
	}
	grid, ok := a.refreshing[rt]
	if !ok {
		return
	}
	if grid != nil && !hasResult {
		grid.keepWidths = false
	}
	delete(a.refreshing, rt)
}

// isRefreshing 报告该运行态是否正在刷新。
func (a *root) isRefreshing(rt *app.Console) bool {
	if rt == nil {
		return false
	}
	_, ok := a.refreshing[rt]
	return ok
}
