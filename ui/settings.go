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
		{locales.SettingsSnippets(), a.snippetSection},
		{locales.SettingsAI(), a.aiSection},
		{locales.SettingsKeymap(), a.keymapSection},
		{locales.SettingsSync(), a.syncSection},
		{locales.SettingsDebug(), a.debugSection},
	}
}

// setLocalePref 保存语言选择并让 mygo 立即切换；headless 测试不碰窗口。
func (a *root) setLocalePref(tag string) {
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
	a.applyTheme()
	sections := a.settingsSections()
	if a.settings.Section < 0 || a.settings.Section >= len(sections) {
		a.settings.Section = 0
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		a.settingsTitleBar()
		// 标题栏占固定高度后，内容行必须用 Grow 取剩余空间；Fill 的 100%
		// 会从标题栏下方再占满整窗高度，底部 38px 被挤出窗口。
		ui.Row().Style(s.Width(s.Fill), s.Grow(1), s.Gap(0)).Children(func() {
			// 左：分区导航（无按钮外观、行间分隔线、选中高亮），底部版本号。
			ui.Column().Style(s.Width(settingsNavWidth), s.Height(s.Fill)).Children(func() {
				for i, sec := range sections {
					row := sideNavRow(sec.label, nil, s.Transparent, i == a.settings.Section).Style(s.Padding(10, 10, 10, 16))
					// TODO(mygo 1.0): this handler changes a.settings.Section, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					row.OnClick(func() {
						a.settings.Section = i
					})
				}
				ui.Spacer()
				ui.Text(app.Version()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.Padding(10, 10))
			})
			ui.Box().Style(s.Width(1), s.Height(s.Fill), s.Background(s.Palette.Border))
			// 右：当前分区的内容，整块可滚。
			ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(14), s.Gap(10)).Children(func() {
					sections[a.settings.Section].build()
				})
			})
		})
	})
	// 同步密钥/敏感信息弹窗由设置页触发，必须在这里也渲染；主窗口此时可能在后面。
	a.syncKeyModal()
	a.bundlePassModal()
	a.syncFindingsModal()
	a.snippetEditorModal()
}

// settingsNumberWidth 是设置页数字输入框的固定宽度：mygo 的 NumberInput
// 内含 −/+ 两个按钮，太窄时文字区会被挤到看不全。
const settingsNumberWidth float32 = 140

// fontSection 是全局字体设置：编辑区、结果区、功能界面各一套。
func (a *root) fontSection() {
	cr := controlRadius()
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(locales.SettingsFontTitle()).Style(s.FontWeight(s.Bold))
		ui.Spacer()
		// TODO(mygo 1.0): this handler changes a.settings.FontPrefs, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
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
		// TODO(mygo 1.0): ui.NumberInput takes a signal in 1.0, not a pointer: keep a.settings.FontPrefs.Editor.Size in a *ui.Signal and pass it
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if legacyChanged(ui.NumberInput(ptrSignal(&a.settings.FontPrefs.Editor.Size), app.MinFontSize, app.MaxFontSize, 1).
			Label(locales.SettingsEditorFontSize()).Style(s.Width(settingsNumberWidth), s.Radius(cr))) {
			a.applyFontPrefs()
		}
		ui.Textf("%.0f pt", a.settings.FontPrefs.Editor.Size).Style(s.FontSize(12), s.TextColor(s.Palette.
			TextMuted))
	})
	ui.Text(locales.SettingsFontFamilyEditor()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.settings.FontPrefs.Editor.Family in a *ui.Signal and pass it
	// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if legacyChanged(ui.TextInput(ptrSignal(&a.settings.FontPrefs.Editor.Family)).
		Placeholder(locales.SettingsFontEditorPlaceholder()).Style(s.Radius(cr))) {
		a.applyFontPrefs()
	}
	ui.Divider()

	ui.Text(locales.SettingsResultsArea()).Style(s.FontWeight(s.Bold))
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		// TODO(mygo 1.0): ui.NumberInput takes a signal in 1.0, not a pointer: keep a.settings.FontPrefs.Result.Size in a *ui.Signal and pass it
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if legacyChanged(ui.NumberInput(ptrSignal(&a.settings.FontPrefs.Result.Size), 0, app.MaxFontSize, 1).
			Label(locales.SettingsResultFontSize()).Style(s.Width(settingsNumberWidth), s.Radius(cr))) {
			a.applyFontPrefs()
		}
		ui.Textf("%.0f pt", a.settings.FontPrefs.Result.Size).Style(s.FontSize(12), s.TextColor(s.Palette.
			TextMuted))
		ui.Text(locales.SettingsFollowUiFontSize()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	})
	ui.Text(locales.SettingsFontFamilyResult()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.settings.FontPrefs.Result.Family in a *ui.Signal and pass it
	// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if legacyChanged(ui.TextInput(ptrSignal(&a.settings.FontPrefs.Result.Family)).
		Placeholder(locales.SettingsFontResultPlaceholder()).Style(s.Radius(cr))) {
		a.applyFontPrefs()
	}
	ui.Divider()

	ui.Text(locales.SettingsConsoleTabs()).Style(s.FontWeight(s.Bold))
	ui.Text(locales.SettingsConsoleTabsHint()).Style(s.FontSize(12), s.TextColor(s.Palette.
		TextMuted))
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		// TODO(mygo 1.0): ui.NumberInput takes a signal in 1.0, not a pointer: keep a.settings.FontPrefs.TabSize in a *ui.Signal and pass it
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if legacyChanged(ui.NumberInput(ptrSignal(&a.settings.FontPrefs.TabSize), app.MinTabFontSize, app.MaxTabFontSize, 0.5).
			Label(locales.SettingsTabFontSize()).Style(s.Width(settingsNumberWidth), s.Radius(cr))) {
			a.applyFontPrefs()
		}
		ui.Textf("%.1f pt", a.settings.FontPrefs.TabSize).Style(s.FontSize(12), s.TextColor(s.Palette.
			TextMuted))
	})

	ui.Divider()

	ui.Text(locales.SettingsUiFont()).Style(s.FontWeight(s.Bold))
	ui.Text(locales.SettingsUiFontHint()).Style(s.FontSize(12), s.TextColor(s.Palette.
		TextMuted))
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		size := float64(a.settings.ThemePrefs.FontSize)
		// TODO(mygo 1.0): ui.NumberInput takes a signal in 1.0, not a pointer: keep size in a *ui.Signal and pass it
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if legacyChanged(ui.NumberInput(ptrSignal(&size), app.DefaultThemeFontSize, app.MaxThemeFontSize, 1).
			Label(locales.SettingsUiFontSize()).Style(s.Width(settingsNumberWidth), s.Radius(cr))) {
			p := a.settings.ThemePrefs
			p.FontSize = int(size)
			a.setThemePrefs(p)
		}
		ui.Text(locales.SettingsFollowTheme()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	})
	ui.Text(locales.SettingsFontFamilyUI()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.settings.FontPrefs.UI in a *ui.Signal and pass it
	// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if legacyChanged(ui.TextInput(ptrSignal(&a.settings.FontPrefs.UI)).
		Placeholder(locales.SettingsFontUiPlaceholder()).Style(s.Radius(cr))) {
		a.applyFontPrefs()
	}
	a.settingsNoticeLine("font")
}

// workspaceSection 把查询结果与控制台设置合并在「工作区」分区下，各自保留标题。
func (a *root) workspaceSection() {
	a.resultSection()
	ui.Divider()
	a.consolePrefsSection()
	ui.Divider()
	a.profilesSection()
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
		// TODO(mygo 1.0): ui.NumberInput takes a signal in 1.0, not a pointer: keep secs in a *ui.Signal and pass it
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if legacyChanged(ui.NumberInput(ptrSignal(&secs), float64(app.MinConsoleSaveDelaySeconds), float64(app.MaxConsoleSaveDelaySeconds), 1).
			Label(locales.SettingsSaveDelay()).Style(s.Width(settingsNumberWidth), s.Radius(cr))) {
			p := a.settings.ConsolePrefs
			p.SaveDelaySeconds = int(secs)
			a.setConsolePrefs(p)
		}
		ui.Text(locales.SettingsSeconds(a.settings.ConsolePrefs.SaveDelaySeconds)).Style(s.FontSize(12), s.TextColor(s.Palette.
			TextMuted))
	})
	a.settingsNoticeLine("console")
}

// setConsolePrefs 更新控制台设置并应用到当前管理器。
func (a *root) setConsolePrefs(p app.ConsolePrefs) {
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
		// TODO(mygo 1.0): ui.NumberInput takes a signal in 1.0, not a pointer: keep mb in a *ui.Signal and pass it
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if legacyChanged(ui.NumberInput(ptrSignal(&mb), float64(app.MinResultBudgetMB), float64(app.MaxResultBudgetMB), 1).
			Label(locales.SettingsBudget()).Style(s.Width(settingsNumberWidth), s.Radius(cr))) {
			p := a.settings.ResultPrefs
			p.BudgetMB = int(mb)
			a.setResultPrefs(p)
		}
		ui.Text(locales.SettingsBudgetValue(a.settings.ResultPrefs.BudgetMB)).Style(s.FontSize(12), s.TextColor(s.Palette.
			TextMuted))
	})
	ui.Text(locales.SettingsBudgetHint()).
		Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		size := float64(a.settings.ResultPrefs.PageSize)
		// TODO(mygo 1.0): ui.NumberInput takes a signal in 1.0, not a pointer: keep size in a *ui.Signal and pass it
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if legacyChanged(ui.NumberInput(ptrSignal(&size), float64(app.MinResultPageSize), float64(app.MaxResultPageSize), 50).
			Label(locales.SettingsRowsPerPage()).Style(s.Width(settingsNumberWidth), s.Radius(cr))) {
			p := a.settings.ResultPrefs
			p.PageSize = int(size)
			a.setResultPrefs(p)
		}
		ui.Text(locales.SettingsRowsPerPageValue(
			a.settings.ResultPrefs.PageSize, app.MinResultPageSize, app.MaxResultPageSize)).
			Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	})
	a.settingsNoticeLine("result")
}

// setResultPrefs 更新结果预算：立即作用于后续查询，并写入 results.json。
func (a *root) setResultPrefs(p app.ResultPrefs) {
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

// debugSection 把日志入口与开发用的编辑器性能面板合并在「调试」分区下，各自保留标题。
func (a *root) debugSection() {
	a.healthGroup()
	ui.Divider()
	a.logGroup()
	ui.Divider()
	a.devSection()
}

// logGroup 显示调试日志开关、日志目录与打开入口。
func (a *root) logGroup() {
	cr := controlRadius()

	ui.Text(locales.SettingsDebugTitle()).Style(s.FontWeight(s.Bold))
	// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep a.settings.LogPrefs.Debug in a *ui.Signal and pass it
	// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if legacyChanged(ui.Checkbox(ptrSignal(&a.settings.LogPrefs.Debug), locales.SettingsDebugLogs()).
		Style(s.Radius(cr))) {
		a.setLogPrefs(a.settings.LogPrefs.Debug)
	}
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
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if disabled {
		ui.Text(locales.SettingsNoActiveConsole()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if a.consoleErr != "" {
		ui.Text(a.consoleErr).Style(s.TextColor(s.Palette.Danger), s.FontSize(12))
	}
}

// applyFontPrefs 把编辑区字体应用到编辑器，并把全部字体设置落盘。
// 结果区/功能界面的字体由各自的渲染路径读取，不需要缓存副本。
func (a *root) applyFontPrefs() {
	a.code.state.Font = myeditor.Font{
		Family: strings.TrimSpace(a.settings.FontPrefs.Editor.Family),
		Size:   float32(a.settings.FontPrefs.Editor.Size),
	}
	if a.settings.FontPrefsPath == "" {
		return
	}
	if err := app.SaveFontPrefs(a.settings.FontPrefsPath, a.settings.FontPrefs); err != nil {
		a.setSettingsNotice("font", locales.SettingsSaveFontFailed(err.Error()), true)
	} else {
		a.setSettingsNotice("font", "", false)
	}
	a.updateSettingsWindow()
}

// withResultFont 给结果区的元素套上结果区字体；字号 0 时保留继承的字号。
func (a *root) withResultFont(el ui.Element) ui.Element {
	if fam := strings.TrimSpace(a.settings.FontPrefs.Result.Family); fam != "" {
		// TODO(mygo 1.0): .Font is an attribute now: put s.Font(…) in the element's Style, given a signal or a function of the state
		el = el.Style(s.Font(fam))
	}
	if a.settings.FontPrefs.Result.Size > 0 {
		// TODO(mygo 1.0): .FontSize is an attribute now: put s.FontSize(…) in the element's Style, given a signal or a function of the state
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
}

// requestSettings 请求打开（或聚焦）设置窗口。
// 有宿主窗口时通过 win.Update 排队到主循环（不在帧构建中途建窗）；
// 没有宿主窗口（headless 测试）时记请求，由帧首 maybeOpenSettings 处理。
func (a *root) requestSettings() {
	if a.hasWindow() {
		win := a.win
		a.safeUpdate(win, func() { a.openSettings() })
		return
	}
	a.settings.Requested = true
}

// openSettings 打开（或聚焦）设置窗口（单例）。
func (a *root) openSettings() {
	a.ai.ShowKey = false     // 每次打开设置都回到隐藏状态
	a.ai.ReasoningLabel = "" // 按当前语言重建推理强度下拉框文本
	if a.settings.Win != nil {
		a.settings.Win.Focus()
		return
	}
	open := a.settings.OpenWin
	if open == nil {
		open = a.newSettingsWindow
	}
	a.settings.Win = open(mygo.WindowOptions{
		Title:           locales.SettingsTitle() + " — " + app.DisplayName,
		Width:           760,
		Height:          600,
		StateKey:        "settings",
		Frameless:       true,
		CornerRadius:    a.settings.ThemePrefs.Radius + 4,
		BackgroundColor: WindowBackgroundColor(a.settings.ThemePrefs),
		Content:         ui.View(func() { a.guardView(func() { a.settingsView() }) }),
	})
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
	win.OnClose(func(*mygo.CloseEvent) {
		a.safeUpdate(win, func() { a.settings.Win = nil })
	})
	return win
}

// updateSettingsWindow 让设置窗口重画（HUD/策略变化后）。
func (a *root) updateSettingsWindow() {
	if w := a.settings.Win; w != nil {
		a.safeUpdateFunc(w.Update, func() {})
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
	{locales.ThemeViolet, "violet"},
	{locales.ThemeGreen, "green"},
	{locales.ThemeOrange, "orange"},
	{locales.ThemeRose, "rose"},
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

// paletteEditor 是自定义配色的五组颜色输入；留空沿用默认。
func (a *root) paletteEditor(cr float32, prefs app.ThemePrefs) {
	ui.Text(locales.SettingsCustomPalette()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	fields := []struct {
		label       func() string
		light, dark *string
	}{
		{locales.PaletteBackground, &a.settings.PaletteLight.Background, &a.settings.PaletteDark.Background},
		{locales.PaletteSurface, &a.settings.PaletteLight.Surface, &a.settings.PaletteDark.Surface},
		{locales.PaletteBorder, &a.settings.PaletteLight.Border, &a.settings.PaletteDark.Border},
		{locales.PaletteText, &a.settings.PaletteLight.Text, &a.settings.PaletteDark.Text},
		{locales.PaletteMutedText, &a.settings.PaletteLight.TextMuted, &a.settings.PaletteDark.TextMuted},
	}
	changed := false
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	for _, f := range fields {
		f := f
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			name := f.label()
			ui.Text(name).Style(s.Width(68), s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			if legacyChanged(ui.TextInput(ptrSignal(f.light)).Placeholder(locales.PaletteLightField(name)).Label(locales.PaletteLightField(name)).
				Style(s.Radius(cr), s.Width(s.Fill), s.Height(s.Fill))) {
				changed = true
			}
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			if legacyChanged(ui.TextInput(ptrSignal(f.dark)).Placeholder(locales.PaletteDarkField(name)).Label(locales.PaletteDarkField(name)).
				Style(s.Radius(cr), s.Width(s.Fill), s.Height(s.Fill))) {
				changed = true
			}
		})
	}
	if changed {
		a.applyPaletteDrafts(prefs)
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if a.settings.PaletteErr != "" {
		ui.Text(a.settings.PaletteErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger), s.SingleLine(true))
	}
	// TODO(mygo 1.0): this handler changes a.settings.PaletteLight, a.settings.PaletteDark, a.settings.PaletteErr, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	ui.Button(locales.SettingsResetPalette()).Style(s.Radius(cr)).OnClick(func() {
		a.settings.PaletteLight, a.settings.PaletteDark = defaultCustomPalettes()
		a.settings.PaletteErr = ""
		a.applyPaletteDrafts(prefs)
	})
}

// appearanceSection 是外观设置：模式 / 强调色 / 密度 / 圆角 / 界面字号 + 预览。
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
	// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep lang in a *ui.Signal and pass it
	// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if legacyChanged(ui.Segmented(ptrSignal(&lang),
		locales.LanguageSystem(), locales.LanguageChinese(), locales.LanguageEnglish()).
		Style(s.Radius(cr))) {
		tag := []string{app.LocaleSystem, app.LocaleZhHans, app.LocaleEn}[lang]
		a.setLocalePref(tag)
	}
	a.settingsNoticeLine("locale")

	// 模式
	ui.Text(locales.SettingsTheme()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	mode := modeIndex(prefs.Mode)
	// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep mode in a *ui.Signal and pass it
	// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if legacyChanged(ui.Segmented(ptrSignal(&mode), locales.LanguageSystem(), locales.SettingsModeLight(), locales.SettingsModeDark()).Style(s.Radius(cr))) {
		prefs.Mode = themeMode(mode)
		a.setThemePrefs(prefs)
	}

	// 配色方案
	ui.Text(locales.SettingsScheme()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	schemeLabels := make([]string, len(themeSchemeOptions))
	for i, opt := range themeSchemeOptions {
		schemeLabels[i] = opt.label()
	}
	scheme := themeSchemeIndex(prefs.Scheme)
	// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep scheme in a *ui.Signal and pass it
	// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if legacyChanged(ui.Segmented(ptrSignal(&scheme), schemeLabels...).Style(s.Radius(cr))) {
		prefs.Scheme = themeSchemeOptions[scheme].key
		if prefs.Scheme == app.ThemeSchemeCustom {
			a.loadPaletteDrafts(a.settings.ThemePrefs)
		}
		a.setThemePrefs(prefs)
	}
	if prefs.Scheme == app.ThemeSchemeCustom {
		if !a.settings.PaletteLoaded {
			a.loadPaletteDrafts(prefs)
		}
		a.paletteEditor(cr, prefs)
	}

	// 强调色
	ui.Text(locales.SettingsAccent()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, opt := range themeAccentOptions {
			opt := opt
			sw := ui.ButtonBase().Label(locales.SettingsAccentLabel(opt.label())).Style(s.Width(20), s.Height(20), s.Radius(10))
			if opt.value == "" {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				sw.Style(s.Background(s.Palette.Accent))
			} else {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				sw.Style(s.Background(themeAccentPresets[opt.value]))
			}
			if opt.value == prefs.Accent {
				// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
				sw.Style(s.BorderWidth(2), s.BorderColor(s.Palette.Text))
			}
			// TODO(mygo 1.0): this handler changes prefs.Accent, a.settings.ThemeHex, a.settings.ThemeHexErr, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			sw.OnClick(func() {
				prefs.Accent = opt.value
				a.settings.ThemeHex = ""
				a.settings.ThemeHexErr = ""
				a.setThemePrefs(prefs)
			})
		}
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.settings.ThemeHex in a *ui.Signal and pass it
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if legacyChanged(ui.TextInput(ptrSignal(&a.settings.ThemeHex)).Placeholder("#rrggbb").Label(locales.SettingsCustomAccent()).
			Style(s.Width(110), s.Radius(cr))) {
			want := strings.ToLower(strings.TrimSpace(a.settings.ThemeHex))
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
		}
		ui.Text(locales.SettingsApplies()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if a.settings.ThemeHexErr != "" {
		ui.Text(a.settings.ThemeHexErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger), s.SingleLine(true))
	}

	// 渲染方式：与外观一起保存，下次启动生效。
	gpu := !prefs.SoftwareRender
	// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep gpu in a *ui.Signal and pass it
	// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if legacyChanged(ui.Checkbox(ptrSignal(&gpu), locales.SettingsGpu()).Style(s.Radius(cr))) {
		prefs.SoftwareRender = !gpu
		a.setThemePrefs(prefs)
	}
	ui.Text(locales.SettingsGpuHint()).
		Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))

	// 密度 / 圆角 / 字号
	ui.Text(locales.SettingsDensity()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	density := densityIndex(prefs.Density)
	// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep density in a *ui.Signal and pass it
	// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if legacyChanged(ui.Segmented(ptrSignal(&density),
		locales.SettingsDensityCompact(), locales.SettingsDensityNormal(), locales.SettingsDensityRoomy()).
		Style(s.Radius(cr))) {
		prefs.Density = themeDensity(density)
		a.setThemePrefs(prefs)
	}
	ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
		ui.Text(locales.SettingsRadius()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		radius := float64(prefs.Radius)
		// TODO(mygo 1.0): ui.NumberInput takes a signal in 1.0, not a pointer: keep radius in a *ui.Signal and pass it
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if legacyChanged(ui.NumberInput(ptrSignal(&radius), app.MinThemeRadius, app.MaxThemeRadius, 1).Label(locales.SettingsRadius()).
			Style(s.Width(90), s.Radius(cr))) {
			prefs.Radius = int(radius)
			a.setThemePrefs(prefs)
		}
	})

	// 预览：直接使用当前主题（改动已经是全局的）。
	ui.Text(locales.SettingsPreview()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	// TODO(mygo 1.0): .Radius(c.Theme().Radius) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Box().Style(s.Width(s.Fill), s.Padding(12), s.Radius(c.Theme().Radius), s.Background(s.Palette.
		Surface), s.BorderWidth(1), s.BorderColor(s.Palette.
		Border)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.PrimaryButton(locales.SettingsPrimaryButton()).Style(s.Radius(cr))
			ui.Button(locales.SettingsSecondaryButton()).Style(s.Radius(cr))
			ui.Badge(locales.SettingsBadge())
			ui.Text(locales.PaletteMutedText()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		})
		ui.Row().Style(s.Gap(6)).Children(func() {
			// TODO(mygo 1.0): .Radius(c.Theme().Radius) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.SettingsSelectedRow()).Style(s.Padding(4, 8), s.Radius(c.Theme().Radius), s.Background(s.Palette.
				Accent), s.TextColor(s.Palette.
				AccentText))
			ui.Text(locales.SettingsNormalRow()).Style(s.Padding(4, 8), s.TextColor(s.Palette.Text))
		})
	})

	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		// TODO(mygo 1.0): this handler changes a.settings.PaletteLoaded, a.settings.PaletteErr, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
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
	win := a.win
	if win == nil {
		return
	}
	prefs := a.settings.ThemePrefs
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent: win, Title: locales.SettingsExportThemeTitle(), DefaultPath: "db-g-theme.json",
		})
		if err != nil || path == "" {
			return
		}
		err = exportThemeFile(path, prefs)
		a.safeUpdate(win, func() {
			if err != nil {
				a.reportSettingsResult("theme", locales.SettingsExportFailed(err.Error()), true)
				return
			}
			a.reportSettingsResult("theme", locales.SettingsExported(path), false)
		})
	}()
}

// pickImportTheme 弹选择对话框导入主题。
func (a *root) pickImportTheme() {
	win := a.win
	if win == nil {
		return
	}
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, Title: locales.SettingsImportThemeTitle()})
		if err != nil || len(paths) == 0 {
			return
		}
		prefs, warn, err := importThemeFile(paths[0])
		a.safeUpdate(win, func() {
			if err != nil {
				a.reportSettingsResult("theme", locales.SettingsImportFailed(err.Error()), true)
				return
			}
			a.applyImportedTheme(prefs, warn)
		})
	}()
}
