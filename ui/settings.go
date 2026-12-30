package ui

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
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

// pluginsSectionLabel 在自动检查到可更新插件时给导航加数量。
func pluginsSectionLabel(a *root) string {
	if n := a.settings.PluginUpdateCount; n > 0 {
		return locales.SettingsPluginsWithUpdates(n)
	}
	return locales.SettingsPlugins()
}
