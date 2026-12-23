package ui

import (
	"time"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

// tabKind 是标签条里一行的类型；同一标签条混排控制台与临时标签。
type tabKind uint8

const (
	tabConsole tabKind = iota
	tabViewer
	tabDB
	tabMonitor
	tabResource
	tabTool
	tabGroupHeader
)

// tabStripItem 是标签条的一行。字段保持可比较的扁平类型，
// 让 Store 只唤醒真正变化的行绑定。
type tabStripItem struct {
	Key        string
	Kind       tabKind
	ID         string
	ConnID     string
	GroupKey   string            // 分组键；不分组时为空
	GroupStart bool              // 所在分组的第一个真实标签
	IconKind   string            // 控制台标签/分组头的数据源类型
	ObjectKind engine.ObjectKind // 表视图标签的对象类型
	Icon       *engine.IconSpec  // 工具标签的插件图标；nil = 内置图标
	Title      string
	Sub        string
	ShowSub    bool
	Dirty      bool
	Warn       bool
	Active     bool
	First      bool
}

// tabGroup 是按当前分组方式排好的一组标签；不分组时只有一组且 Label 为空。
type tabGroup struct {
	Key   string
	Label string
	Kind  string
	Items []tabStripItem
}

// tempTab 是控制台之外的临时标签（表视图、DB、监控）。
// 统一的 ActiveTemp/TempOrder 让标签条只有一套激活指针。
type tempTab interface {
	tempID() string
	tempConnID() string
}

// tabsModel 是控制台运行态、标签/工作区视图与结果 tab 的状态。
// 视图通过访问器读它；结构变化由 tabsChanged 驱动，内容变化走 tempVersion。
type tabsModel struct {
	Consoles                map[string]*app.Console // 运行态 id → 执行状态
	ActiveConsole           string
	MRU                     []string           // 最近使用的标签（控制台 id 或 "vw:"+viewerID）
	TempTabs                map[string]tempTab // 临时标签（表视图/DB/监控，只在内存；键视图挂在 DB 页签内部）
	TempOrder               []string           // 临时标签的创建顺序
	ActiveTemp              string             // 非空 = 当前展示的是临时标签
	ConsoleGrid             *gridState         // 控制台自己的结果网格状态
	TabScroll               *ui.ScrollState    // 标签行的横向滚动位置
	TabScrollUntil          time.Time          // 标签行滚动条显示到什么时候（滚完 2 秒后消失）
	TabScrollShown          bool
	TabScrollHeld           bool                      // 本帧标签行滚动条是否可见
	TabScrollHideSeq        uint64                    // 滚动条隐藏定时器的代数（新滚动让旧定时器失效）
	Strip                   *ui.Store[[]tabStripItem] // 标签条的行模型，ForStore 按 Key 保留行
	ScrollShown             *ui.Signal[bool]          // 标签行滚动条可见性，Watch 更新实际滚动条
	PanelSearch             bool                      // 左右布局的标签面板是否展开搜索框
	PanelFilter             *ui.Signal[string]        // 标签面板的搜索关键字
	PanelWidthDirty         bool                      // 分隔线拖动后宽度还没落盘
	PanelWidthSaveAt        time.Time                 // 落盘延迟截止时间（拖动停下再写）
	ResourcePaneWidthDirty  bool
	ResourcePaneWidthSaveAt time.Time
	ResourcePaneWidthInit   bool   // 首次渲染把缺省值写进信号
	ShownTab                string // 上次已经滚动到可视区的活动标签键（避免每帧抢滚动）

	LastVer         map[string]uint64
	LastCaret       [2]int
	LastCaretBytes  [2]int
	CaretBytesValid bool
	LastScroll      int                    // 当前控制台已记下的可视区首行（0 起）
	StmtRuns        []stmtRun              // 当前控制台的结果 tab
	NextTabNo       int                    // 结果编号分配器
	RunsByConsole   map[string]consoleRuns // consoleID → 最近一次的结果 tab
	ActiveStmt      int
	LastExecSQL     string                // 最近一次执行的语句（取更多/复制 INSERT 用）
	PageStates      map[string]*pageState // runtimeID → 分页状态

	Version     *ui.Signal[int] // 标签/工作区结构变化版本
	TempVersion *ui.Signal[int] // 临时标签内容变化版本

	// TreeVersion 只在对象树依赖的模型变化（控制台列表/名称、工作区成员、
	// 资源标签打开状态）时递增；普通标签切换不重建整棵对象树。
	TreeVersion *ui.Signal[int]
	TreeKey     string
}

func newTabsModel() tabsModel {
	return tabsModel{
		Consoles:    map[string]*app.Console{},
		TempTabs:    map[string]tempTab{},
		LastVer:     map[string]uint64{},
		PageStates:  map[string]*pageState{},
		TabScroll:   ui.NewScrollState(),
		Strip:       ui.NewStore([]tabStripItem(nil)),
		ScrollShown: ui.NewSignal(false),
		PanelFilter: ui.NewSignal(""),
		Version:     ui.NewSignal(0),
		TempVersion: ui.NewSignal(0),
		TreeVersion: ui.NewSignal(0),
	}
}

// tempTabOf 返回指定 id 的临时标签；不存在返回 nil。
func (m *tabsModel) tempTabOf(id string) tempTab { return m.TempTabs[id] }

// tempActive 报告当前展示的是否是临时标签。
func (m *tabsModel) tempActive() bool { return m.ActiveTemp != "" }

// syncTabStrip 把当前控制台/临时标签整理成标签条行模型。由 tabsChanged 在
// 结构或活动状态变化时调用；ForStore 按 Key 保留行，只有变化的字段唤醒绑定。
func (a *root) syncTabStrip() {
	if a.tabs.Strip == nil {
		return
	}
	items := a.tabStripRows()
	a.tabs.Strip.Update(func(list *[]tabStripItem) {
		ui.Reconcile(list, items, func(it tabStripItem) string { return it.Key })
	})
}

// tabStripRows 是在标签条里渲染的行：分组模式下每组前插一个分组头。
func (a *root) tabStripRows() []tabStripItem {
	groups := a.groupTabItems(a.collectTabItems())
	total := 0
	for _, g := range groups {
		total += len(g.Items) + 1
	}
	items := make([]tabStripItem, 0, total)
	for _, g := range groups {
		if g.Label == "" {
			items = append(items, g.Items...)
			continue
		}
		items = append(items, tabStripItem{
			Key:      "g:" + g.Key,
			Kind:     tabGroupHeader,
			GroupKey: g.Key,
			IconKind: g.Kind,
			Title:    g.Label,
			First:    len(items) == 0,
		})
		items = append(items, g.Items...)
	}
	return items
}

// groupTabItems 按当前分组设置重排标签：组顺序取首次出现的顺序，组内保持原顺序。
// 不分组时返回单个无标题组，调用方据此跳过组头。
func (a *root) groupTabItems(items []tabStripItem) []tabGroup {
	if len(items) == 0 {
		return nil
	}
	mode := a.tabGroupMode()
	if mode == app.TabGroupNone {
		return []tabGroup{{Items: items}}
	}
	groups := make([]tabGroup, 0, 4)
	index := make(map[string]int, 4)
	for _, it := range items {
		key, label, kind := a.tabItemGroup(mode, it.ConnID, it.Kind == tabTool)
		if i, ok := index[key]; ok {
			groups[i].Items = append(groups[i].Items, it)
			continue
		}
		index[key] = len(groups)
		groups = append(groups, tabGroup{Key: key, Label: label, Kind: kind, Items: []tabStripItem{it}})
	}
	for i := range groups {
		for j := range groups[i].Items {
			groups[i].Items[j].GroupKey = groups[i].Key
			groups[i].Items[j].GroupStart = j == 0
		}
	}
	return groups
}

// tabItemGroup 返回某个数据源在指定分组方式下的键、标题与类型。
func (a *root) tabItemGroup(mode, connID string, tool bool) (key, label, kind string) {
	if tool {
		return "tool", locales.ToolsGroup(), ""
	}
	kind = a.connKindOf(connID)
	switch mode {
	case app.TabGroupConnection:
		label = a.connName(connID)
		if label == "" {
			label = locales.TabGroupUnknown()
		}
		return "conn:" + connID, label, kind
	case app.TabGroupKind:
		if label = kindLabel(kind); label == "" {
			label = locales.TabGroupUnknown()
		}
		return "kind:" + kind, label, kind
	}
	return "", "", kind
}

// tabGroupKey 返回某个数据源当前的分组键；不分组时为空。
func (a *root) tabGroupKey(connID string) string {
	key, _, _ := a.tabItemGroup(a.tabGroupMode(), connID, false)
	return key
}

// collectTabItems 按工作区顺序收集控制台与临时标签，尚未分组。
func (a *root) collectTabItems() []tabStripItem {
	m := a.consoleMgr()
	items := make([]tabStripItem, 0, len(a.tabs.TempOrder))
	if m != nil {
		open := m.Open()
		counts := make(map[string]int, len(open))
		for _, rec := range open {
			counts[rec.ConnectionID]++
		}
		for _, rec := range open {
			src, kind, dirty, warn := a.consoleTabState(rec)
			items = append(items, tabStripItem{
				Key:      "c:" + rec.ID,
				Kind:     tabConsole,
				ID:       rec.ID,
				ConnID:   rec.ConnectionID,
				IconKind: kind,
				Title:    src,
				Sub:      rec.Name,
				ShowSub:  counts[rec.ConnectionID] > 1,
				Dirty:    dirty,
				Warn:     warn,
				Active:   rec.ID == a.tabs.ActiveConsole && a.tabs.ActiveTemp == "",
				First:    len(items) == 0,
			})
		}
	}
	for _, id := range a.tabs.TempOrder {
		switch t := a.tabs.TempTabs[id].(type) {
		case *viewerTab:
			items = append(items, tabStripItem{
				Key:        "v:" + t.id,
				Kind:       tabViewer,
				ID:         t.id,
				ConnID:     t.connID,
				ObjectKind: t.obj.Kind,
				Title:      t.obj.Name,
				Active:     a.tabs.ActiveTemp == t.id,
				First:      len(items) == 0,
			})
		case *dbTab:
			items = append(items, tabStripItem{
				Key:    "d:" + t.id,
				Kind:   tabDB,
				ID:     t.id,
				ConnID: t.connID,
				Title:  t.db,
				Active: a.tabs.ActiveTemp == t.id,
				First:  len(items) == 0,
			})
		case *resourceTab:
			items = append(items, tabStripItem{
				Key:    "r:" + t.id,
				Kind:   tabResource,
				ID:     t.id,
				ConnID: t.connID,
				Title:  a.connName(t.connID),
				Active: a.tabs.ActiveTemp == t.id,
				First:  len(items) == 0,
			})
		case *monitorTab:
			items = append(items, tabStripItem{
				Key:     "m:" + t.tempID(),
				Kind:    tabMonitor,
				ID:      t.tempID(),
				ConnID:  t.connID,
				Title:   locales.MonitorTabTitle(),
				Sub:     t.name,
				ShowSub: true,
				Active:  a.tabs.ActiveTemp == t.tempID(),
				First:   len(items) == 0,
			})
		case *toolTab:
			items = append(items, tabStripItem{
				Key:    "t:" + t.id,
				Kind:   tabTool,
				ID:     t.id,
				Title:  t.tool.LabelFor(uiLocale()),
				Icon:   t.tool.Icon,
				Active: a.tabs.ActiveTemp == t.id,
				First:  len(items) == 0,
			})
		}
	}
	return items
}
