package ui

import (
	"fmt"
	"path/filepath"
	"runtime"
	"runtime/debug"
	stdsync "sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
	"db-g/sync"
)

type root struct {
	tabsVersion     *ui.Signal[int]       // 标签/工作区结构变化时 bump，驱动标签条与活动区切换
	tempVersion     *ui.Signal[int]       // 临时标签（监控/DB/表视图）内容变化时 bump
	overlayVersion  *ui.Signal[int]       // 弹窗内容变化时 bump（统计/守卫/导入导出等）
	layoutVersion   *ui.Signal[int]       // 标签位置/折叠变化时 bump，驱动外壳重排
	themeVersion    *ui.Signal[int]       // 主题/配色变化时 bump，驱动整棵视图重建
	windowVersion   *ui.Signal[int]       // 原生窗口句柄接通/断开时 bump，标题栏窗口按钮据此显示
	cellViewVersion *ui.Signal[int]       // 单元格查看/编辑弹窗内容或尺寸变化时 bump
	resultVersion   *ui.Signal[int]       // 结果/网格变化时 bump，驱动工具条与网格重建
	resultInfo      *ui.Store[resultInfo] // 结果信息栏模型（形态/进度/错误/影响行数）
	settingsVersion *ui.Signal[int]       // 设置窗口内容变化时 bump
	settingsScroll  *ui.ScrollState       // 设置窗口右侧滚动位置，重建时保留
	connOpenSig     *ui.Signal[bool]      // 连接表单弹窗开关
	connFormVer     *ui.Signal[int]       // 连接表单内容变化
	connTagSig      *ui.Signal[string]    // 标签输入框正文
	editorVersion   *ui.Signal[int]       // 编辑器标记/语法变化时 bump
	aiLayoutVersion *ui.Signal[int]       // AI 面板开关/分屏变化时 bump
	aiChatVersion   *ui.Signal[int]       // AI 会话内容（消息/流式/历史）变化时 bump
	connVersion     *ui.Signal[int]       // 数据源连接/展开状态变化时 bump（只重建侧栏）
	schemaVersion   *ui.Signal[int]       // 顶栏 schema 选择变化时 bump
	treeScroll      *ui.ScrollState       // 数据源树的滚动位置

	code                  *codeEditor
	stmtOKColor           style.Color // 执行成功圆点（主题 Success）
	stmtErrColor          style.Color // 执行失败圆点（主题 Danger）
	stmtRunColor          style.Color // 执行中圆点（主题 Accent）
	ai                    aiState
	con                   *app.Console
	win                   *mygo.Window
	postMu                stdsync.Mutex
	postQueue             []func() // headless：后台完成回调排队，由测试 Frame 在 UI 线程排空
	uiPending             atomic.Int32
	grid                  *gridState                  // 当前展示的网格（控制台或表视图）
	refreshing            map[*app.Console]*gridState // 正在刷新（而非执行新语句）的运行态 → 对应网格
	resultClickMods       ui.Modifiers                // 结果表格最近一次指针按下/抬起时的修饰键
	lastPointerX          float32                     // 最近一次指针按下位置（单元格命中用）
	lastPointerY          float32
	pointerDouble         bool                // 最近一次指针事件是否是双击的第二次按下
	pointerDown           bool                // 指针是否仍按着（滚动条自动隐藏要避开拖动）
	editorPercent         *ui.Signal[float32] // 编辑器占上下的百分比（结果区在下方）
	resultsHidden         bool                // Alt+D 临时隐藏结果区
	resultsMaximized      bool                // 结果区临时占满控制台区域（盖住编辑器）
	resultsIntroHidden    bool                // 启动时默认隐藏结果区，首次执行后自动让位
	sidebarHidden         bool                // 临时隐藏左侧数据源面板（纯瞬态）
	selConn               app.ConnProfile
	selObj                engine.DBObject
	hasSelObj             bool
	sidebarWidth          *ui.Signal[float32]
	cmdHistoryWidthDirty  bool
	cmdHistoryWidthSaveAt time.Time
	cmdHistoryFilterSig   *ui.Signal[string]
	cmdHistoryConn        string
	cmdHistoryEntries     []app.HistoryEntry
	cmdHistoryStale       bool
	store                 *app.ConnStore
	plugins               *app.PluginService
	mcp                   mcpState
	toasts                toastState
	connForm              connFormState    // 新建/编辑连接弹窗
	connProto             int              // ClickHouse 协议：0 native / 1 http / 2 https
	settings              settingsState    // 设置窗口与全部偏好
	health                healthState      // 启动健康检查与连接探测
	frameStats            frameTimingState // 调试日志的帧构建耗时聚合
	gitSync               syncState        // Git 同步：配置、密钥弹窗、发现项
	tree                  treeModel
	treeWindow            treeWindowState // 本帧数据源树的行窗口
	treeProbe             treeProbeState  // 调试日志：一次树构建内各段耗时
	deferred              []func()        // 下一帧帧首执行的动作（FIFO）
	modals                modalRegistry   // 每帧按顺序询问的弹窗
	dialogs               dialogFlagState

	appIconPNG []byte       // 窗口图标；自举安装时写入图标目录
	install    installState // 自举安装/升级（仅发布构建）

	drawnMenus   bool                  // 有真实窗口时改用窗口内绘制菜单，跟随主题
	windowStates mygo.WindowStateStore // 窗口位置/大小存储（main 注入，headless 为 nil）

	external externalState

	session             sessionState
	async               asyncState
	tabs                tabsModel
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
		editorPercent:   ui.NewSignal(float32(65)),
		sidebarWidth:    ui.NewSignal(float32(280)),
		cmdHistoryStale: true,
		tree:            newTreeModel(),
		modal: modalState{
			Text:         ui.NewSignal(""),
			BundlePass:   ui.NewSignal(""),
			FolderText:   ui.NewSignal(""),
			DDLOpen:      ui.NewSignal(false),
			HistoryOpen:  ui.NewSignal(false),
			PaletteOpen:  ui.NewSignal(false),
			PaletteQuery: ui.NewSignal(""),
		},
		ai:       aiState{Settings: newAISettingsForm(), Chat: aiChatState{split: ui.NewSignal(float32(68)), input: ui.NewSignal(""), historyQuery: ui.NewSignal("")}, Rewrite: aiRewriteState{open: ui.NewSignal(false)}, Debug: aiDebugState{body: ui.NewSignal("")}, Context: aiContextState{global: ui.NewSignal(""), workspace: ui.NewSignal(""), previewBody: ui.NewSignal("")}},
		install:  installState{Open: ui.NewSignal(false), Ver: ui.NewSignal(0)},
		connForm: newConnFormState(),
		mcp:      mcpState{Prefs: app.DefaultMCPPrefs()},
		cellView: cellViewState{ModalW: cellModalDefaultW, ModalH: cellModalDefaultH, Wrap: true, FindQuery: ui.NewSignal("")},
		settings: settingsState{
			Section:       ui.NewSignal(0),
			Chords:        defaultChords(),
			SnippetEdit:   newSnippetEditState(),
			MouseBindings: defaultMouseBindings(),
			FontPrefs:     app.DefaultFontPrefs(),
			ResultPrefs:   app.DefaultResultPrefs(),
			ConsolePrefs:  app.DefaultConsolePrefs(),
			ExportPrefs:   app.DefaultExportPrefs(),
			ThemePrefs:    app.DefaultThemePrefs(),
			PluginURL:     ui.NewSignal(""),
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
		tempVersion:     ui.NewSignal(0),
		overlayVersion:  ui.NewSignal(0),
		layoutVersion:   ui.NewSignal(0),
		themeVersion:    ui.NewSignal(0),
		windowVersion:   ui.NewSignal(0),
		cellViewVersion: ui.NewSignal(0),
		resultVersion:   ui.NewSignal(0),
		resultInfo:      ui.NewStore(resultInfo{}),
		settingsVersion: ui.NewSignal(0),
		settingsScroll:  ui.NewScrollState(),
		connOpenSig:     ui.NewSignal(false),
		connFormVer:     ui.NewSignal(0),
		connTagSig:      ui.NewSignal(""),
		editorVersion:   ui.NewSignal(0),
		aiLayoutVersion: ui.NewSignal(0),
		aiChatVersion:   ui.NewSignal(0),
		connVersion:     ui.NewSignal(0),
		treeScroll:      ui.NewScrollState(),
		schemaVersion:   ui.NewSignal(0),
		tabs: tabsModel{
			TabScroll:   ui.NewScrollState(),
			Strip:       ui.NewStore([]tabStripItem(nil)),
			ScrollShown: ui.NewSignal(false),
			PanelFilter: ui.NewSignal(""),
			Consoles:    map[string]*app.Console{},
			TempTabs:    map[string]tempTab{},
			LastVer:     map[string]uint64{},
			PageStates:  map[string]*pageState{},
		},
		external:    externalState{Files: map[string]*extFile{}},
		exportState: newExportState(),
		edit:        editState{Busy: ui.NewSignal(false), InlineText: ui.NewSignal(""), PickOpen: ui.NewSignal(false), PickTime: ui.NewSignal(time.Time{})},
		gitSync:     syncState{KeyInput: ui.NewSignal("")},
		sqlDump:     newSQLDumpState(),
		sqlImport:   newSQLImportState(),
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
	r.settings.TreePrefsPath = paths.Tree()
	var treeWarn string
	r.settings.TreePrefs, treeWarn = app.LoadTreePrefs(r.settings.TreePrefsPath)
	if treeWarn != "" {
		r.setSettingsNotice("tree", treeWarn, true)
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
		r.ai.Settings.load(prefs)
		r.ai.Warn = warn
	}
	r.store = app.LoadStore(storePath)
	for _, id := range r.store.CollapsedFolders() {
		r.tree.FolderCollapsed[id] = true
	}
	r.tree.MetaCache = app.NewMetaCache(paths.MetaDir())
	r.history = app.OpenHistory(paths.HistoryDir())
	r.replHistory = app.OpenReplHistory(paths.ReplHistory())
	r.initMCP(paths.MCP())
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
	if a.mcp.Manager != nil {
		a.mcp.Manager.Close()
	}
}

// flushTabPanelWidth 立即把分隔线宽度落盘（退出/切布局时用，不等防抖）。
func (a *root) flushTabPanelWidth() {
	a.saveTabPanelWidth()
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

// Attach 在窗口创建后接通主线程回投与原生窗口句柄。
func (a *root) Attach(win *mygo.Window) {
	a.win = win
	a.drawnMenus = true
	// 首帧视图可能早于窗口句柄接通；标题栏的窗口按钮靠这个信号补画。
	a.bumpWindow()
	win.OnFileDrop(func(e *mygo.FileDropEvent) { a.handleDroppedFiles(e.Paths) })
	win.OnFocus(func() {
		// 窗口重新获得焦点时先让当前事件处理完，再做外部文件轮询，
		// 避免切换窗口后的第一次点击/右键等待磁盘扫描。
		a.deferUI(func() { a.pollExternalFiles(true) })
	})
	win.OnClose(func(e *mygo.CloseEvent) {
		// 整库导出/导入尚未完成时先确认，避免用户顺手关窗把文件/事务中断。
		if a.sqlDump.Busy {
			e.PreventDefault()
			if !a.sqlDump.CloseConfirm {
				a.safeUpdate(win, func() { a.setDialogFlag(&a.sqlDump.CloseConfirm, true) })
			}
			return
		}
		if a.sqlImport.Busy {
			e.PreventDefault()
			if !a.sqlImport.CloseConfirm {
				a.safeUpdate(win, func() { a.setDialogFlag(&a.sqlImport.CloseConfirm, true) })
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
	// 启动后后台检查一次插件更新；失败只写调试日志，不打扰使用。
	a.startPluginUpdateCheck()
	// MCP 只在 GUI 窗口存在时启动；关闭窗口后 listener 立即停止。
	a.applyMCP()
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
		defer a.resultChanged()
		defer a.bumpEditor()
		fn()
	})
}
