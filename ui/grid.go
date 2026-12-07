package ui

import (
	my "github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
)

// TODO(mygo 1.0): legacyListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
// TODO(mygo 1.0): ui.Selection is gone: a multiple selection is a *ui.Set[K] (ui.NewSet[K]()) given to the collection's .SelectMany, one row a *ui.Signal[K] given to .Select
// gridState 是一块结果网格的界面状态。控制台与每个表视图标签各自持有一份，
// 切换标签只换 root.grid 指针，不再逐字段 stash/load。
type gridState struct {
	state      legacyListState
	sel        legacySelection[int]
	row        int
	chosen     *my.Set[int]
	cells      *my.Signal[my.ColumnRange]
	table      *my.TableElement[int, int]
	layout     *my.Signal[my.TableLayout]
	hscroll    *my.ScrollState
	view       *resultView
	last       *engine.QueryResult
	widthsFor  *engine.QueryResult
	widths     []float32
	widthsCols []string // widths 对应的列名，刷新时据此判断能否沿用
	keepWidths bool     // 本次刷新沿用刷新前的列宽，避免列横向跳动
	editKey    string
	plan       *app.EditPlan
	readonly   string

	filterOpen bool
	filterCol  int
	filterText string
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
}

func (g *gridState) cellSelected(row, col int, id string) bool {
	if g.chosen == nil || !g.chosen.PeekHas(row) {
		return false
	}
	rng := g.cells.Peek()
	if rng == (my.ColumnRange{}) {
		rng = g.state.Cells
	}
	if rng.All {
		return true
	}
	if id == "" {
		return true
	}
	ids := []string{rng.Anchor, rng.Cursor}
	return ids[0] == id || ids[1] == id
}

func (g *gridState) emphasized() bool { return g.chosen != nil && g.chosen.PeekLen() > 0 }

func (g *gridState) scrollToRow(row int) {
	if g.table != nil {
		g.table.Rows.ScrollTo(row, 0)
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
	t, _ := a.tabs.TempTabs[id].(*viewerTab)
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
