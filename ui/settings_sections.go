package ui

import (
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/app"
	"db-g/locales"
)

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

	if runtime.GOOS == "linux" {
		a11ySig := ui.NewSignal(prefs.DisableA11Y)
		bindChange(a11ySig, func(v bool) {
			p := a.settings.ThemePrefs
			p.DisableA11Y = v
			a.setThemePrefs(p)
		})
		ui.Checkbox(a11ySig, locales.SettingsDisableGTKA11Y()).Style(s.Radius(cr))
		ui.Text(locales.SettingsDisableGTKA11YHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	}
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
