package ui

import (
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"db-g/app"
)

// settingsState 是设置窗口与全部偏好（字体/结果/控制台/主题/语言/快捷键）的状态。
type settingsState struct {
	Chords        map[string][]chord      // 动作 → 键位（见 keymap.go）
	MouseBindings map[string]ui.Modifiers // 鼠标双击动作 → 修饰键
	KeymapPath    string                  // keymap.json 的位置（空 = 不读盘，测试用）

	FontPrefs        app.FontPrefs // 编辑区/结果区/功能界面字体
	FontPrefsPath    string
	ResultPrefs      app.ResultPrefs
	ResultPrefsPath  string
	ConsolePrefs     app.ConsolePrefs
	ConsolePrefsPath string
	TreePrefs        app.TreePrefs
	TreePrefsPath    string
	Snippets         app.SnippetPrefs // 编辑器片段（snippets.json）
	SnippetsPath     string
	SnippetEdit      snippetEditState // 「片段」分区的编辑弹窗
	ExportPrefs      app.ExportPrefs
	ExportPrefsPath  string

	LogPrefs     app.LogPrefs // 调试日志开关（logging.json）
	LogPrefsPath string
	PerfDiff     perfDiffState // 调试分区底部的性能报告对比

	ThemePrefs    app.ThemePrefs
	ThemePath     string
	uiCtx         *ui.Context // 设置窗口最近一帧的上下文（窗口 OnFocus 重挂输入法用）
	ThemeSaveSeq  atomic.Uint64
	ThemeHex      string // 外观分区里自定义强调色的输入框
	ThemeHexErr   string
	PaletteLight  app.ThemePalette // 自定义配色的浅色草稿
	PaletteDark   app.ThemePalette // 自定义配色的深色草稿
	PaletteLoaded bool
	PaletteErr    string

	LocalePref      string // 界面语言："" 跟随系统，或 en / zh-Hans
	LocalePrefsPath string

	PluginURL          *ui.Signal[string] // 插件目录 URL 输入
	PluginOffers       []app.PluginOffer  // 目录中当前平台可安装项
	PluginStatus       string
	PluginStatusErr    bool
	PluginBusy         bool
	PluginCancel       func() // 正在进行的目录加载/更新检查取消函数（nil = 不可取消）
	PluginLoaded       bool
	PluginConfirm      string // 正在确认卸载的插件 id
	PluginAutoTried    bool   // 打开插件分区时是否已自动刷新过
	PluginCheckStarted bool   // 启动后是否已发起自动更新检查
	PluginChecking     bool   // 自动更新检查进行中
	PluginUpdateCount  int    // 当前可更新插件数
	PluginProgress     float64
	PluginProgressText string

	Section       *ui.Signal[int]           // 设置窗口选中的分区
	CaptureAction string                    // 正在录制键位的动作
	Notice        map[string]settingsNotice // 分区内联提示（key = 分区）
	Requested     bool
	Win           settingsWin
	OpenWin       func(mygo.WindowOptions) settingsWin // 测试注入；nil = 真实窗口
	Version       *ui.Signal[int]                      // 设置窗口内容变化版本
}

func newSettingsState() settingsState {
	return settingsState{
		Section:       ui.NewSignal(0),
		Chords:        defaultChords(),
		SnippetEdit:   newSnippetEditState(),
		MouseBindings: defaultMouseBindings(),
		FontPrefs:     app.DefaultFontPrefs(),
		ResultPrefs:   app.DefaultResultPrefs(),
		ConsolePrefs:  app.DefaultConsolePrefs(),
		ExportPrefs:   app.DefaultExportPrefs(),
		PerfDiff:      newPerfDiffState(),
		ThemePrefs:    app.DefaultThemePrefs(),
		PluginURL:     ui.NewSignal(""),
		Version:       ui.NewSignal(0),
	}
}
