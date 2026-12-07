package ui

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// consoleTabs 渲染当前工作区的控制台标签，现在放在顶部标题栏里。
// 标签行横向滚动：放不下就裁掉，滚轮/横向滚动看前后，不再折叠成 More 菜单。
func (a *root) consoleTabs() {
	ui.Dynamic(func() {
		a.tabsVersion.Get()
		a.consoleTabsNow()
	})
}

func (a *root) consoleTabsNow() {
	c := ui.Current()
	m := a.consoleMgr()
	var open []app.ConsoleRecord
	if m != nil {
		open = m.Open()
	}
	counts := map[string]int{}
	for _, rec := range open {
		counts[rec.ConnectionID]++
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(open) == 0 && len(a.tabs.TempOrder) == 0 {
		// TODO(mygo 1.0): .FontSize(a.tabFontSize()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(locales.TabEmptyHint()).Style(s.TextColor(s.Palette.TextMuted), s.FontSize(a.tabFontSize()), s.SingleLine(true))
		ui.Spacer()
		return
	}
	// 活动标签换了就把它滚进可视区；同一标签不重复抢用户手动滚动的位置。
	key, reveal := a.activeTabReveal()
	// 滚动条平时不出现：滚动时才亮起，停手 2 秒后消失（预留的空档还在，
	// 标签位置不跳）。
	now := c.Now()
	// 拖动滑块不经过 InputScroll，靠滚动位置的变化续命：拖动途中滚动条
	// 不会到点消失，指针停住不拖了才开始计时。
	if a.tabs.TabScroll.X() != a.tabs.TabScrollSeen {
		a.tabs.TabScrollSeen = a.tabs.TabScroll.X()
		a.tabs.TabScrollUntil = now.Add(tabScrollbarLinger)
	}
	shown := now.Before(a.tabs.TabScrollUntil)
	a.tabs.TabScrollShown = shown
	// 隐藏只靠颜色，不关 ScrollbarAxes：关掉正在拖动的轴会让 mygo 立刻
	// 终止拖动，表现为「拖着拖着滚动条和拖动一起消失」。坐标轴常开，
	// 隐藏时画成全透明；颜色必须非零（零值 Color 会被当成「沿用主题」）。
	barStyle := ui.ScrollbarStyle{ThumbWidth: 2, TrackWidth: 6}
	if !shown {
		invisible := s.RGBA(255, 255, 255, 0)
		barStyle.Thumb, barStyle.Hover, barStyle.Active, barStyle.Track = invisible, invisible, invisible, invisible
	}
	sc := ui.ScrollView().Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Grow(1), s.MinWidth(0), s.Padding(tabScrollRoom/2, 0)).TrackScroll(a.tabs.TabScroll).Label(locales.TabToolbarLabel()).
		KeepScrollbars(shown).ScrollbarAxes(true, false).
		ScrollbarStyle(barStyle)
	if shown {
		// 到点把滚动条藏回去：只改保留的元素，不重建标签子树，
		// 否则正在拖动的滚动条会被中途换掉。
		c.After(a.tabs.TabScrollUntil.Sub(now), func() {
			if a.pointerDown || a.tabs.TabScrollHeld {
				a.tabs.TabScrollUntil = c.Now().Add(tabScrollbarLinger)
				c.After(tabScrollbarLinger, func() { a.bumpTabs() })
				return
			}
			a.tabs.TabScrollShown = false
		})
	}

	// 标签行只横向滚动：把竖向滚轮转成横向滚动，省得必须按 Shift；
	// 横向滚轮/触控板交给容器自己平滑处理。滚到两端时不吃事件，交还给外层。
	// TODO(mygo 1.0): HandleInput is gone: use OnPointer, OnPointerMove, OnKey, OnScroll and OnTouch
	sc.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			a.tabs.TabScrollHeld = true
		case ui.PointerRelease, ui.PointerCancel:
			a.tabs.TabScrollHeld = false
		}
	})
	sc.OnScroll(func(ev ui.ScrollEvent) bool {
		if ev.DX != 0 || ev.DY == 0 {
			return false
		}
		x := max(float32(0), a.tabs.TabScroll.X()+ev.DY)
		if maxX := a.tabs.TabScroll.MaxX(); x > maxX {
			x = maxX
		}
		if x == a.tabs.TabScroll.X() {
			return false
		}
		a.tabs.TabScroll.ScrollTo(x, 0)
		a.tabs.TabScrollUntil = c.Now().Add(tabScrollbarLinger)
		a.bumpTabs()
		return true
	})
	sc.Children(func() {
		first := true
		total := len(open) + len(a.tabs.TempOrder)
		for i, rec := range open {
			a.tab(rec, counts[rec.ConnectionID] > 1, first)
			if reveal && key == "c:"+rec.ID {
				a.tabs.ShownTab = key
				if total > 1 {
					a.tabs.TabScroll.ScrollTo(a.tabs.TabScroll.MaxX()*float32(i)/float32(total-1), 0)
				}
			}
			first = false
		}
		// 表视图与键查看器是临时标签，排在控制台之后。
		for _, id := range a.tabs.TempOrder {
			switch t := a.tabs.TempTabs[id].(type) {
			case *viewerTab:
				btn := a.viewerTabButton(t, first)
				if reveal && key == "v:"+t.id {
					// TODO(mygo 1.0): .ScrollIntoView takes ui.ScrollIntoViewOptions{Align: …} in 1.0 (zero: as little as shows it) and returns nothing
					btn.ScrollIntoView(ui.ScrollIntoViewOptions{})
				}
				first = false
			case *dbTab:
				btn := a.dbTabButton(t, first)
				if reveal && key == "d:"+t.id {
					c.Post(func() { c.Post(func() { a.revealTabInScroll(btn, sc, key, c) }) })
				}
				first = false
			case *monitorTab:
				btn := a.monitorTabButton(t, first)
				if reveal && key == "m:"+t.tempID() {
					c.Post(func() { c.Post(func() { a.revealTabInScroll(btn, sc, key, c) }) })
				}
				first = false
			}
		}
	})
}

// revealTabInScroll scrolls the tab strip just enough to show btn.
func (a *root) revealTabInScroll(btn ui.Element, sc ui.Element, key string, c *ui.Context) {
	if !btn.Valid() || !sc.Valid() {
		return
	}
	a.tabs.ShownTab = key
	r, view := btn.Bounds(), sc.Bounds()
	x := a.tabs.TabScroll.X()
	switch {
	case r.X < view.X:
		x -= view.X - r.X
	case r.X+r.W > view.X+view.W:
		x += r.X + r.W - (view.X + view.W)
	}
	x = max(float32(0), min(x, a.tabs.TabScroll.MaxX()))
	if x == a.tabs.TabScroll.X() {
		return
	}
	a.tabs.TabScroll.ScrollTo(x, 0)
	a.tabs.TabScrollUntil = c.Now().Add(tabScrollbarLinger)
}

// activeTabReveal 返回当前活动标签的键（"c:<id>"/"v:<id>"，空串 = 无活动标签），
// 以及它是否刚变化到需要滚进可视区。
func (a *root) activeTabReveal() (string, bool) {
	activeConsole, activeTemp := a.tabs.ActiveConsole, a.tabs.ActiveTemp
	if activeTemp != "" {
		activeConsole = ""
	}
	key := ""
	switch {
	case a.activeMonitorTab() != nil:
		key = "m:" + activeTemp
	case a.activeViewerTab() != nil:
		key = "v:" + activeTemp
	case a.activeDBTab() != nil:
		key = "d:" + activeTemp
	case activeConsole != "":
		key = "c:" + activeConsole
	}
	return key, key != "" && key != a.tabs.ShownTab
}

// viewerTabButton 渲染一个表/视图浏览标签（图标 + 对象名，关闭/刷新走右键菜单）。
func (a *root) viewerTabButton(t *viewerTab, first bool) ui.Element {
	size := a.tabFontSize()
	height := a.tabContentHeight()
	active := a.tabs.ActiveTemp == t.id
	// TODO(mygo 1.0): .Height(height) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	btn := ui.ButtonBase().Label(t.obj.Name).Style(s.Gap(5), s.Height(height), s.Padding(2, 9))
	if !first {
		// TODO(mygo 1.0): .BorderColor is an attribute now: put s.BorderColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .BorderWidth is an attribute now: put s.BorderWidth(…) in the element's Style, given a signal or a function of the state
		btn.Style(s.BorderWidth(0, 0, 0, 1)).Style(s.BorderColor(s.Palette.Border))
	}
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if active {
		btn.Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 2}, s.Palette.Accent, 0)
		})
	} else if legacyHovered(btn) {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		btn.Style(s.Background(s.Palette.SurfaceHover))
	}
	label := t.obj.Name
	btn.Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if icon := objectKindIcon(t.obj.Kind); icon != nil {
			// TODO(mygo 1.0): .FontSize(size) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(icon).Style(s.FontSize(size), s.TextColor(s.Palette.TextMuted))
		}
		// TODO(mygo 1.0): .FontSize(size) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		txt := ui.Text(t.obj.Name).Style(s.FontSize(size), s.SingleLine(true))
		if active {
			// TODO(mygo 1.0): .Bold is an attribute now: put s.FontWeight(s.Bold) in the element's Style, given a signal or a function of the state
			txt.Style(s.FontWeight(s.Bold))
		}
	})
	btn.Tooltip(locales.ViewerTabTooltip(a.connName(t.connID), label))
	btn.OnClick(func() {
		a.deferActivateViewer(t.id)
	})
	a.viewerTabMenu(btn, t)
	return btn
}

// viewerTabMenu 是表/视图浏览标签的右键菜单（标签行与标签面板共用）。
func (a *root) viewerTabMenu(btn ui.Element, t *viewerTab) {
	btn.ContextMenu(func(menu *ui.Menu) {
		menu.Item(locales.ViewerRefresh()).OnClick(func() {
			if es := a.edit.Sets[viewerRuntimeID(t.id)]; es != nil && es.Count() > 0 {
				a.toastError(locales.PageDirty())
			} else {
				a.viewerReload(t, nil)
			}
		})
		menu.Item(locales.TabMenuClose()).OnClick(func() {
			a.closeViewerTab(t.id)
		})
	})
}

// monitorTabButton 渲染一个数据源监控标签。
func (a *root) monitorTabButton(t *monitorTab, first bool) ui.Element {
	size := a.tabFontSize()
	height := a.tabContentHeight()
	active := a.tabs.ActiveTemp == t.tempID()
	// TODO(mygo 1.0): .Height(height) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	btn := ui.ButtonBase().Label(locales.MonitorTabTooltip(t.name)).Style(s.Gap(5), s.Height(height), s.Padding(2, 9))
	if !first {
		// TODO(mygo 1.0): .BorderColor is an attribute now: put s.BorderColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .BorderWidth is an attribute now: put s.BorderWidth(…) in the element's Style, given a signal or a function of the state
		btn.Style(s.BorderWidth(0, 0, 0, 1)).Style(s.BorderColor(s.Palette.Border))
	}
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if active {
		btn.Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 2}, s.Palette.Accent, 0)
		})
	} else if legacyHovered(btn) {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		btn.Style(s.Background(s.Palette.SurfaceHover))
	}
	btn.Children(func() {
		// TODO(mygo 1.0): .FontSize(size) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(iconActivity).Style(s.FontSize(size), s.TextColor(s.Palette.TextMuted))
		// TODO(mygo 1.0): .FontSize(size) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		title := ui.Text(locales.MonitorTabTitle()).Style(s.FontSize(size), s.SingleLine(true))
		if active {
			// TODO(mygo 1.0): .Bold is an attribute now: put s.FontWeight(s.Bold) in the element's Style, given a signal or a function of the state
			title.Style(s.FontWeight(s.Bold))
		}
		sub := max(float32(10), size-2)
		// TODO(mygo 1.0): .FontSize(sub) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("/").Style(s.FontSize(sub), s.TextColor(s.Palette.TextMuted))
		nameColor := s.Palette.TextMuted
		if active {
			nameColor = s.Palette.Text
		}
		// TODO(mygo 1.0): .FontSize(sub) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(t.name).Style(s.FontSize(sub), s.TextColor(nameColor), s.SingleLine(true))
	})
	btn.Tooltip(locales.MonitorTabTooltip(t.name))
	btn.OnClick(func() {
		a.deferActivateMonitor(t.connID)
	})
	btn.ContextMenu(func(menu *ui.Menu) {
		menu.Item(locales.TabMenuClose()).OnClick(func() {
			a.closeMonitorTab(t.connID)
		})
	})
	return btn
}

// tabsRow 是标题栏下的控制台标签行（标签之间用竖线分隔）。最左侧是标签设置，
// 右侧留给当前数据源的新建控制台入口。超出可视区的标签靠横向滚动看，
// 不再放右箭头提示（它随滚动出现/消失会改变可用宽度，滚到右边时一跳一跳）。
func (a *root) tabsRow() {
	ui.Dynamic(func() {
		a.tabsVersion.Get()
		ui.Row().Style(s.Align(s.Center), s.Width(s.Fill), s.Padding(0, 8), s.Gap(2)).Children(func() {
			a.tabSettingsButton()
			a.consoleTabsNow()
			a.tabNewConsoleButton()
		})
	})
}

// tabPosition 是当前控制台标签的位置（top/left/right）。
func (a *root) tabPosition() string {
	return app.NormalizeConsolePrefs(a.settings.ConsolePrefs).TabPosition
}

// tabPanelCollapsed 报告左右布局时标签面板是否折叠。
func (a *root) tabPanelCollapsed() bool {
	return a.settings.ConsolePrefs.TabPanelCollapsed
}

// tabSettingsButton 是标签设置入口：下拉里先放标签位置（上/左/右）。
func (a *root) tabSettingsButton() ui.Element {
	b := iconButtonPlain(iconSettings, locales.TabSettings(), s.Palette.TextMuted)
	b.Menu(func(m *ui.Menu) {
		pos := a.tabPosition()
		options := []struct{ pos, label string }{
			{app.TabPositionTop, locales.TabPositionTop()},
			{app.TabPositionLeft, locales.TabPositionLeft()},
			{app.TabPositionRight, locales.TabPositionRight()},
		}
		for _, opt := range options {
			m.Item(opt.label).Radio(pos == opt.pos).OnClick(func() {
				a.setTabPosition(opt.pos)
			})
		}
	})
	return b
}

// setTabPosition 换标签位置并落盘；左右布局的搜索状态不跨布局保留。
func (a *root) setTabPosition(pos string) {
	p := a.settings.ConsolePrefs
	if p.TabPosition == pos {
		return
	}
	p.TabPosition = pos
	a.flushTabPanelWidth()
	a.tabs.PanelSearch, a.tabs.PanelFilter, a.tabs.ShownTab = false, "", ""
	a.setConsolePrefs(p)
	a.bumpLayout()
	a.bumpTabs()
	app.LogInfo("console", "tab position", "pos", pos)
}

// setTabPanelCollapsed 折叠/展开左右布局的标签面板并落盘。
func (a *root) setTabPanelCollapsed(on bool) {
	p := a.settings.ConsolePrefs
	if p.TabPanelCollapsed == on {
		return
	}
	p.TabPanelCollapsed = on
	if on {
		a.tabs.PanelSearch, a.tabs.PanelFilter = false, ""
	}
	a.setConsolePrefs(p)
	a.bumpLayout()
	a.bumpTabs()
}

const (
	tabPanelCollapsedWidth float32 = 44
)

// tabPanelWidthSaveDelay 是拖动分隔线停下后把宽度落盘的延迟。
const tabPanelWidthSaveDelay = 400 * time.Millisecond

// rememberTabPanelWidth 标记分隔线被拖动过；停下 delay 后才写文件，拖动中不落盘。
func (a *root) rememberTabPanelWidth(now time.Time) {
	a.tabs.PanelWidthDirty = true
	a.tabs.PanelWidthSaveAt = now.Add(tabPanelWidthSaveDelay)
}

// saveTabPanelWidth 把当前分隔线位置写进 console.json。
func (a *root) saveTabPanelWidth() {
	if !a.tabs.PanelWidthDirty {
		return
	}
	a.tabs.PanelWidthDirty, a.tabs.PanelWidthSaveAt = false, time.Time{}
	a.setConsolePrefs(a.settings.ConsolePrefs)
}

// tickTabPanelWidth 在拖动停下后排一帧，把宽度落盘。
func (a *root) tickTabPanelWidth() {
	a.tickTabPanelWidthAt(ui.Current())
}

func (a *root) tickTabPanelWidthAt(c *ui.Context) {
	if !a.tabs.PanelWidthDirty {
		return
	}
	now := c.Now()
	if now.Before(a.tabs.PanelWidthSaveAt) {
		c.After(a.tabs.PanelWidthSaveAt.Sub(now), func() { a.tickTabPanelWidthAt(c) })
		return
	}
	a.saveTabPanelWidth()
}

// clampTabPanelWidth 把分隔线拖到的宽度限制在可读范围内（拖动中即时生效，
// 不等到落盘才跳一下）。
func (a *root) clampTabPanelWidth() {
	p := &a.settings.ConsolePrefs
	if p.TabPanelWidth < app.MinTabPanelWidth {
		p.TabPanelWidth = app.MinTabPanelWidth
	}
	if p.TabPanelWidth > app.MaxTabPanelWidth {
		p.TabPanelWidth = app.MaxTabPanelWidth
	}
}

// tabsPanel 是左右布局时的独立标签面板：顶部一行控制（新建/搜索/设置/折叠），
// 下面是可滚动的控制台行列表；折叠后只留数据源类型图标。
// left 表示面板在内容左侧，边框与折叠箭头方向随之翻转。
func (a *root) tabsPanel(left bool) {
	ui.Dynamic(func() {
		a.tabsVersion.Get()
		a.tabsPanelNow(left)
	})
}

func (a *root) tabsPanelNow(left bool) {
	c := ui.Current()
	t := c.Theme()
	collapsed := a.tabPanelCollapsed()
	width := a.settings.ConsolePrefs.TabPanelWidth
	if collapsed {
		width = tabPanelCollapsedWidth
	}
	// TODO(mygo 1.0): .Width(width) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Padding(t.Space(1)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Gap(t.Space(0.5)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	panel := ui.Column().Direction(ui.LeftToRight).Style(s.Width(width), s.Height(s.Fill), s.Background(s.Palette.
		Surface), s.Padding(0, t.Space(1)), s.Gap(t.Space(0.5)), s.BorderColor(s.Palette.
		Border))
	if left {
		// TODO(mygo 1.0): .BorderWidth is an attribute now: put s.BorderWidth(…) in the element's Style, given a signal or a function of the state
		panel.Style(s.BorderWidth(0, 1, 0, 0))
	} else {
		// TODO(mygo 1.0): .BorderWidth is an attribute now: put s.BorderWidth(…) in the element's Style, given a signal or a function of the state
		panel.Style(s.BorderWidth(0, 0, 0, 1))
	}
	panel.Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if collapsed {
			// TODO(mygo 1.0): .Padding(t.Space(0.5)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(t.Space(0.5), 0)).Children(func() {
				a.tabPanelToggleButton(left)
			})
		} else {
			a.tabPanelHeader(left)
			if a.tabs.PanelSearch {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.tabs.PanelFilter in a *ui.Signal and pass it
				// TODO(mygo 1.0): .Radius(t.Space(1)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Padding(t.Space(0.5)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.TextInput(ptrSignal(&a.tabs.PanelFilter)).Label(locales.TabPanelSearchPlaceholder()).
					Style(s.FontSize(12), s.Width(s.Fill), s.Radius(t.Space(1)), s.Padding(t.Space(0.5), t.Space(1))).
					AutoFocus()
			}
		}
		ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
			a.tabPanelTabs(collapsed)
		})
	})
}

// tabPanelHeader 是展开态面板顶部的一行控制图标。
func (a *root) tabPanelHeader(left bool) {
	c := ui.Current()
	t := c.Theme()
	// TODO(mygo 1.0): .Padding(t.Space(0.5)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(s.Width(s.Fill), s.Gap(1), s.Align(s.Center), s.Padding(t.Space(0.5), 0)).Children(func() {
		a.tabNewConsoleButton()
		search := iconButtonPlain(iconSearch, locales.TabPanelSearch(), s.Palette.TextMuted)
		if a.tabs.PanelSearch {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			search.Style(s.Background(s.Palette.SurfaceHover))
		}
		// TODO(mygo 1.0): this handler changes a.tabs.PanelSearch, a.tabs.PanelFilter, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		search.OnClick(func() {
			a.tabs.PanelSearch = !a.tabs.PanelSearch
			if !a.tabs.PanelSearch {
				a.tabs.PanelFilter = ""
			}
		})
		a.tabSettingsButton()
		ui.Spacer()
		a.tabPanelToggleButton(left)
	})
}

// tabPanelToggleButton 是折叠/展开按钮：箭头指向内容一侧。
func (a *root) tabPanelToggleButton(left bool) {
	collapsed := a.tabPanelCollapsed()
	label := locales.TabPanelCollapse()
	icon := iconChevronLeft
	if left == collapsed {
		icon = iconChevronRight
	}
	if collapsed {
		label = locales.TabPanelExpand()
	}
	iconButtonPlain(icon, label, s.Palette.TextMuted).OnClick(func() {
		a.setTabPanelCollapsed(!collapsed)
	})
}

// tabPanelTabs 渲染面板里的控制台行与表视图行，按搜索关键字过滤。
func (a *root) tabPanelTabs(collapsed bool) {
	m := a.consoleMgr()
	var open []app.ConsoleRecord
	if m != nil {
		open = m.Open()
	}
	counts := map[string]int{}
	for _, rec := range open {
		counts[rec.ConnectionID]++
	}
	key, reveal := a.activeTabReveal()
	filter := strings.TrimSpace(a.tabs.PanelFilter)
	shown := 0
	for _, rec := range open {
		label := a.consoleTabLabel(rec, counts[rec.ConnectionID] > 1)
		if !tabMatchesFilter(filter, label) {
			continue
		}
		row := a.tabPanelConsoleRow(rec, counts[rec.ConnectionID] > 1, collapsed)
		if reveal && key == "c:"+rec.ID {
			// TODO(mygo 1.0): .ScrollIntoView takes ui.ScrollIntoViewOptions{Align: …} in 1.0 (zero: as little as shows it) and returns nothing
			row.ScrollIntoView(ui.ScrollIntoViewOptions{})
		}
		shown++
	}
	// 表视图与键查看器是临时标签，排在控制台之后。
	for _, id := range a.tabs.TempOrder {
		switch t := a.tabs.TempTabs[id].(type) {
		case *viewerTab:
			label := t.obj.Name + " · " + a.connName(t.connID)
			if !tabMatchesFilter(filter, label) {
				continue
			}
			row := a.tabPanelViewerRow(t, collapsed)
			if reveal && key == "v:"+t.id {
				// TODO(mygo 1.0): .ScrollIntoView takes ui.ScrollIntoViewOptions{Align: …} in 1.0 (zero: as little as shows it) and returns nothing
				row.ScrollIntoView(ui.ScrollIntoViewOptions{})
			}
			shown++
		case *dbTab:
			label := t.db + " · " + a.connName(t.connID)
			if !tabMatchesFilter(filter, label) {
				continue
			}
			row := a.tabPanelDBRow(t, collapsed)
			if reveal && key == "d:"+t.id {
				// TODO(mygo 1.0): .ScrollIntoView takes ui.ScrollIntoViewOptions{Align: …} in 1.0 (zero: as little as shows it) and returns nothing
				row.ScrollIntoView(ui.ScrollIntoViewOptions{})
			}
			shown++
		case *monitorTab:
			label := locales.MonitorTabTitle() + " · " + t.name
			if !tabMatchesFilter(filter, label) {
				continue
			}
			row := a.tabPanelMonitorRow(t, collapsed)
			if reveal && key == "m:"+t.tempID() {
				// TODO(mygo 1.0): .ScrollIntoView takes ui.ScrollIntoViewOptions{Align: …} in 1.0 (zero: as little as shows it) and returns nothing
				row.ScrollIntoView(ui.ScrollIntoViewOptions{})
			}
			shown++
		}
	}
	if shown > 0 {
		return
	}
	hint := locales.TabEmptyHint()
	if filter != "" {
		hint = locales.TabPanelEmpty()
	}
	// TODO(mygo 1.0): .FontSize(max(float32(10), a.tabFontSize()-2)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(hint).Style(s.FontSize(max(float32(10), a.tabFontSize()-2)), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Padding(0, 2)).Tooltip(hint)
}

// tabMatchesFilter 判断标签文字是否命中面板搜索关键字（大小写不敏感）。
func tabMatchesFilter(filter, label string) bool {
	if filter == "" {
		return true
	}
	return strings.Contains(strings.ToLower(label), strings.ToLower(filter))
}

// tabPanelRowFrame 是面板行共用的底子：整行按钮、激活左侧 accent 条/浅底、悬停浮底。
func (a *root) tabPanelRowFrame(label string, collapsed, active bool) ui.Element {
	c := ui.Current()
	t := c.Theme()
	height := max(t.Space(7), a.tabFontSize()*1.6+6)
	// TODO(mygo 1.0): .Height(height) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	row := ui.ButtonBase().Label(label).Tooltip(label).Style(s.Height(height), s.Width(s.Fill), s.Align(s.Center))
	if collapsed {
		// TODO(mygo 1.0): .Justify is an attribute now: put s.Justify(…) in the element's Style, given a signal or a function of the state
		row.Style(s.Justify(s.Center))
	} else {
		// ButtonBase 默认把内容居中；面板行要像列表一样左对齐。
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Gap is an attribute now: put s.Gap(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Justify is an attribute now: put s.Justify(…) in the element's Style, given a signal or a function of the state
		row.Style(s.Justify(s.Start)).Style(s.Gap(5)).Style(s.Padding(0, t.Space(1.5)))
	}
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if active {
		row.Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: 2, H: r.H}, s.Palette.Accent, 0)
		})
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Style(s.Background(s.Palette.Accent.Alpha(0.12)))
	} else if legacyHovered(row) {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Style(s.Background(s.Palette.SurfaceHover))
	}
	return row
}

// tabPanelConsoleRow 渲染面板里的一个控制台行；折叠时只画数据源类型图标。
func (a *root) tabPanelConsoleRow(rec app.ConsoleRecord, showConsole, collapsed bool) ui.Element {
	src, kind, dirty, warn := a.consoleTabState(rec)
	label := a.consoleTabLabel(rec, showConsole)
	active := rec.ID == a.tabs.ActiveConsole && !a.tempActive()
	size := a.tabFontSize()
	row := a.tabPanelRowFrame(label, collapsed, active)
	row.Children(func() {
		if !collapsed {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if warn {
				ui.Text("⚠").Style(s.FontSize(10), s.TextColor(s.Palette.Danger))
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if dirty {
				ui.Text("●").Style(s.FontSize(10), s.TextColor(s.Palette.Accent))
			}
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if icon := connKindIcon(kind); icon != nil {
			// TODO(mygo 1.0): .TextColor(connKindColor(kind)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(icon).Style(s.FontSize(15), s.TextColor(connKindColor(kind)))
		}
		if collapsed {
			return
		}
		// TODO(mygo 1.0): .FontSize(size) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		srcText := ui.Text(src).Style(s.FontSize(size), s.SingleLine(true))
		if active {
			// TODO(mygo 1.0): .Bold is an attribute now: put s.FontWeight(s.Bold) in the element's Style, given a signal or a function of the state
			srcText.Style(s.FontWeight(s.Bold))
		}
		if showConsole {
			sub := max(float32(10), size-2)
			// TODO(mygo 1.0): .FontSize(sub) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("/").Style(s.FontSize(sub), s.TextColor(s.Palette.TextMuted))
			col := s.Palette.TextMuted
			if active {
				col = s.Palette.Text
			}
			// TODO(mygo 1.0): .FontSize(sub) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(rec.Name).Style(s.FontSize(sub), s.TextColor(col), s.SingleLine(true))
		}
	})
	row.OnClick(func() {
		a.deferActivateConsole(rec.ID, "")
	})
	attachTabDrag(row, rec.ID)
	a.attachTabDrop(row, rec, true)
	a.consoleTabMenu(row, rec)
	return row
}

// tabPanelViewerRow 渲染面板里的表视图行。
func (a *root) tabPanelViewerRow(t *viewerTab, collapsed bool) ui.Element {
	active := a.tabs.ActiveTemp == t.id
	row := a.tabPanelRowFrame(t.obj.Name, collapsed, active)
	row.Tooltip(locales.ViewerTabTooltip(a.connName(t.connID), t.obj.Name))
	row.Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if icon := objectKindIcon(t.obj.Kind); icon != nil {
			ui.Icon(icon).Style(s.FontSize(15), s.TextColor(s.Palette.TextMuted))
		}
		if collapsed {
			return
		}
		// TODO(mygo 1.0): .FontSize(a.tabFontSize()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		txt := ui.Text(t.obj.Name).Style(s.FontSize(a.tabFontSize()), s.SingleLine(true))
		if active {
			// TODO(mygo 1.0): .Bold is an attribute now: put s.FontWeight(s.Bold) in the element's Style, given a signal or a function of the state
			txt.Style(s.FontWeight(s.Bold))
		}
	})
	row.OnClick(func() {
		a.deferActivateViewer(t.id)
	})
	a.viewerTabMenu(row, t)
	return row
}

// tabPanelMonitorRow 渲染面板里的监控标签行。
func (a *root) tabPanelMonitorRow(t *monitorTab, collapsed bool) ui.Element {
	active := a.tabs.ActiveTemp == t.tempID()
	label := locales.MonitorTabTitle() + " · " + t.name
	row := a.tabPanelRowFrame(label, collapsed, active)
	row.Tooltip(locales.MonitorTabTooltip(t.name))
	row.Children(func() {
		ui.Icon(iconActivity).Style(s.FontSize(15), s.TextColor(s.Palette.TextMuted))
		if collapsed {
			return
		}
		// TODO(mygo 1.0): .FontSize(a.tabFontSize()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		title := ui.Text(locales.MonitorTabTitle()).Style(s.FontSize(a.tabFontSize()), s.SingleLine(true))
		if active {
			// TODO(mygo 1.0): .Bold is an attribute now: put s.FontWeight(s.Bold) in the element's Style, given a signal or a function of the state
			title.Style(s.FontWeight(s.Bold))
		}
		sub := max(float32(10), a.tabFontSize()-2)
		// TODO(mygo 1.0): .FontSize(sub) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("/").Style(s.FontSize(sub), s.TextColor(s.Palette.TextMuted))
		// TODO(mygo 1.0): .FontSize(sub) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(t.name).Style(s.FontSize(sub), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
	})
	row.OnClick(func() {
		a.deferActivateMonitor(t.connID)
	})
	row.ContextMenu(func(menu *ui.Menu) {
		menu.Item(locales.TabMenuClose()).OnClick(func() {
			a.closeMonitorTab(t.connID)
		})
	})
	return row
}

// tabNewConsoleButton 在标签行最右侧新建控制台：用当前激活控制台所属的数据源。
// 没有激活控制台时按钮禁用。
func (a *root) tabNewConsoleButton() {
	var cur app.ConsoleRecord
	ok := false
	if a.store != nil {
		cur, ok = a.store.GetConsole(a.tabs.ActiveConsole)
	}
	b := iconButtonPlain(iconPlus, locales.TabNewConsole(), s.Transparent)
	if !ok {
		b.Disabled(true)
		return
	}
	b.OnClick(func() {
		m := a.consoleMgr()
		if m == nil {
			return
		}
		rec, err := m.Create(cur.ConnectionID, "")
		if err != nil {
			a.reportBackgroundError(locales.ConsoleCreateFailed(err.Error()))
			return
		}
		a.deferActivateConsole(rec.ID, "")
	})
}

// tabScrollRoom 是标签行为横向滚动条留出的高度：上下各一半，滚动条落在
// 下半的空档里，不压住标签文字；整行高度与侧栏搜索框行保持一致。
const tabScrollRoom float32 = 6

// tabScrollbarLinger 是滚动条在最后一次滚动后继续显示的时间。
const tabScrollbarLinger = 2 * time.Second

// tabRowHeight 是控制台标签行的高度（含滚动条空档）；侧栏搜索框行按同一高度对齐。
func (a *root) tabRowHeight() float32 {
	c := ui.Current()
	t := c.Theme()
	return max(t.Space(6.5), a.tabFontSize()*1.7+4) + tabScrollRoom
}

// tabContentHeight 是标签按钮自身的高度：行高扣掉滚动条空档。
func (a *root) tabContentHeight() float32 {
	return a.tabRowHeight() - tabScrollRoom
}

// tabFontSize 返回控制台标签的字号；配置越界时回退默认值。
func (a *root) tabFontSize() float32 {
	size := a.settings.FontPrefs.TabSize
	if size < app.MinTabFontSize || size > app.MaxTabFontSize {
		size = app.DefaultTabFontSize
	}
	return float32(size)
}

// consoleTabState 返回标签需要的数据源名、类型，以及是否未保存/外部文件告警。
func (a *root) consoleTabState(rec app.ConsoleRecord) (src, kind string, dirty, warn bool) {
	m := a.consoleMgr()
	src = rec.ConnectionID
	if p, ok := a.store.Get(rec.ConnectionID); ok {
		src, kind = p.Name, p.Kind
	}
	dirty = m != nil && m.Dirty(rec.ID)
	if st, ok := a.external.Files[rec.ID]; ok && (st.conflict || st.missing) {
		warn = true
	}
	return src, kind, dirty, warn
}

// consoleTabLabel 是标签显示的文字：数据源名（必要时加控制台名），
// 前面带未保存圆点、外部文件冲突的警告。
func (a *root) consoleTabLabel(rec app.ConsoleRecord, showConsole bool) string {
	src, _, dirty, warn := a.consoleTabState(rec)
	label := src
	if showConsole {
		label += " / " + rec.Name
	}
	if warn {
		label = "⚠ " + label
	}
	if dirty {
		label = "● " + label
	}
	return label
}

// consoleTabMenu 是控制台标签的右键菜单（标签行与标签面板共用）。
func (a *root) consoleTabMenu(btn ui.Element, rec app.ConsoleRecord) {
	btn.ContextMenu(func(menu *ui.Menu) {
		menu.Item(locales.TabMenuReload()).OnClick(func() {
			a.requestReloadConsole(rec.ID)
		})
		menu.Item(locales.TabMenuClose()).OnClick(func() {
			a.deferCloseConsole(rec.ID)
		})
		menu.Item(locales.TabMenuCloseAll()).OnClick(func() {
			a.deferCloseAllConsoles()
		})
		menu.Item(locales.TabMenuRename()).OnClick(func() {
			a.openModal("rename", rec.ID, rec.Name)
		})
		menu.Item(locales.TabMenuDelete()).OnClick(func() {
			a.openModal("delete", rec.ID, rec.Name)
		})
	})
}

// tab 是一个控制台标签：数据源名在前，控制台名在后且字号更小；
// 当前工作区里这个数据源只打开一个控制台时，省略控制台名。
// first 为真时不画左侧分隔线（行里第一个标签）。
func (a *root) tab(rec app.ConsoleRecord, showConsole, first bool) ui.Element {
	src, kind, dirty, warn := a.consoleTabState(rec)
	label := a.consoleTabLabel(rec, showConsole)
	active := rec.ID == a.tabs.ActiveConsole && !a.tempActive()
	size := a.tabFontSize()
	height := a.tabContentHeight()
	// 简约标签：无边框无底色，标签之间一条竖分隔线（第一个没有）。
	// 激活标签用 2px accent 上边线；上边线画出来而不是边框，切换时尺寸与文字位置不动。
	// TODO(mygo 1.0): .Height(height) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	btn := ui.ButtonBase().Label(label).Style(s.Gap(5), s.Height(height), s.Padding(2, 9))
	if !first {
		// TODO(mygo 1.0): .BorderColor is an attribute now: put s.BorderColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .BorderWidth is an attribute now: put s.BorderWidth(…) in the element's Style, given a signal or a function of the state
		btn.Style(s.BorderWidth(0, 0, 0, 1)).Style(s.BorderColor(s.Palette.Border))
	}
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if active {
		btn.Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 2}, s.Palette.Accent, 0)
		})
	} else if legacyHovered(btn) {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		btn.Style(s.Background(s.Palette.SurfaceHover))
	}
	btn.Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if warn {
			ui.Text("⚠").Style(s.FontSize(10), s.TextColor(s.Palette.Danger)).
				Tooltip(locales.TabExtWarnTooltip())
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if dirty {
			ui.Text("●").Style(s.FontSize(10), s.TextColor(s.Palette.Accent))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if icon := connKindIcon(kind); icon != nil {
			// TODO(mygo 1.0): .FontSize(size) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(connKindColor(kind)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(icon).Style(s.FontSize(size), s.TextColor(connKindColor(kind)))
		}
		// TODO(mygo 1.0): .FontSize(size) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		srcText := ui.Text(src).Style(s.FontSize(size), s.SingleLine(true))
		if active {
			// TODO(mygo 1.0): .Bold is an attribute now: put s.FontWeight(s.Bold) in the element's Style, given a signal or a function of the state
			srcText.Style(s.FontWeight(s.Bold))
		}
		if showConsole {
			sub := max(float32(10), size-2)
			// TODO(mygo 1.0): .FontSize(sub) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("/").Style(s.FontSize(sub), s.TextColor(s.Palette.TextMuted))
			col := s.Palette.TextMuted
			if active {
				col = s.Palette.Text
			}
			// TODO(mygo 1.0): .FontSize(sub) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(rec.Name).Style(s.FontSize(sub), s.TextColor(col), s.SingleLine(true))
		}
	})
	btn.OnClick(func() {
		a.deferActivateConsole(rec.ID, "")
	})
	attachTabDrag(btn, rec.ID)
	a.attachTabDrop(btn, rec, false)
	a.consoleTabMenu(btn, rec)
	return btn
}

// tabDrag 是标签拖拽的值：控制台 id。
type tabDrag struct{ id string }

// attachTabDrag 只在按住 Ctrl 时把标签接成拖拽源，避免普通点击误拖（与侧栏树一致）。
func attachTabDrag(btn ui.Element, id string) {
	c := ui.Current()
	held := c.Modifiers()&ui.Ctrl != 0
	// TODO(mygo 1.0): Dragging() is gone: use .OnDragging(func(bool) { … })
	if !held && !legacyDragging(btn) {
		return
	}
	btn.Drag(tabDrag{id: id})
	if held {
		// TODO(mygo 1.0): .Cursor is an attribute now: put s.Cursor(…) in the element's Style, given a signal or a function of the state
		btn.Style(s.Cursor(s.CursorGrab)).Tooltip(locales.TabDragTooltip())
	}
	// TODO(mygo 1.0): Dragging() is gone: use .OnDragging(func(bool) { … })
	if legacyDragging(btn) {
		// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
		btn.Style(ui.LiveOpacity(0.45))
	}
}

// tabDropSpot 根据指针在标签内的位置决定插到前面还是后面：横向标签看 X，
// 竖向面板看 Y。
func tabDropSpot(btn ui.Element, drag tabDrag, target app.ConsoleRecord, vertical bool, p ui.Point) (dropSpot, bool) {
	if drag.id == target.ID {
		return dropNone, false
	}
	b := btn.Bounds()
	at, size := p.X-b.X, b.W
	if vertical {
		at, size = p.Y-b.Y, b.H
	}
	if at < 0 || at > size {
		return dropNone, false
	}
	if at < size/2 {
		return dropBefore, true
	}
	return dropAfter, true
}

// attachTabDrop 把标签接成拖拽目标：在边缘画插入线。
func (a *root) attachTabDrop(btn ui.Element, target app.ConsoleRecord, vertical bool) {
	c := ui.Current()
	_ = c
	btn.OnDrop(func(drag tabDrag, at ui.Point) {
		if spot, ok := tabDropSpot(btn, drag, target, vertical, at); ok {
			a.applyTabDrop(drag, target, spot)
		}
	})
}

func styleTabDrop(btn ui.Element, spot dropSpot, vertical bool, t *ui.Theme) {
	btn.DrawOver(func(p *ui.Painter, r ui.Rect) {
		if vertical {
			y := r.Y
			if spot == dropAfter {
				y = r.Y + r.H - 2
			}
			p.Fill(ui.Rect{X: r.X, Y: y, W: r.W, H: 2}, t.Accent, 1)
			return
		}
		x := r.X
		if spot == dropAfter {
			x = r.X + r.W - 2
		}
		p.Fill(ui.Rect{X: x, Y: r.Y, W: 2, H: r.H}, t.Accent, 1)
	})
}

// applyTabDrop 把拖动的控制台移到目标前/后。
func (a *root) applyTabDrop(drag tabDrag, target app.ConsoleRecord, spot dropSpot) {
	defer a.bumpTabs()
	m := a.consoleMgr()
	if m == nil {
		return
	}
	ws, ok := m.ActiveWorkspace()
	if !ok {
		return
	}
	before := ""
	if spot == dropBefore {
		before = target.ID
	} else {
		before = nextWorkspaceMember(ws, target.ID)
	}
	if err := m.Store().MoveWorkspaceMember(ws.ID, drag.id, before); err != nil {
		app.LogWarn("console", "tab move failed", "id", drag.id, "before", before, "err", err.Error())
		return
	}
	app.LogInfo("console", "tab moved", "id", drag.id, "before", before)
}

// nextWorkspaceMember 返回成员里的下一个控制台 id；末尾返回空串。
func nextWorkspaceMember(ws app.WorkspaceRecord, id string) string {
	for i, member := range ws.Members {
		if member == id && i+1 < len(ws.Members) {
			return ws.Members[i+1]
		}
	}
	return ""
}

// touchConsoleMRU 把控制台置顶到最近使用列表（Ctrl+Tab 用）；列表封顶 16 条。
func (a *root) touchConsoleMRU(id string) {
	kept := make([]string, 0, len(a.tabs.MRU)+1)
	kept = append(kept, id)
	for _, v := range a.tabs.MRU {
		if v != id {
			kept = append(kept, v)
		}
	}
	if len(kept) > 16 {
		kept = kept[:16]
	}
	a.tabs.MRU = kept
}

// switchToRecentConsole 切到最近使用过的那个标签（控制台或表视图）；
// 连续按就在最近两个之间来回切（Alt-Tab 式）。
func (a *root) switchToRecentConsole() {
	m := a.consoleMgr()
	open := map[string]bool{}
	if m != nil {
		for _, rec := range m.Open() {
			open[rec.ID] = true
		}
	}
	current := a.activeTabKey()
	for _, key := range a.tabs.MRU {
		if key == current {
			continue
		}
		if id, ok := strings.CutPrefix(key, "mon:"); ok {
			if t := a.monitorByID(id); t != nil {
				connID := t.connID
				a.deferUI(func() { a.activateMonitor(connID) })
				return
			}
			continue
		}
		if id, ok := strings.CutPrefix(key, "vw:"); ok {
			if a.viewerByID(id) != nil {
				a.deferActivateViewer(id)
				return
			}
			continue
		}
		if open[key] {
			a.deferActivateConsole(key, "")
			return
		}
	}
}

// activeTabKey 返回当前标签在最近使用序列里的键。
func (a *root) activeTabKey() string {
	if t := a.activeMonitorTab(); t != nil {
		return "mon:" + t.tempID()
	}
	if a.viewerActive() {
		return viewerRuntimeID(a.tabs.ActiveTemp)
	}
	if t := a.activeDBTab(); t != nil {
		return "db:" + t.id
	}
	return a.tabs.ActiveConsole
}

// deferCloseAllConsoles 安排下一帧关闭当前工作区的全部控制台。
func (a *root) deferCloseAllConsoles() {
	a.deferUI(func() { a.closeAllConsoles() })
}

// closeAllConsoles 先保存再关闭全部控制台；任一外部文件冲突/缺失且本地有改动时
// 一个都不关，激活并打开它的处理弹窗，等用户手动选择。
func (a *root) closeAllConsoles() {
	defer a.bumpTabs()
	m := a.consoleMgr()
	if m == nil {
		return
	}
	if err := a.flushActive(); err != nil {
		a.toastError(locales.TabCloseFailed(err.Error()))
		return
	}
	a.pollExternalFiles(true)
	open := m.Open()
	for _, rec := range open {
		if a.externalHasLocalChanges(rec.ID) {
			a.deferActivateConsole(rec.ID, "")
			a.external.ResolveOpen = true
			a.external.Msg = locales.TabExtUnresolved()
			return
		}
	}
	for _, rec := range open {
		if err := m.Flush(rec.ID); err != nil {
			a.toastError(locales.TabCloseFailed(err.Error()))
			return
		}
	}
	for _, rec := range open {
		if err := m.CloseConsole(rec.ID); err != nil {
			a.toastError(locales.TabCloseFailed(err.Error()))
			app.LogWarn("console", "close all failed", "id", rec.ID, "err", err.Error())
			return
		}
	}
	app.LogInfo("console", "close all", "count", len(open))
	a.afterActiveRemoved()
}

// closeConsole 把控制台移出当前工作区（文件与元数据保留）。
func (a *root) closeConsole(id string) {
	defer a.bumpTabs()
	m := a.consoleMgr()
	if m == nil {
		return
	}
	if a.externalHasLocalChanges(id) {
		a.deferActivateConsole(id, "")
		a.external.ResolveOpen = true
		a.external.Msg = locales.TabExtUnresolved()
		return
	}
	wasActive := a.tabs.ActiveConsole == id
	if err := m.CloseConsole(id); err != nil {
		a.reportBackgroundError(locales.TabCloseFailed(err.Error()))
		app.LogWarn("console", "close failed", "id", id, "err", err.Error())
		return
	}
	app.LogInfo("console", "close", "id", id)
	if wasActive {
		a.afterActiveRemoved()
	}
}

// afterActiveRemoved 在当前激活控制台消失后回落到工作区的激活控制台或空态。
func (a *root) afterActiveRemoved() {
	m := a.consoleMgr()
	if m == nil {
		a.clearEditorConsole()
		return
	}
	if rec, ok := m.Active(); ok {
		a.deferActivateConsole(rec.ID, "")
		return
	}
	a.clearEditorConsole()
}

// clearEditorConsole 进入「无激活控制台」空态。
func (a *root) clearEditorConsole() {
	defer a.bumpTabs()
	a.saveStmtRuns(a.tabs.ActiveConsole)
	a.tabs.StmtRuns, a.tabs.ActiveStmt = nil, 0
	a.tabs.ActiveConsole = ""
	a.code.Clear()
	a.refreshStmtMarks()
	a.tabs.LastCaret = [2]int{}
	a.tabs.LastScroll = 0
}

// workspaceMenu 构建工作区切换菜单。
func (a *root) workspaceMenu(menu *ui.Menu) {
	m := a.consoleMgr()
	if m == nil {
		return
	}
	active, hasActive := m.ActiveWorkspace()
	for _, ws := range m.Workspaces() {
		menu.Item(ws.Name).Checked(hasActive && ws.ID == active.ID).OnClick(func() {
			a.deferSwitchWorkspace(ws.ID)
		})
	}
	menu.Separator()
	menu.Item(locales.WsMenuNew()).OnClick(func() {
		a.openModal("ws-new", "", "")
	})
	menu.Item(locales.WsMenuRenameCurrent()).Disabled(!hasActive).OnClick(func() {
		a.openModal("ws-rename", active.ID, active.Name)
	})
	menu.Item(locales.WsMenuDeleteCurrent()).Disabled(!hasActive).OnClick(func() {
		a.openModal("ws-delete", active.ID, active.Name)
	})
}

// openModal 打开标签/工作区相关弹窗。
func (a *root) openModal(kind, target, text string) {
	a.modal.Kind, a.modal.Target, a.modal.Text, a.modal.Err = kind, target, text, ""
}

// tabModal 渲染重命名/删除/工作区弹窗。
func (a *root) tabModal() {
	if a.modal.Kind == "" {
		return
	}
	m := a.consoleMgr()
	if m == nil {
		a.modal.Kind = ""
		return
	}
	open := true
	// TODO(mygo 1.0): legacyModal takes a signal in 1.0, not a pointer: keep open in a *ui.Signal and pass it
	// TODO(mygo 1.0): legacyModal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	legacyModal(&open, func() {
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch a.modal.Kind {
		case "rename":
			ui.Text(locales.ModalRenameConsole()).Style(s.FontWeight(s.Bold))
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.modal.Text in a *ui.Signal and pass it
			ui.TextInput(ptrSignal(&a.modal.Text)).Placeholder(locales.ModalName()).AutoFocus()
			a.modalButtons(func() {
				if strings.TrimSpace(a.modal.Text) == "" {
					a.modal.Err = locales.ModalNameEmpty()
					return
				}
				if err := m.Rename(a.modal.Target, a.modal.Text); err != nil {
					a.modal.Err = locales.ModalRenameFailed(err.Error())
					return
				}
				app.LogInfo("console", "rename", "id", a.modal.Target, "name", a.modal.Text)
				a.modal.Kind = ""
			})
		case "delete":
			ui.Text(locales.ModalDeleteConsole(a.modal.Text)).Style(s.FontWeight(s.Bold))
			hint := locales.ModalDeleteConsoleHint()
			if rec, ok := a.store.GetConsole(a.modal.Target); ok && rec.External {
				hint = locales.ModalUnlinkConsoleHint()
			}
			ui.Text(hint).Style(s.TextColor(s.Palette.TextMuted))
			a.modalButtons(func() {
				wasActive := a.tabs.ActiveConsole == a.modal.Target
				if err := m.DeleteConsole(a.modal.Target); err != nil {
					a.modal.Err = locales.ModalDeleteFailed(err.Error())
					app.LogWarn("console", "delete failed", "id", a.modal.Target, "err", err.Error())
					return
				}
				app.LogInfo("console", "delete", "id", a.modal.Target)
				delete(a.tabs.Consoles, a.modal.Target)
				delete(a.tabs.LastVer, a.modal.Target)
				a.removeExternalState(a.modal.Target)
				a.dropStmtRunsOf([]string{a.modal.Target})
				a.code.Drop(a.modal.Target)
				a.modal.Kind = ""
				if wasActive {
					a.afterActiveRemoved()
				}
			})
		case "ws-new":
			ui.Text(locales.ModalNewWorkspace()).Style(s.FontWeight(s.Bold))
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.modal.Text in a *ui.Signal and pass it
			ui.TextInput(ptrSignal(&a.modal.Text)).Placeholder(locales.ModalWorkspaceNamePlaceholder()).AutoFocus()
			a.modalButtons(func() {
				ws, err := m.CreateWorkspace(a.modal.Text)
				a.bumpTabs()
				if err != nil {
					a.modal.Err = locales.ModalNewWorkspaceFailed(err.Error())
					return
				}
				a.modal.Kind = ""
				a.clearEditorConsole()
				_ = ws
			})
		case "ws-rename":
			ui.Text(locales.ModalRenameWorkspace()).Style(s.FontWeight(s.Bold))
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.modal.Text in a *ui.Signal and pass it
			ui.TextInput(ptrSignal(&a.modal.Text)).Placeholder(locales.ModalName()).AutoFocus()
			a.modalButtons(func() {
				if err := m.RenameWorkspace(a.modal.Target, a.modal.Text); err != nil {
					a.modal.Err = locales.ModalRenameFailed(err.Error())
					return
				}
				a.modal.Kind = ""
			})
		case "ws-delete":
			ui.Text(locales.ModalDeleteWorkspace(a.modal.Text)).Style(s.FontWeight(s.Bold))
			ui.Text(locales.ModalDeleteWorkspaceHint()).Style(s.TextColor(s.Palette.TextMuted))
			a.modalButtons(func() {
				if err := m.DeleteWorkspace(a.modal.Target); err != nil {
					a.modal.Err = locales.ModalDeleteFailed(err.Error())
					return
				}
				a.modal.Kind = ""
				if rec, ok := m.Active(); ok {
					a.deferActivateConsole(rec.ID, "")
				} else {
					a.clearEditorConsole()
				}
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.modal.Err != "" {
			ui.Text(a.modal.Err).Style(s.TextColor(s.Palette.Danger))
		}
	})
	if !open {
		a.modal.Kind = ""
	}
}

// modalButtons 渲染「取消 / 保存」两个按钮，保存时执行 save。
func (a *root) modalButtons(save func()) {
	ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
		// TODO(mygo 1.0): this handler changes a.modal.Kind, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		ui.Button(locales.CommonCancel()).OnClick(func() {
			a.modal.Kind = ""
		})
		ui.PrimaryButton(locales.CommonSave()).OnClick(func() {
			save()
		})
	})
}
