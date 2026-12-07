package ui

import (
	"errors"
	"math"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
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

// 窗口控制画成三颗圆点（黄=最小化、青绿=最大化/还原、红=关闭），悬停时中央浮出
// 同色系深色图标；颜色取柔和的红绿灯配色，亮暗主题都清楚。
var (
	windowDotMinimize = s.Hex("#e9b836")
	windowDotMaximize = s.Hex("#2fa88f")
	windowDotClose    = s.Hex("#e45b62")
	windowInkMinimize = s.Hex("#6b4c00")
	windowInkMaximize = s.Hex("#0b4a3f")
	windowInkClose    = s.Hex("#5a1620")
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
func windowButtons(win titleWindow) {
	if win == nil {
		return
	}
	maximized := win.IsMaximized()
	actions := []struct {
		dot, ink s.Color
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
	ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
		buttons := make([]ui.Element, len(actions))
		for i, act := range actions {
			buttons[i] = windowDotButton(act.label, act.run)
		}
		for i := range buttons {
			dot, ink, glyph := actions[i].dot, actions[i].ink, actions[i].glyph
			key := windowDotKey{win: win, slot: i}
			buttons[i].DrawOver(func(p *ui.Painter, r ui.Rect) {
				now := p.Now()
				h := legacyHovered(buttons[i])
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
const windowHoverGrow float32 = 0.5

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
func windowDotButton(label string, run func()) ui.Element {
	b := ui.ButtonBase().Label(label).Style(s.Width(20), s.Height(20), s.Justify(s.Center), s.Align(s.Center))
	b.OnClick(func() {
		run()
	})
	return b
}

// paintWindowGlyph 在圆点中央画符号，尺寸控制在 6 DIP，小圆点上也认得出。
func paintWindowGlyph(p *ui.Painter, glyph windowGlyph, cx, cy float32, ink s.Color) {
	const size, stroke = 6.0, 1.2
	switch glyph {
	case windowGlyphMinimize:
		p.Line(cx-size/2, cy, cx+size/2, cy, stroke, ink)
	case windowGlyphMaximize:
		p.Border(ui.Rect{X: cx - size/2, Y: cy - size/2, W: size, H: size}, ink, stroke, 1)
	case windowGlyphRestore:
		// 前方窗口 + 后方窗口露出的上边与右边。
		p.Border(ui.Rect{X: cx - size/2, Y: cy - size/2 + 1.5, W: size - 1.5, H: size - 1.5}, ink, stroke, 0.5)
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
func (a *root) settingsTitleBar() {
	bar := ui.Row().Style(s.Height(TitleBarHeight), s.Width(s.Fill), s.Padding(0, 12), s.Gap(8), s.Align(s.Center), s.Background(s.Palette.
		Surface)).DragWindow()
	bar.Children(func() {
		ui.Text(locales.SettingsTitle()).Style(s.FontWeight(s.Bold), s.FontSize(12.5))
		ui.Text(app.DisplayName).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		ui.Spacer()
		ui.Box().Style(s.Width(6))
		if a.settings.Win != nil {
			windowButtons(a.settings.Win)
		}
	})
}

// topBar 是主窗口右列标题栏：整条可拖动，双击最大化。左边是命令面板入口
// （像 VSCode 的搜索框），右边是应用操作与窗口控制按钮。
// 左侧数据源列表通顶全高，这条只覆盖编辑区一侧。
func (a *root) topBar() {
	bar := ui.Row().Style(s.Height(TitleBarHeight), s.Width(s.Fill), s.Padding(0, 12), s.Gap(8), s.Align(s.Center), s.Background(s.Palette.
		Surface)).DragWindow()
	bar.Children(func() {
		if a.sidebarHidden {
			// TODO(mygo 1.0): this handler changes a.sidebarHidden, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			iconButtonPlain(iconSidebar, locales.SidebarShow(), s.Palette.TextMuted).OnClick(func() {
				a.sidebarHidden = false
				a.bumpLayout()
			})
		}
		ui.Row().Style(s.Grow(1), s.Justify(s.Center)).Children(func() {
			a.paletteEntry()
		})
		ui.Row().Style(s.Gap(2), s.Align(s.Center)).Children(func() {
			iconButtonPlain(iconFolderOpen, locales.TopOpenSQLFile(), s.Palette.TextMuted).OnClick(func() {
				a.pickOpenSQLFiles()
			})
			// TODO(mygo 1.0): this handler changes a.modal.HistoryOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			iconButtonPlain(iconHistory, locales.TopHistory(), s.Palette.TextMuted).OnClick(func() {
				a.modal.HistoryOpen = true
			})
			aiColor := s.Palette.TextMuted
			if a.ai.Chat.open {
				aiColor = s.Palette.Accent
			}
			iconButtonPlain(iconSparkles, locales.TopAIAssistant(), aiColor).OnClick(func() {
				a.toggleAIChat()
			})
			iconButtonPlain(iconSettings, locales.SettingsTitle(), s.Palette.TextMuted).OnClick(func() {
				a.requestSettings()
			})
		})
		// 应用操作与窗口控制之间留一点空白，避免误点关闭。
		ui.Box().Style(s.Width(6))
		if a.hasWindow() {
			windowButtons(a.win)
		}
	})
}

// paletteEntry 是标题栏里的命令面板入口：只是个点开的入口（不能输入），
// 用窄条，不学搜索框占掉大半个顶栏。
func (a *root) paletteEntry() {
	c := ui.Current()
	t := c.Theme()
	// TODO(mygo 1.0): .Height(t.Space(8)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Width(t.Space(80)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Padding(t.Space(3)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Radius(t.Space(2)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	b := ui.ButtonBase().Label(locales.PaletteOpen()).Style(s.Height(t.Space(8)), s.Width(t.Space(80)), s.Padding(0, t.Space(3)), s.Radius(t.Space(2)), s.BorderWidth(1), s.BorderColor(s.Palette.
		Border), s.Background(s.Palette.
		Background))
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if legacyHovered(b) {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Style(s.Background(s.Palette.SurfaceHover))
	}
	b.Children(func() {
		ui.Icon(iconSearch).Style(s.FontSize(15), s.TextColor(s.Palette.TextMuted))
		ui.Text(locales.PaletteSearchPlaceholder()).Style(s.FontSize(12.5), s.TextColor(s.Palette.
			TextMuted), s.SingleLine(true), s.Grow(1))
		ui.Text(formatChords(a.settings.Chords["commandPalette"])).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	})
	b.OnClick(func() {
		a.openPalette()
	})
}

// toggleAIChat 开关右侧 AI 面板；打开时载入会话并滚到底。
func (a *root) toggleAIChat() {
	a.ai.Chat.open = !a.ai.Chat.open
	if a.ai.Chat.open {
		a.loadAIChat()
		a.ai.Chat.scroll.ScrollTo(0, math.MaxFloat32)
	} else {
		a.cancelAIPrepare()
		a.stopAI()
	}
}

// connBarHeight 是标题栏下第三行（数据源与编辑工具）的高度。
const connBarHeight = 34

// connBar 是控制台标签下的第二行：当前数据源与数据库切换、提示信息、
// 执行/分析，最右侧是查找/格式化/AI 补全与工作区切换。编辑区因此只占两行。
func (a *root) connBar() {
	c := ui.Current()
	bar := ui.Row().Style(s.Height(connBarHeight), s.Width(s.Fill), s.Padding(0, 8), s.Gap(6), s.Align(s.Center))
	bar.Children(func() {
		commands := a.commandConsole()
		connID := a.activeConnID()
		if connID != "" && a.store != nil {
			if p, ok := a.store.Get(connID); ok {
				a.topBarConn(p)
			}
		}
		a.schemaPicker()
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !a.tempActive() && a.consoleErr != "" {
			// TODO(mygo 1.0): this handler changes a.consoleErr, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(a.consoleErr).Style(s.TextColor(s.Palette.Danger), s.SingleLine(true)).OnClick(func() {
				a.consoleErr = ""
			})
			iconButtonPlain(iconCopy, locales.HealthCopyDiagnostic(), s.Palette.TextMuted).OnClick(func() {
				var p app.ConnProfile
				if a.store != nil {
					p, _ = a.store.Get(a.activeConnID())
				}
				c.WriteClipboard(app.DiagnosticLine(p, errors.New(a.consoleErr)))
				a.toastInfo(locales.HealthCopiedDiagnostic())
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !a.tempActive() && a.external.Msg != "" {
			// TODO(mygo 1.0): this handler changes a.external.Msg, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(a.external.Msg).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true)).OnClick(func() {
				a.external.Msg = ""
			})
		}
		if a.install.Need.NeedInstall {
			label := locales.InstallTitle()
			switch {
			case a.install.Need.Upgrade:
				label = locales.TopUpgradeApp(a.install.Need.Running)
			case a.install.Need.Repair:
				label = locales.InstallRepairTitle()
			}
			// TODO(mygo 1.0): this handler changes a.install.Open, a.install.Err, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			iconButton(iconUpgrade, label, s.Palette.Accent).OnClick(func() {
				a.install.Open = true
				a.install.Err = ""
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.install.Note != "" {
			ui.Text(a.install.Note).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
		}
		// 表视图/键查看器只读浏览，执行/计划/编辑工具不适用，整组隐藏。
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !a.tempActive() {
			ui.Toolbar(func() {
				iconButton(iconPlay, locales.TopExec(), s.Palette.Success).
					Disabled(a.currentRuntime().Running() || a.activeSession() == nil).OnClick(func() {
					a.deferUI(a.runSQL)
				})
				if !commands {
					iconButton(iconPlan, locales.TopExecPlan(), s.Transparent).
						Disabled(a.currentRuntime().Running() || a.activeSession() == nil).OnClick(func() {
						a.runExplain(false)
					})
				}
			}).Style(s.Padding(0), s.NoShrink(true)).Label(locales.TopActions())
			ui.Spacer()
			a.editorToolButtons(commands)
		} else {
			ui.Spacer()
		}
		ui.Toolbar(func() {
			ui.Dynamic(func() {
				a.tabsVersion.Get()
				ui.MenuButton(a.workspaceName(), a.workspaceMenu)
			})
		}).Style(s.Padding(0), s.NoShrink(true))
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
