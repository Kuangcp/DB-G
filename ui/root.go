package ui

import (
	"fmt"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
	"db-g/sync"
)

type root struct {
	tabsVersion     *ui.Signal[int]    // 标签/工作区模型变化时 bump，驱动标签子树重建
	layoutVersion   *ui.Signal[int]    // 标签位置/折叠变化时 bump，驱动外壳重排
	themeVersion    *ui.Signal[int]    // 主题/配色变化时 bump，驱动整棵视图重建
	windowVersion   *ui.Signal[int]    // 原生窗口句柄接通/断开时 bump，标题栏窗口按钮据此显示
	cellViewVersion *ui.Signal[int]    // 单元格查看/编辑弹窗内容或尺寸变化时 bump
	resultVersion   *ui.Signal[int]    // 结果/网格变化时 bump，驱动结果区重建
	settingsVersion *ui.Signal[int]    // 设置窗口内容变化时 bump
	settingsScroll  *ui.ScrollState    // 设置窗口右侧滚动位置，重建时保留
	connOpenSig     *ui.Signal[bool]   // 连接表单弹窗开关
	connFormVer     *ui.Signal[int]    // 连接表单内容变化
	connTagSig      *ui.Signal[string] // 标签输入框正文
	editorVersion   *ui.Signal[int]    // 编辑器标记/语法变化时 bump
	aiLayoutVersion *ui.Signal[int]    // AI 面板开关/分屏变化时 bump
	aiChatVersion   *ui.Signal[int]    // AI 会话内容（消息/流式/历史）变化时 bump
	connVersion     *ui.Signal[int]    // 数据源连接/展开状态变化时 bump（只重建侧栏）
	schemaVersion   *ui.Signal[int]    // 顶栏 schema 选择变化时 bump

	code                  *codeEditor
	stmtOKColor           style.Color // 执行成功圆点（主题 Success）
	stmtErrColor          style.Color // 执行失败圆点（主题 Danger）
	stmtRunColor          style.Color // 执行中圆点（主题 Accent）
	ai                    aiState
	con                   *app.Console
	win                   *mygo.Window
	grid                  *gridState                  // 当前展示的网格（控制台或表视图）
	refreshing            map[*app.Console]*gridState // 正在刷新（而非执行新语句）的运行态 → 对应网格
	resultClickMods       ui.Modifiers                // 结果表格最近一次指针按下/抬起时的修饰键
	lastPointerDownAt     time.Time                   // 右键菜单延迟诊断用的最近按下时间
	lastPointerX          float32                     // 最近一次指针按下位置（单元格命中用）
	lastPointerY          float32
	pointerDouble         bool    // 最近一次指针事件是否是双击的第二次按下
	pointerDown           bool    // 指针是否仍按着（滚动条自动隐藏要避开拖动）
	editorPercent         float32 // 编辑器占上下的百分比（结果区在下方）
	resultsHidden         bool    // Alt+D 临时隐藏结果区
	resultsMaximized      bool    // 结果区临时占满控制台区域（盖住编辑器）
	resultsIntroHidden    bool    // 启动时默认隐藏结果区，首次执行后自动让位
	sidebarHidden         bool    // 临时隐藏左侧数据源面板（纯瞬态）
	selConn               app.ConnProfile
	selObj                engine.DBObject
	hasSelObj             bool
	sidebarWidth          float32
	cmdHistoryWidthDirty  bool
	cmdHistoryWidthSaveAt time.Time
	cmdHistoryFilterSig   *ui.Signal[string]
	cmdHistoryConn        string
	cmdHistoryEntries     []app.HistoryEntry
	cmdHistoryStale       bool
	store                 *app.ConnStore
	toasts                toastState
	connForm              connFormState    // 新建/编辑连接弹窗
	connProto             int              // ClickHouse 协议：0 native / 1 http / 2 https
	settings              settingsState    // 设置窗口与全部偏好
	health                healthState      // 启动健康检查与连接探测
	frameStats            frameTimingState // 调试日志的帧构建耗时聚合
	gitSync               syncState        // Git 同步：配置、密钥弹窗、发现项
	tree                  treeState
	deferred              []func()      // 下一帧帧首执行的动作（FIFO）
	modals                modalRegistry // 每帧按顺序询问的弹窗
	dialogs               dialogFlagState

	appIconPNG []byte       // 窗口图标；自举安装时写入图标目录
	install    installState // 自举安装/升级（仅发布构建）

	external externalState

	session             sessionState
	tabs                consoleTabsState
	history             *app.History
	replHistory         *app.ReplHistory
	edit                editState
	modal               modalState
	exportState         exportState
	sqlDump             sqlDumpState
	sqlImport           sqlImportState
	revealPath          func(string) error // 测试注入；nil = app.RevealPath
	cellView            cellViewState
	consoleErr          string
	computingCompletion bool
	retriggerPending    bool
	completionWanted    bool // 编辑器正在等/持有补全弹层（用户触发）
	completionWordStart int  // 触发时词起点的字节偏移；光标离开这个词就不再重弹
}

func newRoot(text string) *root {
	a := &root{
		code:            newCodeEditor(locales.TabEmptyHint()),
		con:             app.NewConsole(),
		editorPercent:   65,
		sidebarWidth:    280,
		cmdHistoryStale: true,
		tree: treeState{
			Expand:           map[string]bool{},
			Open:             map[string]*bool{},
			Data:             map[string]map[engine.ObjectKind][]engine.DBObject{},
			Counts:           map[string]map[engine.ObjectKind]int{},
			Loading:          map[string]bool{},
			PageStarted:      map[string]bool{},
			Schemas:          map[string][]string{},
			Keyspace:         map[string]*keyspaceState{},
			SchemaLoading:    map[string]bool{},
			ConnSchema:       map[string]string{},
			Err:              map[string]string{},
			FolderCollapsed:  map[string]bool{},
			MetaCacheTried:   map[string]bool{},
			MetaCacheLoading: map[string]bool{},
			MetaCacheStale:   map[string]bool{},
			MetaSaveSeq:      map[string]uint64{},
			GroupStale:       map[string]bool{},
		},
		modal: modalState{
			DDLOpen:      ui.NewSignal(false),
			HistoryOpen:  ui.NewSignal(false),
			PaletteOpen:  ui.NewSignal(false),
			PaletteQuery: ui.NewSignal(""),
		},
		ai:       aiState{Rewrite: aiRewriteState{open: ui.NewSignal(false)}},
		install:  installState{Open: ui.NewSignal(false), Ver: ui.NewSignal(0)},
		connForm: connFormState{Kind: "sqlite", TagColor: app.DefaultConnTagColor},
		cellView: cellViewState{ModalW: cellModalDefaultW, ModalH: cellModalDefaultH, Wrap: true},
		settings: settingsState{
			Chords:        defaultChords(),
			MouseBindings: defaultMouseBindings(),
			FontPrefs:     app.DefaultFontPrefs(),
			ResultPrefs:   app.DefaultResultPrefs(),
			ConsolePrefs:  app.DefaultConsolePrefs(),
			ExportPrefs:   app.DefaultExportPrefs(),
			ThemePrefs:    app.DefaultThemePrefs(),
		},
		session: sessionState{
			Sessions:      map[string]engine.Session{},
			Use:           map[string]uint64{},
			Err:           map[string]string{},
			Opening:       map[string]bool{},
			Waiters:       map[string][]func(error){},
			ServerInfo:    map[string]engine.ServerInfo{},
			ServerInfoErr: map[string]string{},
			ServerInfoSeq: map[string]uint64{},
		},
		tabsVersion:     ui.NewSignal(0),
		layoutVersion:   ui.NewSignal(0),
		themeVersion:    ui.NewSignal(0),
		windowVersion:   ui.NewSignal(0),
		cellViewVersion: ui.NewSignal(0),
		resultVersion:   ui.NewSignal(0),
		settingsVersion: ui.NewSignal(0),
		settingsScroll:  ui.NewScrollState(),
		connOpenSig:     ui.NewSignal(false),
		connFormVer:     ui.NewSignal(0),
		connTagSig:      ui.NewSignal(""),
		editorVersion:   ui.NewSignal(0),
		aiLayoutVersion: ui.NewSignal(0),
		aiChatVersion:   ui.NewSignal(0),
		connVersion:     ui.NewSignal(0),
		schemaVersion:   ui.NewSignal(0),
		tabs: consoleTabsState{
			TabScroll:  ui.NewScrollState(),
			Consoles:   map[string]*app.Console{},
			TempTabs:   map[string]tempTab{},
			LastVer:    map[string]uint64{},
			PageStates: map[string]*pageState{},
		},
		external: externalState{Files: map[string]*extFile{}},
	}
	a.con.SetOnDone(a.execDoneLogger(""))
	a.con.SetPageSize(a.settings.ResultPrefs.PageSize)
	a.con.SetResultBudgetMB(a.settings.ResultPrefs.BudgetMB)
	a.grid = newGridState()
	a.tabs.ConsoleGrid = a.grid
	a.ai.Chat.scroll = ui.NewScrollState()
	a.ai.Chat.historyScroll = ui.NewScrollState()
	a.cmdHistoryFilterSig = ui.NewSignal("")
	a.code.SetActive("", text)
	a.session.Catalog = newCatalogCache()
	a.code.state.OnCompletion = a.onCompletion
	a.code.state.OnInput = a.afterEditorInput
	// 编辑器里 Ctrl+点击 / F12 标识符 = Ctrl+Q：打开该表/视图的 DDL。
	a.code.state.OnDefinition = a.onEditorDefinition
	// 右键菜单末尾追加「运行」；编辑器自带的编辑项由 mygo 放在前面。
	a.code.state.ContextMenu = func(m *ui.Menu) {
		m.Item(locales.EditorRun()).Shortcut(ui.Ctrl, ui.KeyEnter).OnClick(func() {
			a.runSQL()
		})
	}
	a.applyEditorBindings()
	a.applyFontPrefs()
	a.modals.add(
		a.tabModal,
		a.consoleReloadModal,
		a.cellViewer,
		a.filterModal,
		a.exportModal,
		a.exportCloseModal,
		a.sqlDumpModal,
		a.sqlDumpCloseModal,
		a.sqlImportModal,
		a.sqlImportCloseModal,
		a.historyPanel,
		a.palette,
		a.statsPanel,
		a.aiLintModal,
		a.editCellModal,
		a.previewModal,
		a.installModal,
		a.externalPickerModal,
		a.externalResolveModal,
		a.aiDebugModal,
		a.aiFixModal,
		a.aiRewriteModal,
		a.syncKeyModal,
		a.syncFindingsModal,
		a.planConfirmModal,
		a.guardModal,
	)
	return a
}

// NewRoot 创建交互窗口状态（加载用户连接库并恢复上次的控制台）。
func NewRoot() *root {
	return newRootWithStore(app.DefaultStorePath())
}

// newRootWithStore 用指定连接库路径建根状态，并恢复上次激活的工作区、控制台、正文与光标。
func newRootWithStore(storePath string) *root {
	r := newRoot("")
	paths := app.ConfigPathsForStore(storePath)
	r.settings.KeymapPath = paths.Keymap()
	if warn := r.loadKeymap(); warn != "" {
		r.setSettingsNotice("keymap", warn, true)
	}
	r.applyEditorBindings()
	r.settings.FontPrefsPath = paths.Fonts()
	var fontWarn string
	r.settings.FontPrefs, fontWarn = app.LoadFontPrefs(r.settings.FontPrefsPath)
	if fontWarn != "" {
		r.setSettingsNotice("font", fontWarn, true)
	}
	r.applyFontPrefs()
	r.settings.ResultPrefsPath = paths.Results()
	var resultWarn string
	r.settings.ResultPrefs, resultWarn = app.LoadResultPrefs(r.settings.ResultPrefsPath)
	if resultWarn != "" {
		r.setSettingsNotice("result", resultWarn, true)
	}
	r.applyResultLimits()
	r.settings.ConsolePrefsPath = paths.Console()
	var consoleWarn string
	r.settings.ConsolePrefs, consoleWarn = app.LoadConsolePrefs(r.settings.ConsolePrefsPath)
	if consoleWarn != "" {
		r.setSettingsNotice("console", consoleWarn, true)
	}
	r.settings.SnippetsPath = paths.Snippets()
	var snippetWarn string
	r.settings.Snippets, snippetWarn = app.LoadSnippets(r.settings.SnippetsPath)
	if snippetWarn != "" {
		r.setSettingsNotice("snippet", snippetWarn, true)
	}
	r.settings.LogPrefsPath = paths.Logs()
	var logPrefsWarn string
	r.settings.LogPrefs, logPrefsWarn = app.LoadLogPrefs(r.settings.LogPrefsPath)
	if logPrefsWarn != "" {
		r.setSettingsNotice("debug", logPrefsWarn, true)
	}
	app.SetDebugLogs(r.settings.LogPrefs.Debug)
	r.settings.ExportPrefsPath = paths.Export()
	var exportWarn string
	r.settings.ExportPrefs, exportWarn = app.LoadExportPrefs(r.settings.ExportPrefsPath)
	if exportWarn != "" {
		r.setSettingsNotice("export", exportWarn, true)
	}
	r.settings.ThemePath = paths.Theme()
	var themeWarn string
	r.settings.ThemePrefs, themeWarn = app.LoadThemePrefs(r.settings.ThemePath)
	if themeWarn != "" {
		r.setSettingsNotice("theme", themeWarn, true)
	}
	r.settings.LocalePrefsPath = paths.Locale()
	var localePrefs app.LocalizationPrefs
	var localeWarn string
	localePrefs, localeWarn = app.LoadLocalePrefs(r.settings.LocalePrefsPath)
	if localeWarn != "" {
		r.setSettingsNotice("locale", localeWarn, true)
	}
	r.settings.LocalePref = localePrefs.Locale
	r.health.Path = paths.Health()
	r.health.Prefs, _ = app.LoadHealthPrefs(r.health.Path)
	r.health.Probes = map[string]app.ProbeResult{}
	r.ai.PrefsPath = paths.AI()
	r.gitSync.PrefsPath = paths.Sync()
	r.gitSync.Prefs, r.gitSync.Warn = app.LoadSyncPrefs(r.gitSync.PrefsPath)
	if key, ok := app.LoadSyncKey(r.gitSync.PrefsPath); ok {
		r.gitSync.KeySet = true
		r.gitSync.KeyKCV = sync.KCV(key)
	}
	if vault, err := app.LoadVault(storePath); err != nil {
		r.ai.Warn = locales.RootAiKeyUnavailable(err.Error())
	} else {
		r.ai.Vault = vault
		prefs, warn := app.LoadAIPrefs(r.ai.PrefsPath, vault)
		r.ai.Prefs = prefs
		r.ai.Warn = warn
	}
	r.store = app.LoadStore(storePath)
	for _, id := range r.store.CollapsedFolders() {
		r.tree.FolderCollapsed[id] = true
	}
	r.tree.MetaCache = app.NewMetaCache(paths.MetaDir())
	r.history = app.OpenHistory(paths.HistoryDir())
	r.replHistory = app.OpenReplHistory(paths.ReplHistory())
	if err := r.history.MigrateLegacy(filepath.Join(filepath.Dir(storePath), "history.jsonl")); err != nil {
		app.LogWarn("history", "old format migration failed", "err", err.Error())
	}
	files := app.ConsoleFiles{Dir: r.store.ConsolesDir(), Store: r.store}
	files.Migrate()
	r.session.Mgr = app.NewConsoleManager(r.store, files)
	r.applyConsolePrefs()
	r.pruneMissingExternal()
	r.restoreSession()
	r.install.Self = app.ReleaseBuild() && !app.UpdateBuild() && runtime.GOOS == "linux"
	if r.install.Self {
		r.install.Need = app.CheckInstall()
	}
	ws, _ := r.session.Mgr.ActiveWorkspace()
	// 启动时还没有连接、也没有结果：先收起查询结果区，首次执行语句时再自动展开。
	r.resultsHidden, r.resultsIntroHidden = true, true
	app.LogInfo("startup", "session restored", "consoles", len(r.session.Mgr.Open()), "workspace", ws.Name, "conn_warning", r.store.Warning())
	return r
}

// restoreSession 恢复上次激活的控制台；没有可恢复的则不写盘、进空态。
func (a *root) restoreSession() bool {
	m := a.consoleMgr()
	if m == nil {
		return false
	}
	rec, ok := m.Active()
	if !ok {
		return false
	}
	return a.activateConsole(rec.ID)
}

// FlushAll 退出前落盘全部控制台正文与光标。
func (a *root) FlushAll() {
	_ = a.flushActive()
	a.flushTabPanelWidth()
	if m := a.consoleMgr(); m != nil {
		m.FlushCarets()
		m.FlushAll()
	}
}

// flushTabPanelWidth 立即把分隔线宽度落盘（退出/切布局时用，不等防抖）。
func (a *root) flushTabPanelWidth() {
	a.saveTabPanelWidth()
}

// bumpTabs marks the tab/workspace model as changed.
func (a *root) bumpTabs() {
	if a.tabsVersion != nil {
		a.tabsVersion.Update(func(n int) int { return n + 1 })
	}
}

// afterEditorInput syncs the edited buffer and marks after each input.
func (a *root) afterEditorInput(myeditor.InputEvent) bool {
	a.deferUI(func() {
		a.syncActiveBuffer()
		a.bumpEditor()
	})
	return false
}

// bumpResult marks the result/grid model as changed.
// bumpSettings 让设置窗口按当前字段重建（分区切换、控件改动）。
// bumpConnForm 重建连接表单内容（类型/协议/字段变化）。
func (a *root) bumpConnForm() {
	if a.connFormVer != nil {
		a.connFormVer.Update(func(n int) int { return n + 1 })
	}
}

func (a *root) bumpCellView() {
	if a.cellViewVersion != nil {
		a.cellViewVersion.Update(func(n int) int { return n + 1 })
	}
}

func (a *root) bumpWindow() {
	if a.windowVersion != nil {
		a.windowVersion.Update(func(n int) int { return n + 1 })
	}
}

func (a *root) bumpTheme() {
	if a.themeVersion != nil {
		a.themeVersion.Update(func(n int) int { return n + 1 })
	}
}

func (a *root) bumpSettings() {
	if a.settingsVersion != nil {
		a.settingsVersion.Update(func(n int) int { return n + 1 })
	}
}

func (a *root) bumpResult() {
	a.syncGridTable()
	if a.resultVersion != nil {
		a.resultVersion.Update(func(n int) int { return n + 1 })
	}
}

// bumpEditor marks the editor's markers/language as changed.
func (a *root) bumpEditor() {
	if a.editorVersion != nil {
		a.editorVersion.Update(func(n int) int { return n + 1 })
	}
	if a.code != nil && a.code.dotsVersion != nil {
		a.code.dotsVersion.Update(func(n int) int { return n + 1 })
	}
}

// bumpSchema rebuilds the top bar's schema picker after a switch.
func (a *root) bumpSchema() {
	if a.schemaVersion != nil {
		a.schemaVersion.Update(func(n int) int { return n + 1 })
	}
}

// bumpConnState rebuilds the sidebar after a connection or tree state change,
// leaving the editor pane (and its focus) untouched.
func (a *root) bumpConnState() {
	if a.connVersion != nil {
		a.connVersion.Update(func(n int) int { return n + 1 })
	}
}

// bumpAILayout rebuilds the main pane with or without the AI panel.
func (a *root) bumpAILayout() {
	if a.aiLayoutVersion != nil {
		a.aiLayoutVersion.Update(func(n int) int { return n + 1 })
	}
}

// bumpAIChat refreshes the AI panel's conversation content.
func (a *root) bumpAIChat() {
	if a.aiChatVersion != nil {
		a.aiChatVersion.Update(func(n int) int { return n + 1 })
	}
}

// bumpLayout marks the tab layout (position, collapsed panel) as changed.
// bumpInstall marks the self-install state as changed (icon, modal content).
func (a *root) bumpInstall() {
	if a.install.Ver != nil {
		a.install.Ver.Update(func(n int) int { return n + 1 })
	}
}

func (a *root) bumpLayout() {
	if a.layoutVersion != nil {
		a.layoutVersion.Update(func(n int) int { return n + 1 })
	}
}

// consoleMgr 懒初始化控制台管理器；没有连接库（无持久化）时返回 nil。
func (a *root) consoleMgr() *app.ConsoleManager {
	if a.session.Mgr == nil && a.store != nil {
		a.session.Mgr = app.NewConsoleManager(a.store, app.ConsoleFiles{Dir: a.store.ConsolesDir(), Store: a.store})
	}
	return a.session.Mgr
}

// execDoneLogger 返回一次执行结束的日志回调（连接名在执行时读取，避免陈旧）。
func (a *root) execDoneLogger(consoleID string) func(*engine.QueryResult, string, time.Duration) {
	return func(_ *engine.QueryResult, errMsg string, dur time.Duration) {
		// 成功不落日志（语句已在 exec/start 记过）；失败只补错误与耗时。
		if errMsg == "" {
			return
		}
		app.LogError("exec", "failed", "console", consoleID, "dur_ms", dur.Milliseconds(), "err", errMsg)
	}
}

// newConsole 创建一个带当前结果设置（页大小/预算）的运行态。
func (a *root) newConsole() *app.Console {
	c := app.NewConsole()
	c.SetPageSize(a.settings.ResultPrefs.PageSize)
	c.SetResultBudgetMB(a.settings.ResultPrefs.BudgetMB)
	return c
}

// applyResultLimits 把结果设置下发给所有已存在的运行态（含表视图）。
func (a *root) applyResultLimits() {
	set := func(c *app.Console) {
		if c == nil {
			return
		}
		c.SetPageSize(a.settings.ResultPrefs.PageSize)
		c.SetResultBudgetMB(a.settings.ResultPrefs.BudgetMB)
	}
	set(a.con)
	for _, c := range a.tabs.Consoles {
		set(c)
	}
	for _, tt := range a.tabs.TempTabs {
		if t, ok := tt.(*viewerTab); ok && t.rt != nil {
			set(t.rt)
		}
	}
}

// runtime 返回某控制台的执行运行态（懒创建，结果按控制台各自保留）。
func (a *root) runtime(id string) *app.Console {
	if c, ok := a.tabs.Consoles[id]; ok {
		return c
	}
	c := a.newConsole()
	c.SetOnDone(a.execDoneLogger(id))
	if a.hasWindow() {
		win := a.win
		c.SetPublisher(func(f func()) { a.safeUpdate(win, f) })
	}
	a.tabs.Consoles[id] = c
	return c
}

// pageState 是一个结果 tab 的分页状态。页大小在每次执行时从结果设置取。
type pageState struct {
	Page         int    // 0 基页码
	Size         int    // 每页行数
	Total        int64  // 已统计到的总行数
	TotalKnown   bool   // 是否点过「统计总行数」
	HasMore      bool   // 当前页之后还有行（未知总数时用于启用下一页）
	BaseSQL      string // 原始 SQL，翻页时包成派生表
	Loading      bool   // 正在加载某一页
	CountLoading bool   // 正在统计总行数
	PageRuntime  string // 翻页执行用的运行态 id
	CountRuntime string // 统计执行用的运行态 id
}

// runtimeFor 返回某个运行态 id 的实例；空 id 用默认实例（scratch 执行/测试口）。
func (a *root) runtimeFor(id string) *app.Console {
	if id == "" {
		return a.con
	}
	return a.runtime(id)
}

// currentRuntimeID 返回当前结果对应的运行态 id（多语句时为 consoleID#i）。
func (a *root) currentRuntimeID() string {
	if len(a.tabs.StmtRuns) > 0 && a.tabs.ActiveStmt < len(a.tabs.StmtRuns) {
		return a.tabs.StmtRuns[a.tabs.ActiveStmt].runtimeID
	}
	return a.tabs.ActiveConsole
}

// currentRuntime 返回结果区展示的运行态：多语句时是当前语句，否则是当前控制台。
func (a *root) currentRuntime() *app.Console {
	if len(a.tabs.StmtRuns) > 0 && a.tabs.ActiveStmt < len(a.tabs.StmtRuns) {
		return a.runtimeFor(a.tabs.StmtRuns[a.tabs.ActiveStmt].runtimeID)
	}
	return a.runtimeFor(a.tabs.ActiveConsole)
}

// hasPinned 报告本次执行里是否有钉住的结果 tab。
func (a *root) hasPinned() bool {
	for _, run := range a.tabs.StmtRuns {
		if run.pinned {
			return true
		}
	}
	return false
}

// refreshStmtMarks 按语句范围与状态刷新编辑器 gutter 上的状态圆点：
// 执行中强调色、成功绿色、失败红色。正文不再整行着色，免得和当前行高亮抢注意力。
func (a *root) refreshStmtMarks() {
	st := a.code.state
	st.GutterMarks = nil
	if len(a.tabs.StmtRuns) == 0 || st.Buffer == nil {
		a.code.marks = nil
		st.LineBackgrounds = nil
		return
	}
	buf := st.Buffer
	out := make([]myeditor.GutterMark, 0, len(a.tabs.StmtRuns))
	for _, run := range a.tabs.StmtRuns {
		// 钉住的结果来自旧正文，行号已经失效，不画 gutter 标记。
		if run.pinned || !run.started || run.sql == "" {
			continue
		}
		// 正文被编辑后偏移不再可信：只有当前切片仍等于执行时的语句快照才上色。
		// 这样改过的语句、删掉的行以及被编辑挤位的后续语句都不会再挂错颜色。
		if run.stmt.Start < 0 || run.stmt.Start >= run.stmt.End || run.stmt.End > buf.Len() ||
			buf.Slice(run.stmt.Start, run.stmt.End) != run.sql {
			continue
		}
		first := buf.Pos(run.stmt.Start).Line
		last := buf.Pos(run.stmt.End - 1).Line
		rt := a.runtimeFor(run.runtimeID)
		col := a.stmtOKColor
		switch {
		case rt.Running():
			col = a.stmtRunColor
		case rt.Err() != "":
			col = a.stmtErrColor
		}
		for line := first; line <= last; line++ {
			out = append(out, myeditor.GutterMark{Line: line, Color: col})
		}
	}
	a.code.marks = out
	st.LineBackgrounds = nil
}

// activateConsole 把编辑器切成该控制台的正文，并安排光标回位。
func (a *root) activateConsole(id string) bool {
	defer a.bumpTabs()
	defer a.bumpResult()
	m := a.consoleMgr()
	if m == nil {
		return false
	}
	if a.tempActive() {
		a.leaveTemp()
		if id == a.tabs.ActiveConsole {
			return true
		}
	}
	if id == a.tabs.ActiveConsole {
		return true
	}
	a.ai.Plan.open = false
	prev := a.tabs.ActiveConsole
	if err := a.flushActive(); err != nil {
		return false // 落盘失败不切换，避免丢编辑
	}
	// 旧控制台：flush 之后磁盘是权威，丢掉它的编辑器来源与内存正文。
	m.DetachTextSource(prev)
	rec, ok := m.OpenConsole(id)
	if !ok {
		return false
	}
	if rec.External {
		a.ensureExternal(rec.ID)
	}
	// 目标控制台：同样以磁盘为准（它上次离开时已落盘）。
	m.DetachTextSource(rec.ID)
	a.saveStmtRuns(prev)
	a.loadStmtRuns(rec.ID)
	text, _ := m.Text(rec.ID)
	a.code.SetActive(rec.ID, text)
	start, end := m.Caret(rec.ID)
	a.code.SetSelection(start, end)
	a.tabs.ActiveConsole = rec.ID
	// 状态点来自该控制台的 stmtRuns，必须在 SetActive 换成它的正文之后再算，
	// 否则会沿用上一个控制台的圆点或按错误正文校验而全部丢掉。
	a.refreshStmtMarks()
	a.touchConsoleMRU(rec.ID)
	// 活动控制台的正文惰性取自编辑器：逐帧只比较版本号，落盘时才拷贝。
	m.SetTextSource(rec.ID, func() string { return a.code.Text() })
	a.tabs.LastVer[rec.ID] = a.code.Version()
	a.tabs.LastCaret = [2]int{start, end}
	a.tabs.CaretBytesValid = false
	// 还原上次的视口：记住的是可视区首行，而不是光标行——否则几百行的控制台
	// 重启后会把光标那行顶到编辑器最上面，看起来像没记住位置。
	line := m.Scroll(rec.ID)
	if n := a.code.state.Buffer.LineCount(); line > n-1 {
		line = max(0, n-1)
	}
	a.code.state.ScrollTo(line)
	a.tabs.LastScroll = line
	a.runtime(rec.ID)
	return true
}

// formatActive 格式化选区（无选区时整篇）；看不懂就保持原样。
// 命令式控制台没有 SQL 格式化。格式化后光标与选区按 token 对齐留在原处。
func (a *root) formatActive() {
	if a.commandConsole() {
		return
	}
	text := a.code.Text()
	segStart, segEnd := 0, len(text)
	selStart, selEnd, hadSel := a.code.Selection()
	if hadSel {
		segStart, segEnd = selStart, selEnd
	}
	if segStart >= segEnd {
		return
	}
	// 要映射的是用户的光标/选区（相对片段）；无选区时映射光标。
	spots := []int{selStart - segStart}
	if hadSel {
		spots = append(spots, selEnd-segStart)
	}
	formatted, mapped := app.FormatSQLMapped(a.connKind(), text[segStart:segEnd], spots...)
	if formatted == text[segStart:segEnd] || formatted == "" {
		return
	}
	if a.tabs.ActiveConsole != "" {
		a.syncActiveBuffer()
	}
	a.code.Replace(segStart, segEnd, formatted)
	if mapped == nil {
		return // 映射失败：保留 Replace 后的光标（替换区末尾）
	}
	caret := segStart + mapped[0]
	end := caret
	if hadSel {
		end = segStart + mapped[1]
	}
	// LastCaret 存 rune 偏移，由下一帧的 saveActiveCaret 从编辑器重新取，避免单位混用。
	a.code.SetSelectionBytes(caret, end)
}

// hasSelection 报告当前是否有选区（「仅执行选中」的开关）。
func (a *root) hasSelection() bool {
	_, _, has := a.code.Selection()
	return has
}

// setActiveText 整体替换当前正文（测试与设置窗口预设用）。
func (a *root) setActiveText(text string) { a.code.SetText(text) }

// activeText 返回当前正文。
func (a *root) activeText() string { return a.code.Text() }

// insertSQLAtCaret 在当前光标处插入一条 SQL，必要时补换行，避免和已有语句粘连。
func (a *root) insertSQLAtCaret(sql string) {
	runes := []rune(a.code.Text())
	start, _ := a.code.CaretRunes()
	if start < 0 || start > len(runes) {
		start = len(runes)
	}
	insert := sql
	if start > 0 && runes[start-1] != '\n' {
		insert = "\n" + insert
	}
	if start < len(runes) && runes[start] != '\n' {
		insert += "\n"
	}
	a.setSelection(start, start)
	a.code.Insert(insert)
	// 光标停在这条 SQL 的末尾，紧接着的执行才会命中它而不是后面的语句。
	end := start + len([]rune(insert))
	if insert[len(insert)-1] == '\n' {
		end--
	}
	a.setSelection(end, end)
}

// setSelection 用 rune 偏移设置选区（测试用；编辑器内部是字节）。
func (a *root) setSelection(startRune, endRune int) { a.code.SetSelection(startRune, endRune) }

// flushActive 落盘当前控制台的正文与光标（切标签/关闭/执行前/退出）。
func (a *root) flushActive() error {
	if a.tabs.ActiveConsole == "" {
		return nil
	}
	m := a.consoleMgr()
	if m == nil {
		return nil
	}
	s, e := a.code.CaretRunes()
	m.SetCaret(a.tabs.ActiveConsole, s, e)
	// 退出/切标签前补记一次视口首行：滚轮之后可能还没到下一帧。
	if line := firstVisibleLine(a.code.state); line != a.tabs.LastScroll {
		a.tabs.LastScroll = line
		m.SetScroll(a.tabs.ActiveConsole, line)
	}
	m.FlushCarets()
	if _, st, ok := a.activeExternal(); ok && (st.conflict || st.missing) {
		// 外部文件冲突/缺失：把编辑器正文存回内存缓存，切标签不丢内容。
		m.SetText(a.tabs.ActiveConsole, a.code.Text())
		return nil
	}
	m.SetText(a.tabs.ActiveConsole, a.code.Text())
	if err := m.Flush(a.tabs.ActiveConsole); err != nil {
		a.consoleErr = err.Error()
		app.LogWarn("console", "flush failed", "console", a.tabs.ActiveConsole, "err", err.Error())
		return err
	}
	return nil
}

// syncActiveBuffer 把编辑器改动同步给管理器：只在文本版本变化时取 String()（O(n)），
// 只在选区变化时记光标，保持逐帧成本为常数级。
func (a *root) syncActiveBuffer() {
	// 没有激活控制台时的临时缓冲同样要响应编辑：否则旧语句的行底色会留在正文上。
	ver := a.code.Version()
	if a.tabs.ActiveConsole == "" {
		if ver != a.tabs.LastVer[""] {
			a.tabs.LastVer[""] = ver
			a.refreshStmtMarks()
		}
		return
	}
	m := a.consoleMgr()
	if m == nil {
		return
	}
	if ver != a.tabs.LastVer[a.tabs.ActiveConsole] {
		a.tabs.LastVer[a.tabs.ActiveConsole] = ver
		m.TouchVersion(a.tabs.ActiveConsole, ver)
		a.refreshStmtMarks()
	}
	// 逐帧只比较字节选区（廉价）；只有它变了才把整段正文拷出来换算 rune。
	// 否则每次指针事件触发一帧都要 O(n) 扫全文，大控制台下右键菜单会明显延迟。
	var sel [2]int
	ui.Untrack(func() bool {
		sel[0], sel[1], _ = a.code.Selection()
		return true
	})
	if !a.tabs.CaretBytesValid || sel != a.tabs.LastCaretBytes {
		a.tabs.LastCaretBytes = sel
		a.tabs.CaretBytesValid = true
		var caret [2]int
		ui.Untrack(func() bool {
			caret[0], caret[1] = a.code.CaretRunes()
			return true
		})
		if caret != a.tabs.LastCaret {
			a.tabs.LastCaret = caret
			m.SetCaret(a.tabs.ActiveConsole, caret[0], caret[1])
		}
	}
	// 视口首行同样防抖落库：滚动时逐帧算，SetScroll 内部去重。
	if line := firstVisibleLine(a.code.state); line != a.tabs.LastScroll {
		a.tabs.LastScroll = line
		m.SetScroll(a.tabs.ActiveConsole, line)
	}
}

// Attach 在窗口创建后接通主线程回投与原生窗口句柄。
func (a *root) Attach(win *mygo.Window) {
	a.win = win
	// 首帧视图可能早于窗口句柄接通；标题栏的窗口按钮靠这个信号补画。
	a.bumpWindow()
	win.OnFileDrop(func(e *mygo.FileDropEvent) { a.handleDroppedFiles(e.Paths) })
	win.OnFocus(func() {
		// 窗口重新获得焦点时先让当前事件处理完，再做外部文件轮询。
		// 否则右键/点击会等磁盘扫描结束才继续，表现为「切窗回来第一下特别卡」。
		a.deferUI(func() {
			start := time.Now()
			a.pollExternalFiles(true)
			if d := time.Since(start); d > 5*time.Millisecond {
				app.LogDebug("ui", "focus poll slow", "dur_ms", d.Milliseconds())
			}
		})
	})
	win.OnClose(func(e *mygo.CloseEvent) {
		// 整库导出/导入尚未完成时先确认，避免用户顺手关窗把文件/事务中断。
		if a.sqlDump.Busy {
			e.PreventDefault()
			if !a.sqlDump.CloseConfirm {
				a.safeUpdate(win, func() { a.sqlDump.CloseConfirm = true })
			}
			return
		}
		if a.sqlImport.Busy {
			e.PreventDefault()
			if !a.sqlImport.CloseConfirm {
				a.safeUpdate(win, func() { a.sqlImport.CloseConfirm = true })
			}
			return
		}
		// 导出尚未完成时先确认，避免用户顺手关窗把导出中断成半截文件。
		if a.exportState.Busy {
			e.PreventDefault()
			if !a.exportState.CloseConfirm {
				a.safeUpdate(win, func() { a.setDialogFlag(&a.exportState.CloseConfirm, true) })
			}
			return
		}
		// 外部文件有未解决冲突/缺失且本地有改动时，先让用户选择，别默默丢内容。
		if id := a.firstBlockedExternal(); id != "" {
			e.PreventDefault()
			a.deferActivateConsole(id, "")
			a.setDialogFlag(&a.external.ResolveOpen, true)
			return
		}
		a.FlushAll()
	})
	// 主窗口是应用根：关掉它就把设置等子窗口一起关掉并退出进程。
	// 放在 OnClosed（关闭已成立，不会被上面的阻止条件取消）里做。
	win.OnClosed(func() { mygo.App.Quit() })
	a.con.SetPublisher(func(f func()) { a.safeUpdate(win, f) })
	for _, c := range a.tabs.Consoles {
		c.SetPublisher(func(f func()) { a.safeUpdate(win, f) })
	}
	// 语言切换后设置窗口的原生标题也要跟着变（标题栏文字每帧重建，不用管）。
	mygo.App.OnLocaleChanged(func(string) {
		if a.settings.Win != nil {
			a.settings.Win.SetTitle(locales.SettingsTitle() + " — " + app.DisplayName)
		}
	})
}

// applyEditorLanguage 让编辑器的语法跟随当前数据源与控制台方言
// （MySQL 的 AUTO_INCREMENT 等按方言高亮；命令式控制台不套 SQL 词表）。
func (a *root) applyEditorLanguage() {
	a.code.SetLanguage(a.connKind(), a.consoleSyntax())
}

// View 是窗口内容入口。
func (a *root) View() {
	rootView(a)()
}

// recoverPanic 是 UI 线程兜底：panic 只记日志并显示在顶栏，不让应用退出。
func (a *root) recoverPanic(where string) {
	if r := recover(); r != nil {
		app.LogError("panic", where, "err", fmt.Sprint(r), "stack", string(debug.Stack()))
		a.consoleErr = locales.RootInternalError(fmt.Sprint(r))
	}
}

// guardView 包住一帧的构建：panic 时记堆栈并在顶栏显示错误，尽量让应用继续跑。
func (a *root) guardView(fn func()) {
	defer a.recoverPanic("view build")
	fn()
}

// safeUpdate 把后台结果回投 UI 时兜住回调 panic；否则 mygo 主循环会直接退出。
func (a *root) safeUpdate(win *mygo.Window, fn func()) {
	if win == nil {
		return
	}
	a.safeUpdateFunc(win.Update, fn)
}

// safeUpdateFunc 是 safeUpdate 对任意 Update(func()) 窗口接口的版本。
func (a *root) safeUpdateFunc(update func(func()), fn func()) {
	if update == nil {
		return
	}
	update(func() {
		defer a.recoverPanic("async update")
		defer a.bumpResult()
		defer a.bumpEditor()
		fn()
	})
}

func rootView(a *root) func() {
	return func() {
		if !app.DebugEnabled() {
			a.guardView(func() { a.view() })
			return
		}
		start := time.Now()
		a.guardView(func() { a.view() })
		if d := time.Since(start); d > 16*time.Millisecond {
			app.LogDebug("ui", "slow frame", "dur_ms", d.Milliseconds())
		}
		a.recordFrameBuild(time.Since(start))
	}
}

// frameStart 是一帧开始时的状态迁移阶段：主题、编辑器缓冲、外部文件轮询，
// 以及上一帧排队的延迟动作。渲染分支此后只读，不再消费 pending* 字段。
func (a *root) frameStart() {
	a.applyTheme()
	a.flushToasts()
	a.maybeOpenSettings()
	a.syncActiveBuffer()
	a.applyEditorLanguage()
	a.pollExternalFiles(false)
	a.drainDeferred()
	a.dispatchKeys()
}

// view 是一帧的真正构建（由 guardView 包裹）。
func (a *root) view() {
	defer func() { a.pointerDouble = false }()
	a.frameStart()
	a.drawOverlays()
	a.drawShell()
	// 最后画：浮窗提示盖在内容与弹窗之上。
	a.toastViewport()
}

// drawOverlays 画弹窗层：连接/单元格/设置等模态框与 REPL。
func (a *root) drawOverlays() {
	ui.Dynamic(func() {
		a.setWindowTheme()
		a.themeVersion.Get()
		a.tabsVersion.Get()
		a.resultVersion.Get()
		a.modals.draw()
		a.replModal()
	})
	// DDL 弹窗常驻：内容里的只读编辑器跨重建复用同一个 State，
	// 放进上面的 Dynamic 会在重画时反复卸载/重挂，丢掉编辑器上下文。
	a.ddlPanel()
}

// drawShell 画窗口外壳：侧栏与主区域；隐藏侧栏时主区域独占。
func (a *root) drawShell() {
	ui.Dynamic(func() {
		a.setWindowTheme()
		a.themeVersion.Get()
		a.layoutVersion.Get()
		ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill)).ObserveInput(a.observeInputMods).Children(func() {
			if a.sidebarHidden {
				a.mainPane()
				return
			}
			ui.Split(ptrSignal(&a.sidebarWidth), func() {
				ui.Dynamic(func() {
					if a.connVersion != nil {
						a.connVersion.Get()
					}
					a.sidebar()
				})
			}, func() {
				a.mainPane()
			}).Style(style.Width(style.Fill), style.Height(style.Fill))
		})
	})
}

// mainPane 画侧栏右侧的主区域；AI 面板打开时与它左右分屏。
func (a *root) mainPane() {
	ui.Dynamic(func() {
		if a.aiLayoutVersion != nil {
			a.aiLayoutVersion.Get()
		}
		if a.ai.Chat.open {
			if a.ai.Chat.split <= 0 || a.ai.Chat.split >= 100 {
				a.ai.Chat.split = 68
			}
			ui.SplitPercent(ptrSignal(&a.ai.Chat.split), func() {
				a.consoleShell()
			}, func() {
				a.aiPanel()
			}).Reset(68).Style(style.Width(style.Fill), style.Height(style.Fill))
			return
		}
		a.consoleShell()
	})
}

// consoleShell 画标题栏、标签行/标签面板与编辑器结果区。
func (a *root) consoleShell() {
	ui.Dynamic(func() {
		a.layoutVersion.Get()
		a.consoleShellNow()
	})
}

func (a *root) consoleShellNow() {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		// 标题栏（命令面板入口）；标签位置决定后面怎么排。
		a.topBar()
		if a.tabPosition() == app.TabPositionTop {
			a.tabsRow()
			a.connBar()
			a.consoleContent()
			return
		}
		a.tabPanelLayout()
	})
}

// tabPanelLayout 画标签在左/右时的面板与内容分屏。
func (a *root) tabPanelLayout() {
	left := a.tabPosition() == app.TabPositionLeft
	panel := func() { a.tabsPanel(left) }
	content := func() {
		ui.Column().Direction(ui.LeftToRight).Style(style.Grow(1), style.Height(style.Fill)).Children(func() {
			a.connBar()
			a.consoleContent()
		})
	}
	// 折叠时是固定宽度的图标条，不需要分隔线。
	if a.tabPanelCollapsed() {
		ui.Row().Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
			if left {
				panel()
			}
			content()
			if !left {
				panel()
			}
		})
		return
	}
	a.clampTabPanelWidth()
	if left {
		a.tabPanelSplit(panel, content, false)
		return
	}
	// 右侧面板：从左到右分屏 + Second()，宽度信号量第二个 pane。
	a.tabPanelSplit(content, panel, true)
}

// tabPanelSplit 画可拖动的标签面板分隔线，并在松手时记住宽度。
func (a *root) tabPanelSplit(first, second func(), secondSize bool) {
	c := ui.Current()
	width := ptrSignal(&a.settings.ConsolePrefs.TabPanelWidth)
	split := ui.Split(width, first, second)
	if secondSize {
		split.Second()
	}
	split.Style(style.Width(style.Fill), style.Height(style.Fill))
	ui.Effect(func() {
		_ = width.Get()
		a.rememberTabPanelWidth(c.Now())
		a.tickTabPanelWidthAt(c)
	})
	a.tickTabPanelWidthAt(c)
}

// consoleContent 是数据源栏下面的编辑器/结果区（含状态栏）。
// 临时标签（监控/DB/表视图）单独放在 Dynamic 里；控制台区域静态保留，
// 切走时只 Hidden，编辑器节点与滚动状态不重建。
func (a *root) consoleContent() {
	tempMode := func() bool {
		a.tabsVersion.Get()
		return a.activeMonitorTab() != nil || a.activeDBTab() != nil || a.viewerActive()
	}
	ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Padding(8), style.Gap(6)).Children(func() {
		ui.Dynamic(func() {
			a.tabsVersion.Get()
			if a.activeMonitorTab() != nil {
				a.monitorPane()
				return
			}
			if t := a.activeDBTab(); t != nil {
				a.dbTabPane(t)
				return
			}
			if a.viewerActive() {
				a.viewerPane()
				a.resultFooter()
			}
		})
		ui.Column().Style(style.Grow(1), style.Width(style.Fill)).Hidden(tempMode).Children(func() {
			a.consoleWorkArea()
			// 状态栏贴在主窗口底部：结果区隐藏、执行计划或结果很高时都不会被挤掉。
			a.resultFooter()
			if a.resultsHidden {
				a.resultRestoreButton()
			}
		})
	})
}

// consoleWorkArea 画编辑器/结果分屏；命令式控制台可再挂命令历史面板。
func (a *root) consoleWorkArea() {
	work := func() { a.editorResultsArea() }
	prefs := &a.settings.ConsolePrefs
	if a.commandConsole() && prefs.CmdHistoryOpen {
		a.commandHistorySplit(prefs, work)
		return
	}
	work()
}

// editorResultsArea 画编辑器与结果区的上下分屏（或隐藏/最大化）。
func (a *root) editorResultsArea() {
	editor := func() {
		a.externalBanner()
		ui.Box().Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
			ed := a.code.ViewWithDots()
			if a.tabsVersion != nil {
				ed.Hidden(func() bool {
					a.tabsVersion.Get()
					return a.emptyWorkspaceNoConsole()
				})
			}
			if a.tabsVersion != nil {
				// 空工作区没有控制台：用不透明空态盖住编辑器，旧正文不可见。
				ui.Show(func() bool {
					a.tabsVersion.Get()
					return a.emptyWorkspaceNoConsole()
				}, func() { a.emptyEditorPane() })
			}
		})
	}
	if a.resultsHidden {
		ui.Column().Style(style.Grow(1)).Children(editor)
		return
	}
	if a.resultsMaximized {
		a.resultPane()
		return
	}
	// 编辑器 / 结果 分屏：按窗口高度取比例。
	ui.SplitVerticalPercent(ptrSignal(&a.editorPercent), editor, func() {
		a.resultPane()
	}).Reset(65).Style(style.Grow(1))
}

// emptyWorkspaceNoConsole 报告当前是「存在工作区但没有任何控制台」。
func (a *root) emptyWorkspaceNoConsole() bool {
	m := a.consoleMgr()
	if m == nil {
		return false
	}
	if _, ok := m.ActiveWorkspace(); !ok {
		return false
	}
	return len(m.Open()) == 0
}

// emptyEditorPane 是无激活控制台时的编辑区占位。
func (a *root) emptyEditorPane() {
	ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0), style.Bottom(0),
		style.Background(style.Palette.Background), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
		ui.Text(locales.TabEmptyHint()).Style(style.FontSize(12.5), style.TextColor(style.Palette.TextMuted))
	})
}

// commandHistorySplit 在命令式控制台右侧挂命令历史面板。
func (a *root) commandHistorySplit(prefs *app.ConsolePrefs, work func()) {
	c := ui.Current()
	prefs.CmdHistoryWidth = max(app.MinCmdHistoryWidth, min(app.MaxCmdHistoryWidth, prefs.CmdHistoryWidth))
	// 面板在右侧：整个 Split 在「从右到左」容器里出生，第一块（历史）
	// 落到右边，分隔线与拖动方向自然镜像。
	box := ui.Column().Direction(ui.RightToLeft).Style(style.Grow(1), style.Width(style.Fill))
	box.Children(func() {
		split := ui.Split(ptrSignal(&prefs.CmdHistoryWidth), func() {
			a.commandHistoryPanel()
		}, func() {
			ui.Column().Direction(ui.LeftToRight).Style(style.Grow(1), style.Height(style.Fill)).Children(work)
		})
		split.OnChange(func() {
			a.rememberCmdHistoryWidth(c.Now())
		})
		split.Style(style.Width(style.Fill), style.Height(style.Fill))
	})
	a.tickCmdHistoryWidth()
}

// observeInputMods 记录指针按下/抬起时的修饰键和双击状态，供结果表格
// 的双击手势判定使用。指针事件自带修饰键；不能用键盘累计状态兜底——
// 弹窗打开期间可能收不到修饰键松开事件，累计值会粘住。
func (a *root) observeInputMods(ev ui.InputEvent) {
	switch ev.Kind {
	case ui.InputPointerDown, ui.InputPointerUp:
		if ev.Kind == ui.InputPointerDown {
			a.lastPointerX, a.lastPointerY = ev.X, ev.Y
		}
		// Keep the modifiers of the gesture's first press: the platform's
		// double-click event may carry none, and the action is chosen by
		// the modifiers the user held when they started. A release comes
		// after the first press and may carry none; it must not clear it.
		if ev.Kind == ui.InputPointerDown && ev.Clicks <= 1 {
			a.resultClickMods = ev.Mods
		}
		a.pointerDouble = ev.Clicks >= 2
		a.pointerDown = ev.Kind == ui.InputPointerDown
	}
}
