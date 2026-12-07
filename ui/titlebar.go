package ui

import (
	"errors"
	"math"
	"sync"
	"time"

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

// 窗口控制画成三颗彩色圆点（黄=最小化、绿=最大化/还原、红=关闭），
// 悬停时圆点中央浮出图标；颜色与图标对比度按 macOS 红绿灯取值，亮暗主题都清楚。
var (
	windowDotMinimize = ui.Hex("#febc2e")
	windowDotMaximize = ui.Hex("#28c840")
	windowDotClose    = ui.Hex("#ff5f57")
	windowInkMinimize = ui.Hex("#995700")
	windowInkMaximize = ui.Hex("#006500")
	windowInkClose    = ui.Hex("#4d0000")
)

// windowDotSize 是圆点直径；按钮比它大一圈，留出点按的命中区域。
const windowDotSize float32 = 12

// windowGlyph 是圆点悬停时浮出的符号。
type windowGlyph int

const (
	windowGlyphMinimize windowGlyph = iota
	windowGlyphMaximize
	windowGlyphRestore
	windowGlyphClose
)

// windowButtons 画最小化/最大化/关闭三颗圆点；调用方负责在它前面留空隙。
func windowButtons(c *ui.Context, win titleWindow) {
	if win == nil {
		return
	}
	maximized := win.IsMaximized()
	actions := []struct {
		dot, ink ui.Color
		glyph    windowGlyph
		label    string
		run      func()
	}{
		{windowDotMinimize, windowInkMinimize, windowGlyphMinimize, locales.WindowMinimize(), win.Minimize},
		{windowDotMaximize, windowInkMaximize, windowGlyphMaximize, locales.WindowMaximize(), win.ToggleMaximize},
		{windowDotClose, windowInkClose, windowGlyphClose, locales.WindowClose(), win.Close},
	}
	if maximized {
		actions[1].glyph, actions[1].label = windowGlyphRestore, locales.WindowRestore()
	}
	ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
		buttons := make([]ui.Element, len(actions))
		for i, act := range actions {
			buttons[i] = windowDotButton(c, act.label, act.run)
		}
		for i := range buttons {
			dot, ink, glyph := actions[i].dot, actions[i].ink, actions[i].glyph
			key := windowDotKey{win: win, slot: i}
			buttons[i].DrawOver(func(p *ui.Painter, r ui.Rect) {
				now := p.Now()
				h := buttons[i].Hovered()
				target := float32(0)
				if h {
					target = 1
				}
				// 状态放在元素外：db-g 每帧重建视图，闭包里的变量会被重置，
				// 动画就会反复从头开始（看起来一弹一弹）。
				st := windowDotAnimFor(key)
				if h != st.hovered {
					st.hovered, st.from, st.since = h, st.cur, now
					if h {
						// 首帧就给出可见的放大，别等下一帧才开始动。
						st.since = now.Add(-windowHoverDuration / 6)
					}
				}
				if p.Preferences().ReduceMotion || now.Sub(st.since) >= windowHoverDuration {
					st.cur = target
				} else {
					k := float32(now.Sub(st.since)) / float32(windowHoverDuration)
					k = 1 - (1-k)*(1-k)*(1-k)*(1-k)*(1-k) // ease out quint：起步快、收尾稳
					st.cur = st.from + (target-st.from)*k
					p.AnimationFrame()
				}
				cx, cy := r.X+r.W/2, r.Y+r.H/2
				size := windowDotSize * (1 + windowHoverGrow*st.cur)
				p.Fill(ui.Rect{X: cx - size/2, Y: cy - size/2, W: size, H: size}, dot, size/2)
				if st.cur > 0 {
					paintWindowGlyph(p, glyph, cx, cy, ink.Alpha(st.cur))
				}
				if !h && st.cur == 0 {
					windowDotAnims.Delete(key)
				}
			})
		}
	})
}

// windowHoverDuration 是圆点悬停放大与图标淡入的时长。
const windowHoverDuration = 100 * time.Millisecond

// windowHoverGrow 是悬停时圆点放大的比例。
const windowHoverGrow float32 = 0.3

// windowDotKey 把一颗圆点的动画状态绑到窗口与按钮槽位（0 最小化、1 最大化/还原、2 关闭）：
// 最大化与还原共用槽位，切换时圆点不会被当成新按钮而重新缩放。
type windowDotKey struct {
	win  titleWindow
	slot int
}

// windowDotState 是一颗圆点的悬停补间进度，跨帧保存在元素之外。
type windowDotState struct {
	hovered   bool
	from, cur float32
	since     time.Time
}

var windowDotAnims sync.Map // map[windowDotKey]*windowDotState

func windowDotAnimFor(key windowDotKey) *windowDotState {
	if v, ok := windowDotAnims.Load(key); ok {
		return v.(*windowDotState)
	}
	st := &windowDotState{}
	windowDotAnims.Store(key, st)
	return st
}

// windowDotButton 是一颗圆点的可点区域：悬停浮图标由 windowButtons 统一画。
func windowDotButton(c *ui.Context, label string, run func()) ui.Element {
	b := ui.ButtonBase(c).Label(label).Width(20).Height(20).
		Justify(ui.Center).AlignItems(ui.Center)
	if b.Clicked() {
		run()
	}
	return b
}

// paintWindowGlyph 在圆点中央画符号，尺寸控制在 6 DIP，小圆点上也认得出。
func paintWindowGlyph(p *ui.Painter, glyph windowGlyph, cx, cy float32, ink ui.Color) {
	const size, stroke = 6.0, 1.2
	switch glyph {
	case windowGlyphMinimize:
		p.Line(cx-size/2, cy, cx+size/2, cy, stroke, ink)
	case windowGlyphMaximize:
		p.Stroke(ui.Rect{X: cx - size/2, Y: cy - size/2, W: size, H: size}, ink, 1, stroke)
	case windowGlyphRestore:
		// 前方窗口 + 后方窗口露出的上边与右边。
		p.Stroke(ui.Rect{X: cx - size/2, Y: cy - size/2 + 1.5, W: size - 1.5, H: size - 1.5}, ink, 0.5, stroke)
		p.Line(cx-size/2+1.5, cy-size/2, cx+size/2, cy-size/2, stroke, ink)
		p.Line(cx+size/2, cy-size/2, cx+size/2, cy+size/2-1.5, stroke, ink)
	case windowGlyphClose:
		var cross ui.Path
		cross.MoveTo(cx-size/2, cy-size/2).LineTo(cx+size/2, cy+size/2).
			MoveTo(cx+size/2, cy-size/2).LineTo(cx-size/2, cy+size/2)
		p.StrokePath(&cross, stroke, ink)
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
