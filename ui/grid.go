package ui

import (
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/egoist/mygo/style"
	my "github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
)

// gridState 是一块结果网格的界面状态。控制台与每个表视图标签各自持有一份，
// 切换标签只换 root.grid 指针，不再逐字段 stash/load。
// gridRow 是持久表格的一行：Pos 是显示顺序（行键），其余字段描述该行当前
// 显示内容所依赖的状态。mygo Table 按结构相等判断行是否重挂，所以只有这些
// 字段变化的行会重建单元格，其余行的节点与测量结果保持不变。
type gridRow struct {
	Pos       int
	Row       int    // 结果行下标（新增行 = -1 - 插入行下标）
	Epoch     uint64 // 结果内容/整表改动纪元（翻页、换结果、清空改动）
	EditRev   uint64 // 结果行改动修订号；新增行用插入集合修订号
	InlineCol int    // 0 = 不在行内编辑；否则为列下标 + 1
}

// gridTableData 是持久表格最近一次同步的数据快照，单元格闭包读取它。
type gridTableData struct {
	result     *engine.QueryResult
	rows       []int
	inserts    int
	cols       []my.TableColumn
	timeShapes []app.TimeShape
	locked     bool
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
	rowEpoch    uint64
	// runGen 在每次新的语句执行时递增；结果表签名带上它，列相同的新结果
	// 也会换一张表，避免沿用上一结果的可见行与绘制缓存。
	runGen      uint64
	rowsResult  *engine.QueryResult
	rowsEditSet *app.EditSet
	rowsFont    gridFontKey
	rowsBuf     []gridRow
	data        gridTableData
	view        *resultView
	last        *engine.QueryResult
	widthsFor   *engine.QueryResult
	widths      []float32
	widthsSize  float32  // widths 测量时使用的结果字号；字号变化后缓存失效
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

	// 大结果快速过滤后台计算：同一网格同时只跑一个 worker，期间新请求
	// 合并为 filterNext；filterSeq 原子递增用于让旧 worker 尽快退出。
	filterBusy    *my.Signal[bool]
	filterSeq     atomic.Uint64
	filterRunning bool
	filterNext    *asyncFilterJob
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
		// 行缓冲原地复用；是否通知由调用方比较后决定，不能用切片相等短路。
		g.items = my.NewSignalFunc([]gridRow(nil), func(a, b []gridRow) bool { return false })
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
	if g.filterBusy == nil {
		g.filterBusy = my.NewSignal(false)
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

type gridFontKey struct {
	family string
	size   float32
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
	// 若输入框已有新词但后台过滤还没落地（或有其他视图变化让后台结果失效），
	// 这里同步补上，保证表头排序/翻页/刷新不会吞掉用户刚输入的条件。
	if g.quickFilterText != nil {
		text := g.quickFilterText.Peek()
		if want := normalizeQuickFilter(text); want != g.view.quick {
			a.cancelAsyncFilter(g)
			g.view.setQuickFilter(text)
		}
	}
	widths := a.columnWidths(r)
	cols := make([]my.TableColumn, 0, len(r.Columns)+1)
	cols = append(cols, my.TableColumn{Title: "#", ID: "#", Width: rowHeaderWidth, Fixed: true, Align: style.End})
	for i, name := range r.Columns {
		cols = append(cols, my.TableColumn{Title: name, ID: name, Width: widths[i], MinWidth: minColumnWidth, Sortable: true})
	}
	es := a.editSet()
	displayRows := g.view.apply(r)
	g.data = gridTableData{result: r, rows: displayRows, inserts: len(es.Inserts), cols: cols, timeShapes: resultTimeShapes(r), locked: refreshing}
	sig := a.gridRuntimeID() + "\x00" + strconv.FormatUint(g.runGen, 10) + "\x00" + strings.Join(r.Columns, "\x00")
	if sig != g.tableSig.Peek() {
		g.tableSig.Set(sig)
	}
	a.syncGridRows(g, r, displayRows, es)
}

// syncGridRows 更新持久表格的行模型：按 (结果行号, 结果纪元, 行改动修订号,
// 行内编辑列) 精确标出变化的行，mygo Table 只重挂这些行，其余行的单元格节点
// 保持不动。行缓冲复用，避免每次 resultChanged 都分配 O(行数) 的切片。
func (a *root) syncGridRows(g *gridState, r *engine.QueryResult, displayRows []int, es *app.EditSet) {
	font := gridFontKey{
		family: strings.TrimSpace(a.settings.FontPrefs.Result.Family),
		size:   float32(a.settings.FontPrefs.Result.Size),
	}
	if g.rowsResult != r || g.rowsEditSet != es || g.rowsFont != font {
		g.rowEpoch++
		g.rowsResult, g.rowsEditSet, g.rowsFont = r, es, font
	}
	epoch := g.rowEpoch + es.Epoch()
	inlineOn := a.edit.InlineOn
	inlineRow, inlineCol := a.edit.InlineRow, a.edit.InlineCol
	total := len(displayRows) + len(es.Inserts)
	prev := g.rowsBuf
	prevLen := len(prev)
	changed := total != prevLen
	var items []gridRow
	if cap(prev) >= total {
		items = prev[:total]
	} else {
		items = make([]gridRow, total)
		changed = true
	}
	for pos := range total {
		var nr gridRow
		nr.Pos = pos
		if pos < len(displayRows) {
			ri := displayRows[pos]
			nr.Row = ri
			nr.Epoch = epoch
			nr.EditRev = es.RowRevision(ri)
			if inlineOn && inlineRow == ri && inlineCol >= 0 {
				nr.InlineCol = inlineCol + 1
			}
		} else {
			insIdx := pos - len(displayRows)
			rowKey := -1 - insIdx
			nr.Row = rowKey
			nr.Epoch = epoch
			nr.EditRev = es.InsertRevision()
			if inlineOn && inlineRow == rowKey && inlineCol >= 0 {
				nr.InlineCol = inlineCol + 1
			}
		}
		if pos >= prevLen || items[pos] != nr {
			changed = true
		}
		items[pos] = nr
	}
	g.rowsBuf = items
	if changed {
		g.items.Set(items)
	}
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
