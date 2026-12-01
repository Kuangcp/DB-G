package ui

import (
	"time"

	"github.com/egoist/mygo/ui"

	"db-g/app"
)

// tabKind 是当前展示的标签类型。
type tabKind int

const (
	tabConsole tabKind = iota
	tabViewer
	tabMonitor
)

// activeTabKind 返回当前标签类型；监控标签优先于表视图。
func (a *root) activeTabKind() tabKind {
	if a.monitorActive() {
		return tabMonitor
	}
	if a.viewerActive() {
		return tabViewer
	}
	return tabConsole
}

// consoleTabsState 是控制台运行态、标签/工作区视图与结果 tab 的状态。
type consoleTabsState struct {
	Consoles         map[string]*app.Console // 运行态 id → 执行状态
	ActiveConsole    string
	MRU              []string               // 最近使用的标签（控制台 id 或 "vw:"+viewerID）
	ViewerTabs       map[string]*viewerTab  // 表/视图临时标签（只在内存）
	ViewerOrder      []string               // 表视图标签的创建顺序
	ActiveViewer     string                 // 非空 = 当前展示表视图
	MonitorTabs      map[string]*monitorTab // 数据源监控标签（一个连接一个）
	MonitorOrder     []string               // 监控标签的创建顺序
	ActiveMonitor    string                 // 非空 = 当前展示监控仪表盘
	ConsoleGrid      *gridState             // 控制台自己的结果网格状态
	TabScroll        ui.ScrollState         // 标签行的横向滚动位置
	TabScrollUntil   time.Time              // 标签行滚动条显示到什么时候（滚完 2 秒后消失）
	TabScrollShown   bool                   // 本帧标签行滚动条是否可见
	TabScrollSeen    float32                // 上一帧的滚动位置：变了就续上滚动条显示时间（拖动滑块不走 InputScroll）
	PanelSearch      bool                   // 左右布局的标签面板是否展开搜索框
	PanelFilter      string                 // 标签面板的搜索关键字
	PanelWidthDirty  bool                   // 分隔线拖动后宽度还没落盘
	PanelWidthSaveAt time.Time              // 落盘延迟截止时间（拖动停下再写）
	ShownTab         string                 // 上次已经滚动到可视区的活动标签键（避免每帧抢滚动）

	LastVer       map[string]uint64
	LastCaret     [2]int
	StmtRuns      []stmtRun              // 当前控制台的结果 tab
	NextTabNo     int                    // 结果编号分配器
	RunsByConsole map[string]consoleRuns // consoleID → 最近一次的结果 tab
	ActiveStmt    int
	LastExecSQL   string                // 最近一次执行的语句（取更多/复制 INSERT 用）
	PageStates    map[string]*pageState // runtimeID → 分页状态
}
