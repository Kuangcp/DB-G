package ui

import (
	"time"

	"github.com/egoist/mygo/ui"

	"db-g/app"
)

// tempTab 是控制台之外的临时标签（表视图、将来的键查看器）。
// 统一的 ActiveTemp/TempOrder 让标签条只有一套激活指针。
type tempTab interface {
	tempID() string
	tempConnID() string
}

// TODO(mygo 1.0): a ui.ScrollState is made with ui.NewScrollState() and bound with .TrackScroll(state); read its X(), Y(), MaxX() and MaxY(), and scroll with state.ScrollTo(x, y) (math.MaxFloat32 is the end)
// consoleTabsState 是控制台运行态、标签/工作区视图与结果 tab 的状态。
type consoleTabsState struct {
	Consoles         map[string]*app.Console // 运行态 id → 执行状态
	ActiveConsole    string
	MRU              []string           // 最近使用的标签（控制台 id 或 "vw:"+viewerID）
	TempTabs         map[string]tempTab // 临时标签（表视图/DB/监控，只在内存；键视图挂在 DB 页签内部）
	TempOrder        []string           // 临时标签的创建顺序
	ActiveTemp       string             // 非空 = 当前展示的是临时标签
	ConsoleGrid      *gridState         // 控制台自己的结果网格状态
	TabScroll        ui.ScrollState     // 标签行的横向滚动位置
	TabScrollUntil   time.Time          // 标签行滚动条显示到什么时候（滚完 2 秒后消失）
	TabScrollShown   bool               // 本帧标签行滚动条是否可见
	TabScrollSeen    float32            // 上一帧的滚动位置：变了就续上滚动条显示时间（拖动滑块不走 InputScroll）
	PanelSearch      bool               // 左右布局的标签面板是否展开搜索框
	PanelFilter      string             // 标签面板的搜索关键字
	PanelWidthDirty  bool               // 分隔线拖动后宽度还没落盘
	PanelWidthSaveAt time.Time          // 落盘延迟截止时间（拖动停下再写）
	ShownTab         string             // 上次已经滚动到可视区的活动标签键（避免每帧抢滚动）

	LastVer       map[string]uint64
	LastCaret     [2]int
	LastScroll    int                    // 当前控制台已记下的可视区首行（0 起）
	StmtRuns      []stmtRun              // 当前控制台的结果 tab
	NextTabNo     int                    // 结果编号分配器
	RunsByConsole map[string]consoleRuns // consoleID → 最近一次的结果 tab
	ActiveStmt    int
	LastExecSQL   string                // 最近一次执行的语句（取更多/复制 INSERT 用）
	PageStates    map[string]*pageState // runtimeID → 分页状态
}
