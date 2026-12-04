package ui

import (
	"errors"
	"math"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// TitleBarHeight 是主窗口右列顶栏的高度（DIP）：右侧编辑区顶部留出的一条，
// 整条作为拖拽区，右侧放窗口控制按钮。左侧数据源列表从窗口顶端开始，不占这条。
const TitleBarHeight = 38

// titleWindow 是自绘标题栏需要的窗口控制能力（主窗口与设置窗口共用）。
type titleWindow interface {
	Minimize()
	IsMaximized() bool
	ToggleMaximize()
	Close()
}

// 窗口控制图标沿用 git-k：正方形表示最大化，两个叠放方框表示还原，比折叠箭头直观。
var (
	windowMaximizeIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><rect x="6" y="6" width="12" height="12" rx="1"/></svg>`))
	windowRestoreIcon  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><rect x="5" y="8" width="11" height="11" rx="1"/><path d="M9 8V5h10v10h-3"/></svg>`))
)

// windowButtons 画最小化/最大化/关闭；调用方负责在它前面留空隙。
func windowButtons(c *ui.Context, win titleWindow) {
	if win == nil {
		return
	}
	t := c.Theme()
	if iconButtonPlain(c, iconMinus, locales.WindowMinimize(), t.TextMuted).Clicked() {
		win.Minimize()
	}
	maximized := win.IsMaximized()
	icon, label := windowMaximizeIcon, locales.WindowMaximize()
	if maximized {
		icon, label = windowRestoreIcon, locales.WindowRestore()
	}
	if iconButtonPlain(c, icon, label, t.TextMuted).Clicked() {
		win.ToggleMaximize()
	}
	if iconButtonPlain(c, iconClose, locales.WindowClose(), t.TextMuted).Clicked() {
		win.Close()
	}
}

// settingsTitleBar 是设置窗口的自绘标题栏：与主窗口同样的高度、拖拽区与窗口按钮。
func (a *root) settingsTitleBar(c *ui.Context) {
	t := c.Theme()
	bar := ui.Row(c).Height(TitleBarHeight).FillWidth().Padding(0, 12).Gap(8).
		AlignItems(ui.Center).DragWindow().Background(t.Surface)
	bar.Children(func() {
		ui.Text(c, locales.SettingsTitle()).Bold().FontSize(12.5)
		ui.Text(c, app.DisplayName).FontSize(11).TextColor(t.TextMuted)
		ui.Spacer(c)
		ui.Box(c).Width(6)
		if a.settings.Win != nil {
			windowButtons(c, a.settings.Win)
		}
	})
}

// topBar 是主窗口右列标题栏：整条可拖动，双击最大化。左边是命令面板入口
// （像 VSCode 的搜索框），右边是应用操作与窗口控制按钮。
// 左侧数据源列表通顶全高，这条只覆盖编辑区一侧。
func (a *root) topBar(c *ui.Context) {
	t := c.Theme()
	bar := ui.Row(c).Height(TitleBarHeight).FillWidth().Padding(0, 12).Gap(8).
		AlignItems(ui.Center).DragWindow().Background(t.Surface)
	bar.Children(func() {
		if a.sidebarHidden {
			if iconButtonPlain(c, iconSidebar, locales.SidebarShow(), t.TextMuted).Clicked() {
				a.sidebarHidden = false
			}
		}
		ui.Row(c).Grow(1).Justify(ui.Center).Children(func() {
			a.paletteEntry(c)
		})
		ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
			if iconButtonPlain(c, iconFolderOpen, locales.TopOpenSQLFile(), t.TextMuted).Clicked() {
				a.pickOpenSQLFiles()
			}
			if iconButtonPlain(c, iconHistory, locales.TopHistory(), t.TextMuted).Clicked() {
				a.modal.HistoryOpen = true
			}
			aiColor := t.TextMuted
			if a.ai.Chat.open {
				aiColor = t.Accent
			}
			if iconButtonPlain(c, iconSparkles, locales.TopAIAssistant(), aiColor).Clicked() {
				a.toggleAIChat()
			}
			if iconButtonPlain(c, iconSettings, locales.SettingsTitle(), t.TextMuted).Clicked() {
				a.requestSettings()
			}
		})
		// 应用操作与窗口控制之间留一点空白，避免误点关闭。
		ui.Box(c).Width(6)
		if a.hasWindow() {
			windowButtons(c, a.win)
		}
	})
}

// paletteEntry 是标题栏里的命令面板入口：只是个点开的入口（不能输入），
// 用窄条，不学搜索框占掉大半个顶栏。
func (a *root) paletteEntry(c *ui.Context) {
	t := c.Theme()
	b := ui.ButtonBase(c).Label(locales.PaletteOpen()).Height(t.Space(8)).
		Width(t.Space(80)).Padding(0, t.Space(3)).Radius(t.Space(2)).
		Border(1, t.Border).Background(t.Background)
	if b.Hovered() {
		b.Background(t.SurfaceHover)
	}
	b.Children(func() {
		ui.Icon(c, iconSearch).FontSize(15).TextColor(t.TextMuted)
		ui.Text(c, locales.PaletteSearchPlaceholder()).FontSize(12.5).
			TextColor(t.TextMuted).SingleLine().Grow(1)
		ui.Text(c, formatChords(a.settings.Chords["commandPalette"])).FontSize(11).TextColor(t.TextMuted)
	})
	if b.Clicked() {
		a.openPalette()
	}
}

// toggleAIChat 开关右侧 AI 面板；打开时载入会话并滚到底。
func (a *root) toggleAIChat() {
	a.ai.Chat.open = !a.ai.Chat.open
	if a.ai.Chat.open {
		a.loadAIChat()
		a.ai.Chat.scroll.Y = math.MaxFloat32
	} else {
		a.cancelAIPrepare()
		a.stopAI()
	}
}

// connBarHeight 是标题栏下第三行（数据源与编辑工具）的高度。
const connBarHeight = 34

// connBar 是控制台标签下的第二行：当前数据源与数据库切换、提示信息、
// 执行/分析，最右侧是查找/格式化/AI 补全与工作区切换。编辑区因此只占两行。
func (a *root) connBar(c *ui.Context) {
	t := c.Theme()
	bar := ui.Row(c).Height(connBarHeight).FillWidth().Padding(0, 8).Gap(6).
		AlignItems(ui.Center)
	bar.Children(func() {
		commands := a.commandConsole()
		connID := a.activeConnID()
		if connID != "" && a.store != nil {
			if p, ok := a.store.Get(connID); ok {
				a.topBarConn(c, p)
			}
		}
		a.schemaPicker(c)
		if !a.tempActive() && a.consoleErr != "" {
			if ui.Button(c, a.consoleErr).TextColor(t.Danger).SingleLine().Clicked() {
				a.consoleErr = ""
			}
			if iconButtonPlain(c, iconCopy, locales.HealthCopyDiagnostic(), t.TextMuted).Clicked() {
				var p app.ConnProfile
				if a.store != nil {
					p, _ = a.store.Get(a.activeConnID())
				}
				c.WriteClipboard(app.DiagnosticLine(p, errors.New(a.consoleErr)))
				a.toastInfo(locales.HealthCopiedDiagnostic())
			}
		}
		if !a.tempActive() && a.external.Msg != "" {
			if ui.Button(c, a.external.Msg).FontSize(12).TextColor(t.TextMuted).SingleLine().Clicked() {
				a.external.Msg = ""
			}
		}
		if a.install.Need.NeedInstall {
			label := locales.InstallTitle()
			switch {
			case a.install.Need.Upgrade:
				label = locales.TopUpgradeApp(a.install.Need.Running)
			case a.install.Need.Repair:
				label = locales.InstallRepairTitle()
			}
			if iconButton(c, iconUpgrade, label, t.Accent).Clicked() {
				a.install.Open = true
				a.install.Err = ""
			}
		}
		if a.install.Note != "" {
			ui.Text(c, a.install.Note).FontSize(12).TextColor(t.TextMuted).SingleLine()
		}
		// 表视图/键查看器只读浏览，执行/计划/编辑工具不适用，整组隐藏。
		if !a.tempActive() {
			ui.Toolbar(c, func() {
				if iconButton(c, iconPlay, locales.TopExec(), t.Success).
					Disabled(a.currentRuntime().Running() || a.activeSession() == nil).Clicked() {
					a.deferUI(a.runSQL)
				}
				if !commands {
					if iconButton(c, iconPlan, locales.TopExecPlan(), ui.Transparent).
						Disabled(a.currentRuntime().Running() || a.activeSession() == nil).Clicked() {
						a.runExplain(false)
					}
				}
			}).Padding(0).Shrink(0).Label(locales.TopActions())
			ui.Spacer(c)
			a.editorToolButtons(c, commands)
		} else {
			ui.Spacer(c)
		}
		ui.Toolbar(c, func() {
			ui.MenuButton(c, a.workspaceName(), a.workspaceMenu)
		}).Padding(0).Shrink(0)
	})
}

// workspaceName 是工作区切换器上显示的名字；没有工作区时给出占位文案。
func (a *root) workspaceName() string {
	if m := a.consoleMgr(); m != nil {
		if ws, ok := m.ActiveWorkspace(); ok {
			return ws.Name
		}
	}
	return locales.TabNoWorkspace()
}
