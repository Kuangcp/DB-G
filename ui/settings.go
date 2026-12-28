package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/app"
	"db-g/locales"
	"db-g/sql"
)

// settingsSection 是设置窗口左侧导航的一项。
type settingsSection struct {
	label string
	build func()
}

// settingsSections 是设置窗口的分区（顺序即导航顺序）。
func (a *root) settingsSections() []settingsSection {
	return []settingsSection{
		{locales.SettingsAppearance(), a.appearanceSection},
		{locales.SettingsFonts(), a.fontSection},
		{locales.SettingsWorkspace(), a.workspaceSection},
		{pluginsSectionLabel(a), a.pluginCenterSection},
		{locales.SettingsSnippets(), a.snippetSection},
		{locales.SettingsAI(), a.aiSection},
		{locales.SettingsMCP(), a.mcpSection},
		{locales.SettingsKeymap(), a.keymapSection},
		{locales.SettingsSync(), a.syncSection},
		{locales.SettingsDebug(), a.debugSection},
	}
}

// setLocalePref 保存语言选择并让 mygo 立即切换；headless 测试不碰窗口。
func (a *root) setLocalePref(tag string) {
	defer a.settingsChanged()
	prefs, warn := app.NormalizeLocalePrefs(app.LocalizationPrefs{Locale: tag})
	a.settings.LocalePref = prefs.Locale
	if warn != "" {
		a.setSettingsNotice("locale", warn, true)
	} else {
		a.setSettingsNotice("locale", "", false)
	}
	if a.settings.LocalePrefsPath != "" {
		if err := app.SaveLocalePrefs(a.settings.LocalePrefsPath, prefs); err != nil {
			a.setSettingsNotice("locale", locales.SettingsSaveLocaleFailed(err.Error()), true)
		}
	}
	if a.hasWindow() {
		mygo.App.SetLocale(prefs.Locale)
	}
}

// settingsView 是独立设置窗口：左边分区导航，右边内容，左下角版本号。
// settingsNavWidth 是设置窗口左侧分区导航的宽度。
const settingsNavWidth float32 = 120

func (a *root) settingsView() {
	a.settings.uiCtx = ui.Current()
	a.applyTheme()
	a.applyMenuPresentation()
	ui.DynamicOn(func() int { return a.settings.Version.Get() }, func(int) {
		a.setWindowTheme()
		a.settingsViewBody()
	})
	// 同步密钥/敏感信息弹窗由设置页触发，必须在这里也渲染；主窗口此时可能在后面。
	// 它们各自跟随打开信号，但视图体读取开关仍需在跟踪作用域里。
	ui.Dynamic(func() {
		a.settings.Version.Get()
		a.syncKeyModal()
		a.bundlePassModal()
		a.syncFindingsModal()
		a.snippetEditorModal()
		a.aiContextPreviewModal()
	})
	a.windowRim()
}

func (a *root) settingsViewBody() {
	sections := a.settingsSections()
	selected := ui.NewSelector(a.settings.Section)
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		a.settingsTitleBar()
		// 标题栏占固定高度后，内容行必须用 Grow 取剩余空间；Fill 的 100%
		// 会从标题栏下方再占满整窗高度，底部 38px 被挤出窗口。
		ui.Row().Style(s.Width(s.Fill), s.Grow(1), s.Gap(0)).Children(func() {
			// 左：分区导航（无按钮外观、行间分隔线、选中高亮），底部版本号。
			ui.Column().Style(s.Width(settingsNavWidth), s.Height(s.Fill)).Children(func() {
				for i, sec := range sections {
					i := i
					row := sideNavRowBound(sec.label, nil, s.Transparent, func() bool { return selected.Is(i) }).
						Style(s.Padding(10, 10, 10, 16))
					row.OnClick(func() {
						a.settings.Section.Set(i)
					})
				}
				ui.Spacer()
				ui.Text(app.Version()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.Padding(10, 10))
			})
			ui.Box().Style(s.Width(1), s.Height(s.Fill), s.Background(s.Palette.Border))
			// 右：当前分区的内容，整块可滚。切分区只重建右侧正文。
			ui.ScrollView().TrackScroll(a.settingsScroll).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				ui.DynamicOn(func() int { return a.settings.Section.Get() }, func(i int) {
					if i < 0 || i >= len(sections) {
						i = 0
					}
					ui.Column().Style(s.Width(s.Fill), s.Padding(14), s.Gap(10)).Children(func() {
						sections[i].build()
					})
				})
			})
		})
	})
}

// settingsNumberWidth 是设置页数字输入框的固定宽度：mygo 的 NumberInput
// 内含 −/+ 两个按钮，太窄时文字区会被挤到看不全。
const settingsNumberWidth float32 = 140

// bindChange attaches fn to a control's signal, skipping the initial build value.
func bindChange[T comparable](sig *ui.Signal[T], fn func(T)) {
	seen := false
	ui.Watch(func() T { return sig.Get() }, func(v, _ T) {
		if !seen {
			seen = true
			return
		}
		fn(v)
	})
}

// fontSection 是全局字体设置：编辑区、结果区、功能界面各一套。
func (a *root) fontSection() {
	cr := controlRadius()
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(locales.SettingsFontTitle()).Style(s.FontWeight(s.Bold))
		ui.Spacer()
		ui.Button(locales.SettingsRestoreDefaults()).Style(s.Radius(cr)).OnClick(func() {
			a.settings.FontPrefs = app.DefaultFontPrefs()
			a.applyFontPrefs()
			p := a.settings.ThemePrefs
			p.FontSize = app.DefaultThemeFontSize
			a.setThemePrefs(p)
		})
	})
	ui.Text(locales.SettingsFontHint()).Style(s.FontSize(12), s.TextColor(s.Palette.
		TextMuted))

	ui.Text(locales.SettingsEditor()).Style(s.FontWeight(s.Bold))
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		editorSize := ui.NewSignal(a.settings.FontPrefs.Editor.Size)
		bindChange(editorSize, func(v float64) {
			a.settings.FontPrefs.Editor.Size = v
			a.applyFontPrefs()
		})
		numberInput(editorSize, app.MinFontSize, app.MaxFontSize, 1).
			Label(locales.SettingsEditorFontSize()).Style(s.Width(settingsNumberWidth), s.Radius(cr))
		ui.Textf("%.0f pt", a.settings.FontPrefs.Editor.Size).Style(s.FontSize(12), s.TextColor(s.Palette.
			TextMuted))
	})
	ui.Text(locales.SettingsFontFamilyEditor()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	a.fontPicker(&a.settings.FontPrefs.Editor.Family, locales.SettingsFontFamilyEditor(),
		locales.SettingsFontEditorPlaceholder(), true)
	ui.Divider()

	ui.Text(locales.SettingsResultsArea()).Style(s.FontWeight(s.Bold))
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		resultSize := ui.NewSignal(a.settings.FontPrefs.Result.Size)
		bindChange(resultSize, func(v float64) {
			a.settings.FontPrefs.Result.Size = v
			a.applyFontPrefs()
		})
		numberInput(resultSize, 0, app.MaxFontSize, 1).
			Label(locales.SettingsResultFontSize()).Style(s.Width(settingsNumberWidth), s.Radius(cr))
		ui.Textf("%.0f pt", a.settings.FontPrefs.Result.Size).Style(s.FontSize(12), s.TextColor(s.Palette.
			TextMuted))
		ui.Text(locales.SettingsFollowUiFontSize()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	})
	ui.Text(locales.SettingsFontFamilyResult()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	a.fontPicker(&a.settings.FontPrefs.Result.Family, locales.SettingsFontFamilyResult(),
		locales.SettingsFontResultPlaceholder(), true)
	ui.Divider()

	ui.Text(locales.SettingsToolFonts()).Style(s.FontWeight(s.Bold))
	ui.Text(locales.SettingsToolFontsHint()).Style(s.FontSize(12), s.TextColor(s.Palette.
		TextMuted))
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		toolSize := ui.NewSignal(a.settings.FontPrefs.Tool.Size)
		bindChange(toolSize, func(v float64) {
			a.settings.FontPrefs.Tool.Size = v
			a.applyFontPrefs()
		})
		numberInput(toolSize, 0, app.MaxFontSize, 1).
			Label(locales.SettingsToolFontSize()).Style(s.Width(settingsNumberWidth), s.Radius(cr))
		ui.Textf("%.0f pt", a.settings.FontPrefs.Tool.Size).Style(s.FontSize(12), s.TextColor(s.Palette.
			TextMuted))
		ui.Text(locales.SettingsToolFontZero()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	})
	ui.Text(locales.SettingsFontFamilyTool()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	a.fontPicker(&a.settings.FontPrefs.Tool.Family, locales.SettingsFontFamilyTool(),
		locales.SettingsFontToolPlaceholder(), true)
	ui.Divider()

	ui.Text(locales.SettingsConsoleTabs()).Style(s.FontWeight(s.Bold))
	ui.Text(locales.SettingsConsoleTabsHint()).Style(s.FontSize(12), s.TextColor(s.Palette.
		TextMuted))
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		tabSize := ui.NewSignal(a.settings.FontPrefs.TabSize)
		bindChange(tabSize, func(v float64) {
			a.settings.FontPrefs.TabSize = v
			a.applyFontPrefs()
		})
		numberInput(tabSize, app.MinTabFontSize, app.MaxTabFontSize, 0.5).
			Label(locales.SettingsTabFontSize()).Style(s.Width(settingsNumberWidth), s.Radius(cr))
		ui.Textf("%.1f pt", a.settings.FontPrefs.TabSize).Style(s.FontSize(12), s.TextColor(s.Palette.
			TextMuted))
	})

	ui.Divider()

	ui.Text(locales.SettingsUiFont()).Style(s.FontWeight(s.Bold))
	ui.Text(locales.SettingsUiFontHint()).Style(s.FontSize(12), s.TextColor(s.Palette.
		TextMuted))
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		size := float64(a.settings.ThemePrefs.FontSize)
		uiSize := ui.NewSignal(size)
		bindChange(uiSize, func(v float64) {
			p := a.settings.ThemePrefs
			p.FontSize = int(v)
			a.setThemePrefs(p)
		})
		numberInput(uiSize, app.DefaultThemeFontSize, app.MaxThemeFontSize, 1).
			Label(locales.SettingsUiFontSize()).Style(s.Width(settingsNumberWidth), s.Radius(cr))
		ui.Text(locales.SettingsFollowTheme()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	})
	ui.Text(locales.SettingsFontFamilyUI()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	a.fontPicker(&a.settings.FontPrefs.UI, locales.SettingsFontFamilyUI(),
		locales.SettingsFontUiPlaceholder(), false)
	a.settingsNoticeLine("font")
}

// workspaceSection 把目录树、查询结果、控制台与数据源设置合并在「工作区」分区下，各自保留标题。
func (a *root) workspaceSection() {
	a.treeSection()
	ui.Divider()
	a.resultSection()
	ui.Divider()
	a.consolePrefsSection()
	ui.Divider()
	a.profilesSection()
}

// treeSection 是左侧对象树的展示设置。
func (a *root) treeSection() {
	ui.Text(locales.SettingsTreeTitle()).Style(s.FontWeight(s.Bold))
	ui.Text(locales.SettingsTreeHint()).
		Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	hide := ui.NewSignal(a.settings.TreePrefs.HideEmpty)
	ui.Checkbox(hide, locales.SettingsTreeHideEmpty()).OnChange(func() {
		p := a.settings.TreePrefs
		p.HideEmpty = hide.Peek()
		a.setTreePrefs(p)
	})
	a.settingsNoticeLine("tree")
}

// setTreePrefs 更新对象树设置、刷新树并写入 tree.json。
func (a *root) setTreePrefs(p app.TreePrefs) {
	defer a.settingsChanged()
	p = app.NormalizeTreePrefs(p)
	a.settings.TreePrefs = p
	a.tree.update(func(*treeState) {})
	if a.settings.TreePrefsPath == "" {
		return
	}
	if err := app.SaveTreePrefs(a.settings.TreePrefsPath, p); err != nil {
		a.setSettingsNotice("tree", locales.SettingsSaveTreeFailed(err.Error()), true)
	} else {
		a.setSettingsNotice("tree", "", false)
	}
	a.updateSettingsWindow()
}

// consolePrefsSection 是控制台正文自动保存设置。
func (a *root) consolePrefsSection() {
	cr := controlRadius()
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(locales.SettingsConsoleTitle()).Style(s.FontWeight(s.Bold))
		ui.Spacer()
		ui.Button(locales.SettingsRestoreDefaults()).Style(s.Radius(cr)).OnClick(func() {
			a.setConsolePrefs(app.DefaultConsolePrefs())
		})
	})
	ui.Text(locales.SettingsConsoleSaveHint()).
		Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		secs := float64(a.settings.ConsolePrefs.SaveDelaySeconds)
		secsSig := ui.NewSignal(secs)
		bindChange(secsSig, func(v float64) {
			p := a.settings.ConsolePrefs
			p.SaveDelaySeconds = int(v)
			a.setConsolePrefs(p)
		})
		numberInput(secsSig, float64(app.MinConsoleSaveDelaySeconds), float64(app.MaxConsoleSaveDelaySeconds), 1).
			Label(locales.SettingsSaveDelay()).Style(s.Width(settingsNumberWidth), s.Radius(cr))
		ui.Text(locales.SettingsSeconds(a.settings.ConsolePrefs.SaveDelaySeconds)).Style(s.FontSize(12), s.TextColor(s.Palette.
			TextMuted))
	})
	a.settingsNoticeLine("console")
}

// setConsolePrefs 更新控制台设置并应用到当前管理器。
func (a *root) setConsolePrefs(p app.ConsolePrefs) {
	defer a.settingsChanged()
	p = app.NormalizeConsolePrefs(p)
	a.settings.ConsolePrefs = p
	a.applyConsolePrefs()
	if a.settings.ConsolePrefsPath == "" {
		return
	}
	if err := app.SaveConsolePrefs(a.settings.ConsolePrefsPath, p); err != nil {
		a.setSettingsNotice("console", locales.SettingsSaveConsoleFailed(err.Error()), true)
	} else {
		a.setSettingsNotice("console", "", false)
	}
	a.updateSettingsWindow()
}

// applyConsolePrefs 把保存延迟应用到控制台管理器。
func (a *root) applyConsolePrefs() {
	if m := a.consoleMgr(); m != nil {
		m.SetSaveDelay(time.Duration(a.settings.ConsolePrefs.SaveDelaySeconds) * time.Second)
	}
}

// resultSection 是查询结果的加载预算设置。
func (a *root) resultSection() {
	cr := controlRadius()
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(locales.SettingsResultsTitle()).Style(s.FontWeight(s.Bold))
		ui.Spacer()
		ui.Button(locales.SettingsRestoreDefaults()).Style(s.Radius(cr)).OnClick(func() {
			a.setResultPrefs(app.DefaultResultPrefs())
		})
	})
	ui.Text(locales.SettingsPageSizeHint()).
		Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		mb := float64(a.settings.ResultPrefs.BudgetMB)
		mbSig := ui.NewSignal(mb)
		bindChange(mbSig, func(v float64) {
			p := a.settings.ResultPrefs
			p.BudgetMB = int(v)
			a.setResultPrefs(p)
		})
		numberInput(mbSig, float64(app.MinResultBudgetMB), float64(app.MaxResultBudgetMB), 1).
			Label(locales.SettingsBudget()).Style(s.Width(settingsNumberWidth), s.Radius(cr))
		ui.Text(locales.SettingsBudgetValue(a.settings.ResultPrefs.BudgetMB)).Style(s.FontSize(12), s.TextColor(s.Palette.
			TextMuted))
	})
	ui.Text(locales.SettingsBudgetHint()).
		Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		size := float64(a.settings.ResultPrefs.PageSize)
		sizeSig := ui.NewSignal(size)
		bindChange(sizeSig, func(v float64) {
			p := a.settings.ResultPrefs
			p.PageSize = int(v)
			a.setResultPrefs(p)
		})
		numberInput(sizeSig, float64(app.MinResultPageSize), float64(app.MaxResultPageSize), 50).
			Label(locales.SettingsRowsPerPage()).Style(s.Width(settingsNumberWidth), s.Radius(cr))
		ui.Text(locales.SettingsRowsPerPageValue(
			a.settings.ResultPrefs.PageSize, app.MinResultPageSize, app.MaxResultPageSize)).
			Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	})
	a.settingsNoticeLine("result")
}

// setResultPrefs 更新结果预算：立即作用于后续查询，并写入 results.json。
func (a *root) setResultPrefs(p app.ResultPrefs) {
	defer a.settingsChanged()
	p = app.NormalizeResultPrefs(p)
	a.settings.ResultPrefs = p
	a.applyResultLimits()
	if a.settings.ResultPrefsPath == "" {
		return
	}
	if err := app.SaveResultPrefs(a.settings.ResultPrefsPath, p); err != nil {
		a.setSettingsNotice("result", locales.SettingsSaveResultFailed(err.Error()), true)
	} else {
		a.setSettingsNotice("result", "", false)
	}
	a.updateSettingsWindow()
}

// debugSection 把渲染方式、日志入口与开发用的编辑器性能面板合并在「调试」
// 分区下，各自保留标题。
func (a *root) debugSection() {
	a.rendererGroup()
	ui.Divider()
	a.healthGroup()
	ui.Divider()
	a.logGroup()
	ui.Divider()
	a.devSection()
	ui.Divider()
	a.perfDiffSection()
}

// rendererGroup 是渲染方式：GPU 光栅化开关与 Linux Vulkan 呈现方式；
// 两者都在下次启动 db-g 时生效。
func (a *root) rendererGroup() {
	cr := controlRadius()
	prefs := a.settings.ThemePrefs

	ui.Text(locales.SettingsRenderer()).Style(s.FontWeight(s.Bold))
	renderer := 0
	switch prefs.Renderer {
	case app.RendererGPU:
		renderer = 1
	case app.RendererSoftware:
		renderer = 2
	}
	rendererSig := ui.NewSignal(renderer)
	bindChange(rendererSig, func(v int) {
		prefs.Renderer = []string{app.RendererAuto, app.RendererGPU, app.RendererSoftware}[v]
		a.setThemePrefs(prefs)
	})
	ui.Segmented(rendererSig, locales.SettingsRendererAuto(), locales.SettingsRendererGpu(),
		locales.SettingsRendererSoftware()).Style(s.Radius(cr))
	ui.Text(locales.SettingsRendererHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))

	ui.Text(locales.SettingsVulkanPresent()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	present := 0
	switch prefs.VulkanPresent {
	case app.VulkanPresentSyncFile:
		present = 1
	case app.VulkanPresentFence:
		present = 2
	}
	presentSig := ui.NewSignal(present)
	bindChange(presentSig, func(v int) {
		prefs.VulkanPresent = []string{app.VulkanPresentAuto, app.VulkanPresentSyncFile, app.VulkanPresentFence}[v]
		a.setThemePrefs(prefs)
	})
	ui.Segmented(presentSig, locales.SettingsVulkanPresentAuto(), locales.SettingsVulkanPresentSyncFile(),
		locales.SettingsVulkanPresentFence()).Style(s.Radius(cr))
	ui.Text(locales.SettingsVulkanPresentHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
}

// logGroup 显示调试日志开关、日志目录与打开入口。
func (a *root) logGroup() {
	cr := controlRadius()

	ui.Text(locales.SettingsDebugTitle()).Style(s.FontWeight(s.Bold))
	debugSig := ui.NewSignal(a.settings.LogPrefs.Debug)
	bindChange(debugSig, func(v bool) { a.setLogPrefs(v) })
	ui.Checkbox(debugSig, locales.SettingsDebugLogs()).Style(s.Radius(cr))
	ui.Text(locales.SettingsDebugLogsHint()).Style(s.FontSize(11), s.TextColor(s.Palette.
		TextMuted))
	a.settingsNoticeLine("debug")
	ui.Text(locales.SettingsLogHint()).Style(s.FontSize(12), s.TextColor(s.Palette.
		TextMuted))
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(app.LogDir()).Style(s.FontSize(12), s.SingleLine(true), s.Grow(1))
		ui.Button(locales.SettingsOpenLogFolder()).Style(s.Radius(cr)).OnClick(func() {
			mygo.Shell.ShowItemInFolder(app.LogDir())
		})
	})
}

// setLogPrefs 立即切换调试日志并写回 logging.json。
func (a *root) setLogPrefs(debug bool) {
	defer a.settingsChanged()
	prefs := app.LogPrefs{Debug: debug}
	a.settings.LogPrefs = prefs
	app.SetDebugLogs(debug)
	if debug {
		app.LogDebug("settings", "debug logging enabled")
	}
	if a.settings.LogPrefsPath != "" {
		if err := app.SaveLogPrefs(a.settings.LogPrefsPath, prefs); err != nil {
			a.setSettingsNotice("debug", locales.SettingsSaveLogFailed(err.Error()), true)
			return
		}
	}
	a.setSettingsNotice("debug", "", false)
	a.updateSettingsWindow()
}

// devSection 是开发用的编辑器性能面板：HUD、演示预设、补全缓存。
func (a *root) devSection() {
	cr := controlRadius()
	disabled := a.tabs.ActiveConsole == ""
	ui.Text(locales.SettingsDevPerf()).Style(s.FontWeight(s.Bold))
	ui.Text(locales.SettingsPerfStats(
		a.code.LineCount(), a.code.ByteLen(), fmt.Sprint(a.code.Version()),
	)).Style(s.FontSize(12), s.SingleLine(true))
	ui.Row().Style(s.Gap(6)).Children(func() {
		ui.Button(locales.SettingsRefresh()).Style(s.Radius(cr)).OnClick(func() {
			a.updateSettingsWindow()
		})
	})

	ui.Text(locales.SettingsPresets()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	ui.Row().Style(s.Gap(6)).Children(func() {
		for _, n := range []int{3_000, 12_000, 100_000} {
			label := fmt.Sprintf("%dk", n/1_000)
			ui.Button(label).Style(s.Radius(cr)).Disabled(disabled).OnClick(func() {
				a.applyEditorPreset(n)
			})
		}
	})

	ui.Text(locales.SettingsCompletions()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	ui.Row().Style(s.Gap(6)).Children(func() {
		ui.Button(locales.SettingsRefreshCompletions()).Style(s.Radius(cr)).OnClick(func() {
			a.refreshCompletions()
		})
	})
	if disabled {
		ui.Text(locales.SettingsNoActiveConsole()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	}
	if a.consoleErr != "" {
		ui.Text(a.consoleErr).Style(s.TextColor(s.Palette.Danger), s.FontSize(12))
	}
}

// applyFontPrefs 把编辑区字体应用到编辑器，并把全部字体设置落盘。
// 结果区/功能界面的字体由各自的渲染路径读取，不需要缓存副本。
func (a *root) applyFontPrefs() {
	a.applyFontPrefsNow(true)
}

// applyFontFamilyPrefs 应用字体族但不重建设置视图：字体下拉列表在用户输入
// 过滤时保持打开，重建会把正在输入的组合框换掉。
func (a *root) applyFontFamilyPrefs() {
	a.applyFontPrefsNow(false)
}

func (a *root) applyFontPrefsNow(rebuildSettings bool) {
	if rebuildSettings {
		defer a.settingsChanged()
	}
	a.code.state.Font = myeditor.Font{
		Family: strings.TrimSpace(a.settings.FontPrefs.Editor.Family),
		Size:   float32(a.settings.FontPrefs.Editor.Size),
	}
	// 工具页的编辑器直接复用 State：改字体即时生效；差异输出靠 fontVersion 重排。
	toolFont := a.toolEditorFont()
	for _, tt := range a.tabs.TempTabs {
		if t, ok := tt.(*toolTab); ok {
			for _, st := range t.editors {
				st.Font = toolFont
			}
		}
	}
	if a.fontVersion != nil {
		a.fontVersion.Update(func(n int) int { return n + 1 })
	}
	// 编辑器字号/字体在挂载时定下：工具页正开着就重建它（文本在 State 里不丢）。
	if a.activeToolTab() != nil {
		a.tempChanged()
	}
	if a.settings.FontPrefsPath == "" {
		return
	}
	if err := app.SaveFontPrefs(a.settings.FontPrefsPath, a.settings.FontPrefs); err != nil {
		a.setSettingsNotice("font", locales.SettingsSaveFontFailed(err.Error()), true)
	} else {
		a.setSettingsNotice("font", "", false)
	}
	if rebuildSettings {
		a.updateSettingsWindow()
	}
}

// withResultFont 给结果区的元素套上结果区字体；字号 0 时保留继承的字号。
func (a *root) withResultFont(el ui.Element) ui.Element {
	if fam := strings.TrimSpace(a.settings.FontPrefs.Result.Family); fam != "" {
		el = el.Style(s.Font(fam))
	}
	if a.settings.FontPrefs.Result.Size > 0 {
		el = el.Style(s.FontSize(float32(a.settings.FontPrefs.Result.Size)))
	}
	return el
}

// applyEditorPreset 把 n 行的演示 SQL 写进当前激活控制台并立即落盘（spike 回归用）。
func (a *root) applyEditorPreset(n int) {
	if a.tabs.ActiveConsole == "" {
		return
	}
	a.setActiveText(sql.BuildSQL(n))
	a.syncActiveBuffer()
	_ = a.flushActive()
}

// settingsWin 是设置窗口需要的最小能力（便于 headless 测试注入假窗口）。
type settingsWin interface {
	Focus()
	Update(func())
	Minimize()
	IsMaximized() bool
	ToggleMaximize()
	Close()
	SetTitle(string)
	SetBackgroundColor(string) error
	SetPosition(int, int)
	SetSize(int, int)
}

// requestSettings 请求打开（或聚焦）设置窗口。
// 有宿主窗口时通过 win.Update 排队到主循环（不在帧构建中途建窗）；
// 没有宿主窗口（headless 测试）时记请求，由帧首 maybeOpenSettings 处理。
func (a *root) requestSettings() {
	if a.settings.OpenWin != nil {
		a.openSettings()
		return
	}
	if a.hasWindow() {
		win := a.win
		a.safeUpdateOnly(win, func() { a.openSettings() })
		return
	}
	a.settings.Requested = true
}

// openSettings 打开（或聚焦）设置窗口（单例）。
func (a *root) openSettings() {
	a.ai.ShowKey = false // 每次打开设置都回到隐藏状态
	a.ai.Settings.load(a.ai.Prefs)
	a.ai.ReasoningLabel = aiReasoningLabel(a.ai.Prefs.ReasoningEffort)
	if a.settings.Win != nil {
		a.settings.Win.Focus()
		return
	}
	a.loadAIContextFiles(true)
	open := a.settings.OpenWin
	if open == nil {
		open = a.newSettingsWindow
	}
	a.settings.Win = open(mygo.WindowOptions{
		Title:           locales.SettingsTitle() + " — " + app.DisplayName,
		Width:           760,
		Height:          600,
		StateKey:        settingsStateKey,
		Frameless:       true,
		Transparent:     true,
		CornerRadius:    a.settings.ThemePrefs.Radius,
		BackgroundColor: WindowBackgroundColor(a.settings.ThemePrefs),
		Content:         ui.View(func() { a.guardView(func() { a.settingsView() }) }),
	})
	// mygo 在 X11 上恢复尺寸但不恢复位置；两者都显式补上。
	a.restoreSettingsBounds(a.settings.Win)
	a.bumpWindow()
}

// maybeOpenSettings 消费 headless 的「打开设置」请求。
func (a *root) maybeOpenSettings() {
	if !a.settings.Requested {
		return
	}
	a.settings.Requested = false
	if a.settings.OpenWin == nil && a.headless() {
		return
	}
	a.openSettings()
}

// newSettingsWindow 是生产实现的窗口工厂：建窗并在关闭后清空单例指针。
func (a *root) newSettingsWindow(opts mygo.WindowOptions) settingsWin {
	win := mygo.NewWindow(opts)
	win.OnFocus(func() {
		a.deferUI(func() { a.reinstateIME(a.settings.uiCtx) })
	})
	win.OnClose(func(*mygo.CloseEvent) {
		forgetIME(a.settings.uiCtx)
		a.settings.uiCtx = nil
		a.safeUpdateOnly(win, func() {
			a.settings.Win = nil
			a.bumpWindow()
		})
	})
	return win
}

// updateSettingsWindow 让设置窗口重画（HUD/策略变化后）。
func (a *root) updateSettingsWindow() {
	if w := a.settings.Win; w != nil {
		a.safeUpdateOnlyFunc(w.Update, func() {})
	}
}

// 外观分区的强调色选项：值对应 app.ThemePrefs.Accent（空 = 主题/桌面强调色）。
type themeAccentOption struct {
	label func() string
	value string
}

var themeAccentOptions = []themeAccentOption{
	{locales.ThemeDefault, ""},
	{locales.ThemeBlue, "blue"},
	{locales.ThemeIndigo, "indigo"},
	{locales.ThemeViolet, "violet"},
	{locales.ThemeRose, "rose"},
	{locales.ThemePink, "pink"},
	{locales.ThemeOrange, "orange"},
	{locales.ThemeAmber, "amber"},
	{locales.ThemeGreen, "green"},
	{locales.ThemeTeal, "teal"},
}

// modeIndex 把设置里的模式换成 Segmented 的下标。
func modeIndex(mode string) int {
	switch mode {
	case app.ThemeModeLight:
		return 1
	case app.ThemeModeDark:
		return 2
	}
	return 0
}

// themeMode 是 modeIndex 的反向：0 跟随系统、1 浅色、2 深色。
func themeMode(idx int) string {
	switch idx {
	case 1:
		return app.ThemeModeLight
	case 2:
		return app.ThemeModeDark
	}
	return app.ThemeModeSystem
}

// densityIndex 把密度换成 Segmented 下标。
func densityIndex(d string) int {
	switch d {
	case app.ThemeDensityCompact:
		return 0
	case app.ThemeDensityRoomy:
		return 2
	}
	return 1
}

// themeDensity 是 densityIndex 的反向。
func themeDensity(idx int) string {
	switch idx {
	case 0:
		return app.ThemeDensityCompact
	case 2:
		return app.ThemeDensityRoomy
	}
	return app.ThemeDensityNormal
}

// paletteEditor 是自定义配色的分组颜色输入；留空沿用默认或由基础色派生。
func (a *root) paletteEditor(cr float32) {
	ui.Text(locales.SettingsCustomPalette()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	type field struct {
		label       func() string
		light, dark *string
	}
	groups := []struct {
		title  func() string
		fields []field
	}{
		{locales.SettingsPaletteBasics, []field{
			{locales.PaletteBackground, &a.settings.PaletteLight.Background, &a.settings.PaletteDark.Background},
			{locales.PaletteSurface, &a.settings.PaletteLight.Surface, &a.settings.PaletteDark.Surface},
			{locales.PaletteBorder, &a.settings.PaletteLight.Border, &a.settings.PaletteDark.Border},
		}},
		{locales.SettingsPaletteTextGroup, []field{
			{locales.PaletteText, &a.settings.PaletteLight.Text, &a.settings.PaletteDark.Text},
			{locales.PaletteMutedText, &a.settings.PaletteLight.TextMuted, &a.settings.PaletteDark.TextMuted},
		}},
		{locales.SettingsPaletteStatus, []field{
			{locales.PaletteDanger, &a.settings.PaletteLight.Danger, &a.settings.PaletteDark.Danger},
			{locales.PaletteWarning, &a.settings.PaletteLight.Warning, &a.settings.PaletteDark.Warning},
			{locales.PaletteSuccess, &a.settings.PaletteLight.Success, &a.settings.PaletteDark.Success},
		}},
	}
	for _, g := range groups {
		ui.Text(g.title()).Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text))
		for _, f := range g.fields {
			f := f
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				name := f.label()
				ui.Text(name).Style(s.Width(68), s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				// 输入回调发生在构建之后，必须在回调里直接应用；
				// 早先在构建期看本地 changed 标志，导致改动既不生效也不落盘。
				light := ui.NewSignal(*f.light)
				textInput(light).Placeholder(locales.PaletteLightField(name)).Label(locales.PaletteLightField(name)).
					Style(s.Radius(cr), s.Width(s.Fill), s.Height(s.Fill)).OnChange(func() {
					*f.light = light.Peek()
					a.applyPaletteDrafts()
				})
				dark := ui.NewSignal(*f.dark)
				textInput(dark).Placeholder(locales.PaletteDarkField(name)).Label(locales.PaletteDarkField(name)).
					Style(s.Radius(cr), s.Width(s.Fill), s.Height(s.Fill)).OnChange(func() {
					*f.dark = dark.Peek()
					a.applyPaletteDrafts()
				})
			})
		}
	}
	if a.settings.PaletteErr != "" {
		ui.Text(a.settings.PaletteErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger), s.SingleLine(true))
	}
	ui.Button(locales.SettingsResetPalette()).Style(s.Radius(cr)).OnClick(func() {
		a.settings.PaletteLight, a.settings.PaletteDark = defaultCustomPalettes()
		a.settings.PaletteErr = ""
		a.applyPaletteDrafts()
	})
}

// schemeGallery 画配色方案卡片墙：每张卡片用该方案自己的颜色预览，
// 当前深浅模式决定取浅色还是深色一档。
func (a *root) schemeGallery(cr float32, prefs app.ThemePrefs) {
	dark := themeOf(ui.Current()).Dark
	baseAccent := lobeUITheme(dark).Accent
	ui.Row().Style(s.Gap(8), s.Wrap(true)).Children(func() {
		for _, opt := range themeSchemeOptions {
			opt := opt
			preview := prefs
			preview.Scheme = opt.key
			pal := schemePalette(preview, dark)
			accent := baseAccent
			if c, ok := themeAccentPresets[prefs.Accent]; ok {
				accent = c
			} else if strings.HasPrefix(prefs.Accent, "#") {
				accent = s.Hex(prefs.Accent)
			}
			if hex := schemeAccent(preview, dark); hex != "" && prefs.Accent == "" {
				accent = s.Hex(hex)
			}
			selected := prefs.Scheme == opt.key

			card := ui.ButtonBase().Label(opt.label()).Style(
				s.Width(118), s.Height(48), s.Padding(6, 7), s.Gap(4), s.Radius(cr),
				s.Background(s.Hex(pal.Background)),
				s.BorderWidth(1), s.BorderColor(s.Hex(pal.Border)),
			)
			if selected {
				card.Style(s.BorderWidth(2), s.BorderColor(s.Palette.Accent))
			} else {
				card.Style(s.Hover(s.BorderColor(s.Hex(pal.TextMuted))))
			}
			card.OnClick(func() {
				prefs.Scheme = opt.key
				if prefs.Scheme == app.ThemeSchemeCustom {
					a.loadPaletteDrafts(a.settings.ThemePrefs)
					prefs.CustomLight, prefs.CustomDark = a.settings.PaletteLight, a.settings.PaletteDark
				}
				a.setThemePrefs(prefs)
			})
			card.Children(func() {
				ui.Row().Style(s.Gap(4)).Children(func() {
					for _, color := range []s.Color{
						s.Hex(pal.Surface), s.Hex(pal.Border), s.Hex(pal.TextMuted), accent,
					} {
						ui.Box().Style(s.Width(10), s.Height(10), s.Radius(3),
							s.Background(color), s.BorderWidth(1), s.BorderColor(s.Palette.Border))
					}
				})
				ui.Text(opt.label()).Style(s.FontSize(12), s.TextColor(s.Hex(pal.Text)), s.SingleLine(true))
			})
		}
	})
}

// appearanceSection 是外观设置：模式 / 配色方案 / 强调色 / 密度 / 圆角 / 界面字号 + 预览。
func (a *root) appearanceSection() {
	c := ui.Current()
	cr := controlRadius()
	prefs := a.settings.ThemePrefs
	ui.Text(locales.SettingsAppearance()).Style(s.FontWeight(s.Bold))
	ui.Text(locales.SettingsAppearanceHint()).Style(s.FontSize(12), s.TextColor(s.Palette.
		TextMuted))

	// 语言：外观的第一项，切完立即生效（跟随系统 / 简体中文 / English）。
	ui.Text(locales.SettingsLanguage()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted)).
		Tooltip(locales.LanguageHint())
	lang := 0
	switch a.settings.LocalePref {
	case app.LocaleZhHans:
		lang = 1
	case app.LocaleEn:
		lang = 2
	}
	langSig := ui.NewSignal(lang)
	bindChange(langSig, func(v int) {
		tag := []string{app.LocaleSystem, app.LocaleZhHans, app.LocaleEn}[v]
		a.setLocalePref(tag)
	})
	ui.Segmented(langSig, locales.LanguageSystem(), locales.LanguageChinese(), locales.LanguageEnglish()).
		Style(s.Radius(cr))
	a.settingsNoticeLine("locale")

	// 模式
	ui.Text(locales.SettingsTheme()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	mode := modeIndex(prefs.Mode)
	modeSig := ui.NewSignal(mode)
	bindChange(modeSig, func(v int) {
		prefs.Mode = themeMode(v)
		a.setThemePrefs(prefs)
	})
	ui.Segmented(modeSig, locales.LanguageSystem(), locales.SettingsModeLight(), locales.SettingsModeDark()).Style(s.Radius(cr))

	// 配色方案
	ui.Text(locales.SettingsScheme()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	a.schemeGallery(cr, prefs)
	if prefs.Scheme == app.ThemeSchemeCustom {
		if !a.settings.PaletteLoaded {
			a.loadPaletteDrafts(prefs)
		}
		a.paletteEditor(cr)
	}

	// 强调色
	ui.Text(locales.SettingsAccent()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
		for _, opt := range themeAccentOptions {
			opt := opt
			sw := ui.ButtonBase().Label(locales.SettingsAccentLabel(opt.label())).Style(s.Width(20), s.Height(20), s.Radius(10))
			if opt.value == "" {
				sw.Style(s.Background(s.Palette.Accent))
			} else {
				sw.Style(s.Background(themeAccentPresets[opt.value]))
			}
			if opt.value == prefs.Accent {
				sw.Style(s.BorderWidth(2), s.BorderColor(s.Palette.Text))
			}
			sw.OnClick(func() {
				prefs.Accent = opt.value
				a.settings.ThemeHex = ""
				a.settings.ThemeHexErr = ""
				a.setThemePrefs(prefs)
			})
		}
		hexSig := ui.NewSignal(a.settings.ThemeHex)
		bindChange(hexSig, func(v string) {
			a.settings.ThemeHex = v
			want := strings.ToLower(strings.TrimSpace(v))
			if want == "" {
				a.settings.ThemeHexErr = ""
				prefs.Accent = ""
				a.setThemePrefs(prefs)
			} else if p, warn := (app.ThemePrefs{
				Mode: prefs.Mode, Accent: want, Density: prefs.Density,
				Radius: prefs.Radius, FontSize: prefs.FontSize,
			}).Normalize(); len(warn) > 0 {
				a.settings.ThemeHexErr = locales.SettingsHexError()
			} else {
				a.settings.ThemeHexErr = ""
				a.setThemePrefs(p)
			}
		})
		textInput(hexSig).Placeholder("#rrggbb").Label(locales.SettingsCustomAccent()).
			Style(s.Width(110), s.Radius(cr))
		ui.Text(locales.SettingsApplies()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	})
	if a.settings.ThemeHexErr != "" {
		ui.Text(a.settings.ThemeHexErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger), s.SingleLine(true))
	}

	// 密度 / 圆角 / 字号
	ui.Text(locales.SettingsDensity()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	density := densityIndex(prefs.Density)
	densitySig := ui.NewSignal(density)
	bindChange(densitySig, func(v int) {
		prefs.Density = themeDensity(v)
		a.setThemePrefs(prefs)
	})
	ui.Segmented(densitySig, locales.SettingsDensityCompact(), locales.SettingsDensityNormal(), locales.SettingsDensityRoomy()).
		Style(s.Radius(cr))
	ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
		ui.Text(locales.SettingsRadius()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		radius := float64(prefs.Radius)
		radiusSig := ui.NewSignal(radius)
		bindChange(radiusSig, func(v float64) {
			prefs.Radius = int(v)
			a.setThemePrefs(prefs)
		})
		numberInput(radiusSig, app.MinThemeRadius, app.MaxThemeRadius, 1).Label(locales.SettingsRadius()).
			Style(s.Width(90), s.Radius(cr))
	})

	// 预览：直接使用当前主题（改动已经是全局的）。
	ui.Text(locales.SettingsPreview()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	ui.Box().Style(s.Width(s.Fill), s.Padding(12), s.Radius(themeOf(c).Radius), s.Background(s.Palette.
		Surface), s.BorderWidth(1), s.BorderColor(s.Palette.
		Border)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.PrimaryButton(locales.SettingsPrimaryButton()).Style(s.Radius(cr))
			ui.Button(locales.SettingsSecondaryButton()).Style(s.Radius(cr))
			ui.Badge(locales.SettingsBadge())
			ui.Text(locales.PaletteMutedText()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		})
		ui.Row().Style(s.Gap(6)).Children(func() {
			ui.Text(locales.SettingsSelectedRow()).Style(s.Padding(4, 8), s.Radius(themeOf(c).Radius), s.Background(s.Palette.
				Accent), s.TextColor(s.Palette.
				AccentText))
			ui.Text(locales.SettingsNormalRow()).Style(s.Padding(4, 8), s.TextColor(s.Palette.Text))
		})
	})

	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Button(locales.SettingsRestoreDefaults()).Style(s.Radius(cr)).OnClick(func() {
			a.settings.ThemeHex, a.settings.ThemeHexErr = "", ""
			a.settings.PaletteLoaded, a.settings.PaletteErr = false, ""
			a.setThemePrefs(app.DefaultThemePrefs())
		})
		ui.Button(locales.SettingsExportTheme()).Style(s.Radius(cr)).OnClick(func() {
			a.pickExportTheme()
		})
		ui.Button(locales.SettingsImportTheme()).Style(s.Radius(cr)).OnClick(func() {
			a.pickImportTheme()
		})
	})
	a.settingsNoticeLine("theme")
}

// exportThemeFile 只把主题写到文件，不读 root。
func exportThemeFile(path string, prefs app.ThemePrefs) error {
	return app.ExportThemePrefs(path, prefs)
}

// importThemeFile 只解析主题文件，不应用；warn 是被忽略项说明。
func importThemeFile(path string) (app.ThemePrefs, []string, error) {
	prefs, warn, err := app.ImportThemePrefs(path)
	if err != nil {
		return app.ThemePrefs{}, nil, err
	}
	return prefs, warn, nil
}

// applyImportedTheme 在 UI 线程应用导入的主题并给出提示。
func (a *root) applyImportedTheme(prefs app.ThemePrefs, warn []string) {
	a.settings.ThemeHex, a.settings.ThemeHexErr = "", ""
	a.settings.PaletteLoaded, a.settings.PaletteErr = false, ""
	a.setThemePrefs(prefs)
	if len(warn) > 0 {
		a.setSettingsNotice("theme", locales.SettingsImported(strings.Join(warn, "；")), true)
	}
	app.LogInfo("startup", "theme imported")
}

// pickExportTheme 弹保存对话框导出主题。
func (a *root) pickExportTheme() {
	win := a.settingsDialogParent()
	if win == nil {
		return
	}
	prefs := a.settings.ThemePrefs
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent: win, Title: locales.SettingsExportThemeTitle(), DefaultPath: "db-g-theme.json",
		})
		if err != nil || path == "" {
			a.safeUpdateOnly(win, func() { a.refocusSettings() })
			return
		}
		err = exportThemeFile(path, prefs)
		a.safeUpdate(win, func() {
			if err != nil {
				a.reportSettingsResult("theme", locales.SettingsExportFailed(err.Error()), true)
				a.refocusSettings()
				return
			}
			a.reportSettingsResult("theme", locales.SettingsExported(path), false)
			a.refocusSettings()
		})
	}()
}

// pickImportTheme 弹选择对话框导入主题。
func (a *root) pickImportTheme() {
	win := a.settingsDialogParent()
	if win == nil {
		return
	}
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, Title: locales.SettingsImportThemeTitle()})
		if err != nil || len(paths) == 0 {
			a.safeUpdateOnly(win, func() { a.refocusSettings() })
			return
		}
		prefs, warn, err := importThemeFile(paths[0])
		a.safeUpdate(win, func() {
			if err != nil {
				a.reportSettingsResult("theme", locales.SettingsImportFailed(err.Error()), true)
				a.refocusSettings()
				return
			}
			a.applyImportedTheme(prefs, warn)
			a.refocusSettings()
		})
	}()
}

// pluginsSectionLabel 在自动检查到可更新插件时给导航加数量。
func pluginsSectionLabel(a *root) string {
	if n := a.settings.PluginUpdateCount; n > 0 {
		return locales.SettingsPluginsWithUpdates(n)
	}
	return locales.SettingsPlugins()
}
