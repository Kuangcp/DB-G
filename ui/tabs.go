package ui

import (
	"sort"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

// consoleTabs 渲染当前工作区的控制台标签，现在放在顶部标题栏里。
// 标签行横向滚动：放不下就裁掉，滚轮/横向滚动看前后，不再折叠成 More 菜单。
func (a *root) consoleTabsNow() {
	empty := a.tabs.Strip.Select(func(list *[]tabStripItem) bool { return len(*list) == 0 })
	ui.Show(empty, func() {
		ui.Text(locales.TabEmptyHint()).Style(s.TextColor(s.Palette.TextMuted), s.FontSize(a.tabFontSize()), s.SingleLine(true))
		ui.Spacer()
	})
	ui.Show(func() bool { return !empty.Get() }, func() { a.tabStrip() })
}

// tabStrip 是标签条本体：滚动容器与滚动条只建一次，行由 ForStore 按 Key 维护。
func (a *root) tabStrip() {
	c := ui.Current()
	sc := ui.ScrollView().Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Grow(1), s.MinWidth(0), s.Padding(tabScrollRoom/2, 0)).
		TrackScroll(a.tabs.TabScroll).Label(locales.TabToolbarLabel()).
		KeepScrollbars(false).ScrollbarAxes(true, false).
		ScrollbarStyle(a.tabBarStyle(false))
	ui.Watch(a.tabs.ScrollShown.Get, func(shown, _ bool) {
		sc.KeepScrollbars(shown)
		sc.ScrollbarStyle(a.tabBarStyle(shown))
	})
	ui.Watch(func() float32 { return a.tabs.TabScroll.X() }, func(x, prev float32) {
		if x != prev {
			a.showTabScrollbar(c)
		}
	})
	// 竖直滚轮转成横向滚动；横向滚轮/触控板交给容器自己处理。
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
		a.showTabScrollbar(c)
		return true
	})
	sc.Children(func() {
		ui.ForStore(a.tabs.Strip, func(it tabStripItem) string { return it.Key }, a.tabStripRow)
	})
}

// tabBarStyle 返回标签行滚动条样式；隐藏时用透明色而不关坐标轴，
// 避免拖动中的滚动条被中途终止。
func (a *root) tabBarStyle(shown bool) ui.ScrollbarStyle {
	bar := ui.ScrollbarStyle{ThumbWidth: 2, TrackWidth: 6}
	if !shown {
		invisible := s.RGBA(255, 255, 255, 0)
		bar.Thumb, bar.Hover, bar.Active, bar.Track = invisible, invisible, invisible, invisible
	}
	return bar
}

// showTabScrollbar 让标签行滚动条现身，并安排 2 秒后隐藏。
func (a *root) showTabScrollbar(c *ui.Context) {
	a.tabs.TabScrollShown = true
	a.tabs.TabScrollUntil = c.Now().Add(tabScrollbarLinger)
	if !a.tabs.ScrollShown.Peek() {
		a.tabs.ScrollShown.Set(true)
	}
	a.tabs.TabScrollHideSeq++
	seq := a.tabs.TabScrollHideSeq
	c.After(tabScrollbarLinger, func() { a.hideTabScrollbar(c, seq) })
}

// hideTabScrollbar 到点隐藏滚动条；拖动/指针按下时重新计时。
func (a *root) hideTabScrollbar(c *ui.Context, seq uint64) {
	if seq != a.tabs.TabScrollHideSeq {
		return
	}
	if a.pointerDown || a.tabs.TabScrollHeld {
		a.tabs.TabScrollUntil = c.Now().Add(tabScrollbarLinger)
		a.tabs.TabScrollHideSeq++
		next := a.tabs.TabScrollHideSeq
		c.After(tabScrollbarLinger, func() { a.hideTabScrollbar(c, next) })
		return
	}
	a.tabs.TabScrollShown = false
	a.tabs.ScrollShown.Set(false)
}

// tabStripLabel 是标签的无障碍/文字标签：控制台名、临时标签名，带未保存与外部告警前缀。
func tabStripLabel(it tabStripItem) string {
	label := it.Title
	if it.ShowSub && it.Sub != "" {
		label += " / " + it.Sub
	}
	if it.Warn {
		label = "⚠ " + label
	}
	if it.Dirty {
		label = "● " + label
	}
	return label
}

// tabStripRow 是标签条的一行：行只建一次，标题/激活/脏标记通过 Store 的 Select 绑定。
func (a *root) tabStripRow(st *ui.Store[tabStripItem]) {
	item := st.Peek()
	if item.Kind == tabGroupHeader {
		a.tabStripGroupHeader(st)
		return
	}
	c := ui.Current()
	t := themeOf(c)
	size, height := a.tabFontSize(), a.tabContentHeight()
	key, kind, id, connID := item.Key, item.Kind, item.ID, item.ConnID

	first := st.Select(func(it *tabStripItem) bool { return it.First })
	groupStart := st.Select(func(it *tabStripItem) bool { return it.GroupStart })
	active := st.Select(func(it *tabStripItem) bool { return it.Active })
	dirty := st.Select(func(it *tabStripItem) bool { return it.Dirty })
	warn := st.Select(func(it *tabStripItem) bool { return it.Warn })
	title := st.Select(func(it *tabStripItem) string { return it.Title })
	sub := st.Select(func(it *tabStripItem) string { return it.Sub })
	showSub := st.Select(func(it *tabStripItem) bool { return it.ShowSub })
	label := st.Select(func(it *tabStripItem) string { return tabStripLabel(*it) })

	btn := ui.ButtonBase().Label(label).Style(s.Gap(5), s.Height(height), s.Padding(2, 9))
	btn.Style(s.Dynamic(func() s.Attr {
		if first.Get() || groupStart.Get() {
			return s.BorderWidth(0)
		}
		return s.Of(s.BorderWidth(0, 0, 0, 1), s.BorderColor(t.Border))
	}))
	btn.Style(s.Hover(s.Background(t.SurfaceHover)))
	// 上边线画出来而不是边框，切换时尺寸与文字位置不动；激活变化会由
	// 标题/颜色绑定带回一次重绘。
	btn.Draw(func(p *ui.Painter, r ui.Rect) {
		if active.Peek() {
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 2}, t.Accent, 0)
		}
	})
	bold := ui.NewMemo(func() s.Weight {
		if active.Get() {
			return s.Bold
		}
		return s.Regular
	})
	titleCol := ui.NewMemo(func() s.Color {
		if active.Get() {
			return t.Text
		}
		return t.TextMuted
	})
	subCol := ui.NewMemo(func() s.Color {
		if active.Get() {
			return t.Text
		}
		return t.TextMuted
	})

	btn.Children(func() {
		ui.Show(warn, func() {
			ui.Text("⚠").Style(s.FontSize(10), s.TextColor(s.Palette.Danger)).Tooltip(locales.TabExtWarnTooltip())
		})
		ui.Show(dirty, func() {
			ui.Text("●").Style(s.FontSize(10), s.TextColor(s.Palette.Accent))
		})
		switch kind {
		case tabConsole:
			if icon := connKindIcon(item.IconKind); icon != nil {
				ui.Icon(icon).Style(s.FontSize(size), s.TextColor(connKindColor(item.IconKind)))
			}
			ui.Text(title).Style(s.FontSize(size), s.SingleLine(true), s.FontWeight(bold), s.TextColor(titleCol))
			ui.Show(showSub, func() {
				small := max(float32(10), size-2)
				ui.Text("/").Style(s.FontSize(small), s.TextColor(s.Palette.TextMuted))
				ui.Text(sub).Style(s.FontSize(small), s.SingleLine(true), s.TextColor(subCol))
			})
		case tabViewer:
			if icon := objectKindIcon(item.ObjectKind); icon != nil {
				ui.Icon(icon).Style(s.FontSize(size), s.TextColor(s.Palette.TextMuted))
			}
			ui.Text(title).Style(s.FontSize(size), s.SingleLine(true), s.FontWeight(bold), s.TextColor(titleCol))
		case tabDB:
			ui.Icon(iconDatabase).Style(s.FontSize(size), s.TextColor(s.Palette.TextMuted))
			ui.Text(title).Style(s.FontSize(size), s.SingleLine(true), s.FontWeight(bold), s.TextColor(titleCol))
		case tabResource:
			if kind := a.connKindOf(connID); true {
				if icon := connKindIcon(kind); icon != nil {
					ui.Icon(icon).Style(s.FontSize(size), s.TextColor(connKindColor(kind)))
				}
			}
			ui.Text(title).Style(s.FontSize(size), s.SingleLine(true), s.FontWeight(bold), s.TextColor(titleCol))
		case tabMonitor:
			ui.Icon(iconActivity).Style(s.FontSize(size), s.TextColor(s.Palette.TextMuted))
			ui.Text(title).Style(s.FontSize(size), s.SingleLine(true), s.FontWeight(bold), s.TextColor(titleCol))
			if item.ShowSub {
				small := max(float32(10), size-2)
				ui.Text("/").Style(s.FontSize(small), s.TextColor(s.Palette.TextMuted))
				ui.Text(sub).Style(s.FontSize(small), s.SingleLine(true), s.TextColor(subCol))
			}
		case tabTool:
			if svg := toolSVG(item.Icon); svg != nil {
				ui.Icon(svg).Style(s.FontSize(size), s.TextColor(s.Palette.TextMuted))
			} else {
				ui.Icon(iconFunction).Style(s.FontSize(size), s.TextColor(s.Palette.TextMuted))
			}
			ui.Text(title).Style(s.FontSize(size), s.SingleLine(true), s.FontWeight(bold), s.TextColor(titleCol))
		}
	})

	switch kind {
	case tabConsole:
		if name := a.connName(connID); name != "" {
			btn.Tooltip(name)
		}
		attachTabDrag(btn, id, item.GroupKey)
		if rec, ok := a.store.GetConsole(id); ok {
			a.attachTabDrop(btn, rec, false)
			a.consoleTabMenu(btn, rec)
		}
	case tabViewer:
		btn.Tooltip(locales.ViewerTabTooltip(a.connName(connID), item.Title))
		if vt := a.viewerByID(id); vt != nil {
			a.viewerTabMenu(btn, vt)
		}
	case tabDB:
		btn.Tooltip(locales.ViewerTabTooltip(a.connName(connID), item.Title))
		btn.ContextMenu(func(m *ui.Menu) {
			m.Item(locales.CommonClose()).OnClick(func() { a.closeDBTab(id) })
		})
	case tabResource:
		btn.Tooltip(a.connName(connID))
		btn.ContextMenu(func(m *ui.Menu) {
			m.Item(locales.CommonClose()).OnClick(func() { a.closeResourceTab(id) })
		})
	case tabMonitor:
		btn.Tooltip(locales.MonitorTabTooltip(item.Sub))
		btn.ContextMenu(func(m *ui.Menu) {
			m.Item(locales.TabMenuClose()).OnClick(func() { a.closeMonitorTab(connID) })
		})
	case tabTool:
		if t := a.toolByID(id); t != nil {
			btn.Tooltip(locales.ToolPluginInfo(t.pluginName, t.version))
			btn.ContextMenu(func(m *ui.Menu) {
				m.Item(locales.TabMenuClose()).OnClick(func() { a.closeToolTab(id) })
			})
		}
	}

	btn.OnClick(func() {
		switch kind {
		case tabConsole:
			a.deferActivateConsole(id, "")
		case tabViewer:
			a.deferActivateViewer(id)
		case tabDB:
			a.activateDBTab(id)
		case tabResource:
			a.activateResourceTab(id)
		case tabMonitor:
			a.deferActivateMonitor(connID)
		case tabTool:
			a.deferActivateTool(id)
		}
	})
	ui.Watch(active.Get, func(v, _ bool) {
		if !v {
			return
		}
		a.tabs.ShownTab = key
		c.Post(func() {
			c.Post(func() {
				if btn.Valid() {
					btn.ScrollIntoView(ui.ScrollIntoViewOptions{})
				}
			})
		})
	})
}

// tabStripGroupHeader 是横向标签条里的分组占位：高亮底色 + 圆角，明确不是可点的控制台标签。
func (a *root) tabStripGroupHeader(st *ui.Store[tabStripItem]) {
	c := ui.Current()
	t := themeOf(c)
	item := st.Peek()
	label := st.Select(func(it *tabStripItem) string { return it.Title })
	size := max(float32(10), a.tabFontSize()-2)
	height := max(float32(16), a.tabContentHeight()-6)
	row := ui.Row().Style(
		s.Align(s.Center), s.AlignSelf(s.Center), s.Gap(4),
		s.Height(height), s.Padding(0, 7),
		s.Margin(t.Space(0.25), t.Space(0.75)),
		s.Radius(t.Space(1)), s.Background(t.Accent.Alpha(0.14)),
	)
	row.Tooltip(item.Title)
	row.Children(func() {
		if icon := connKindIcon(item.IconKind); icon != nil {
			ui.Icon(icon).Style(s.FontSize(size), s.TextColor(connKindColor(item.IconKind)))
		}
		ui.Text(label).Style(s.FontSize(size), s.FontWeight(s.Bold), s.TextColor(t.Accent), s.SingleLine(true))
	})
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
	case a.activeResourceTab() != nil:
		key = "r:" + activeTemp
	case a.activeMonitorTab() != nil:
		key = "m:" + activeTemp
	case a.activeViewerTab() != nil:
		key = "v:" + activeTemp
	case a.activeDBTab() != nil:
		key = "d:" + activeTemp
	case a.activeToolTab() != nil:
		key = "t:" + activeTemp
	case activeConsole != "":
		key = "c:" + activeConsole
	}
	return key, key != "" && key != a.tabs.ShownTab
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

// tabsRow 是标题栏下的控制台标签行（标签之间用竖线分隔）。最左侧是标签设置，
// 右侧留给当前数据源的新建控制台入口。超出可视区的标签靠横向滚动看，
// 不再放右箭头提示（它随滚动出现/消失会改变可用宽度，滚到右边时一跳一跳）。
func (a *root) tabsRow() {
	ui.Row().Style(s.Align(s.Center), s.Width(s.Fill), s.Padding(0, 8), s.Gap(2)).Children(func() {
		a.tabSettingsButton()
		a.consoleTabsNow()
		// 只让右侧新建按钮跟随活动控制台；标签行本身由 Store 局部更新。
		ui.DynamicOn(func() int { return a.tabs.Version.Get() }, func(int) {
			a.tabNewConsoleButton()
		})
	})
}

// tabPosition 是当前控制台标签的位置（top/left/right）。
func (a *root) tabPosition() string {
	return app.NormalizeConsolePrefs(a.settings.ConsolePrefs).TabPosition
}

// tabGroupMode 是当前控制台标签的分组方式（none/connection/kind）。
func (a *root) tabGroupMode() string {
	return app.NormalizeConsolePrefs(a.settings.ConsolePrefs).TabGroup
}

// tabPanelCollapsed 报告左右布局时标签面板是否折叠。
func (a *root) tabPanelCollapsed() bool {
	return a.settings.ConsolePrefs.TabPanelCollapsed
}

// tabSettingsButton 是标签设置入口：位置与分组两个模块。
func (a *root) tabSettingsButton() ui.Element {
	b := iconButtonPlain(iconSettings, locales.TabSettings(), s.Palette.TextMuted)
	b.Menu(func(m *ui.Menu) {
		m.Item(locales.TabMenuPositionSection()).Disabled(true)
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
		m.Separator()
		m.Item(locales.TabMenuGroupSection()).Disabled(true)
		group := a.tabGroupMode()
		for _, opt := range []struct{ group, label string }{
			{app.TabGroupNone, locales.TabGroupNone()},
			{app.TabGroupConnection, locales.TabGroupConnection()},
			{app.TabGroupKind, locales.TabGroupKind()},
		} {
			m.Item(opt.label).Radio(group == opt.group).OnClick(func() {
				a.setTabGroup(opt.group)
			})
		}
	})
	return b
}

// setTabGroup 换标签分组方式并落盘；顺序变了要重置横向滚动并重新露出活动标签。
func (a *root) setTabGroup(group string) {
	p := a.settings.ConsolePrefs
	if app.NormalizeConsolePrefs(p).TabGroup == group {
		return
	}
	p.TabGroup = group
	a.setConsolePrefs(p)
	if a.tabs.TabScroll != nil {
		a.tabs.TabScroll.ScrollTo(0, 0)
	}
	a.tabs.ShownTab = ""
	a.tabsChanged()
	app.LogInfo("console", "tab group", "group", group)
}

// tabGroupCollapsed 报告左右面板里的某个分组是否折叠。
func (a *root) tabGroupCollapsed(key string) bool {
	if key == "" {
		return false
	}
	for _, k := range a.settings.ConsolePrefs.TabCollapsedGroups {
		if k == key {
			return true
		}
	}
	return false
}

// setTabGroupCollapsed 折叠/展开左右面板的一个分组并落盘。
func (a *root) setTabGroupCollapsed(key string, collapsed bool) {
	if key == "" {
		return
	}
	p := a.settings.ConsolePrefs
	next := make([]string, 0, len(p.TabCollapsedGroups)+1)
	for _, k := range p.TabCollapsedGroups {
		if k != key {
			next = append(next, k)
		}
	}
	if collapsed {
		next = append(next, key)
	}
	sort.Strings(next)
	p.TabCollapsedGroups = next
	a.setConsolePrefs(p)
	a.tabsChanged()
}

// setTabPosition 换标签位置并落盘；左右布局的搜索状态不跨布局保留。
func (a *root) setTabPosition(pos string) {
	p := a.settings.ConsolePrefs
	if p.TabPosition == pos {
		return
	}
	p.TabPosition = pos
	a.flushTabPanelWidth()
	a.tabs.PanelSearch, a.tabs.ShownTab = false, ""
	a.tabs.PanelFilter.Set("")
	a.setConsolePrefs(p)
	a.bumpTabChrome()
	a.tabsChanged()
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
		a.tabs.PanelSearch = false
		a.tabs.PanelFilter.Set("")
	}
	a.setConsolePrefs(p)
	a.bumpTabChrome()
	a.tabsChanged()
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
	ui.DynamicOn(func() [2]int {
		return [2]int{a.tabs.Version.Get(), a.tabChromeVersion.Get()}
	}, func([2]int) {
		a.tabsPanelNow(left)
	})
}

func (a *root) tabsPanelNow(left bool) {
	c := ui.Current()
	t := themeOf(c)
	collapsed := a.tabPanelCollapsed()
	// 展开态由外层 Split 决定面板宽度，面板自身必须 Fill 跟随分隔线拖动；
	// 只有折叠态（不走 Split）才固定成图标条宽度，否则拖动时分隔线在动、
	// 面板内容宽度却不变（右侧还会留下空白）。
	panel := ui.Column().Direction(ui.LeftToRight).Style(s.Height(s.Fill), s.Background(s.Palette.
		Surface), s.Padding(0, t.Space(1)), s.Gap(t.Space(0.5)), s.BorderColor(s.Palette.
		Border))
	if collapsed {
		panel.Style(s.Width(tabPanelCollapsedWidth))
	} else {
		panel.Style(s.Width(s.Fill))
	}
	if left {
		panel.Style(s.BorderWidth(0, 1, 0, 0))
	} else {
		panel.Style(s.BorderWidth(0, 0, 0, 1))
	}
	panel.Children(func() {
		if collapsed {
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(t.Space(0.5), 0)).Children(func() {
				a.tabPanelToggleButton(left)
			})
		} else {
			a.tabPanelHeader(left)
			if a.tabs.PanelSearch {
				ui.TextInput(a.tabs.PanelFilter).Label(locales.TabPanelSearchPlaceholder()).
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
	t := themeOf(c)
	ui.Row().Style(s.Width(s.Fill), s.Gap(1), s.Align(s.Center), s.Padding(t.Space(0.5), 0)).Children(func() {
		a.tabNewConsoleButton()
		search := iconButtonPlain(iconSearch, locales.TabPanelSearch(), s.Palette.TextMuted)
		if a.tabs.PanelSearch {
			search.Style(s.Background(s.Palette.SurfaceHover))
		}
		search.OnClick(func() {
			a.tabs.PanelSearch = !a.tabs.PanelSearch
			if !a.tabs.PanelSearch {
				a.tabs.PanelFilter.Set("")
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

// tabPanelTabs 渲染面板里的控制台行与表视图行，按搜索关键字过滤；分组时每组先画标题。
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
	filter := strings.TrimSpace(a.tabs.PanelFilter.Peek())
	shown := 0
	for _, g := range a.groupTabItems(a.collectTabItems()) {
		matches := make([]tabStripItem, 0, len(g.Items))
		for _, it := range g.Items {
			if tabMatchesFilter(filter, a.tabPanelItemLabel(it, counts[it.ConnID] > 1)) {
				matches = append(matches, it)
			}
		}
		if len(matches) == 0 {
			continue
		}
		groupCollapsed := a.tabGroupCollapsed(g.Key)
		if g.Label != "" {
			count := len(g.Items)
			if filter != "" {
				count = len(matches)
			}
			a.tabPanelGroupHeader(g, count, groupCollapsed, collapsed)
			shown++
		}
		// 搜索时忽略折叠，命中的标签始终露出来。
		if groupCollapsed && filter == "" {
			continue
		}
		for _, it := range matches {
			row, ok := a.tabPanelItemRow(it, counts[it.ConnID] > 1, collapsed)
			if !ok {
				continue
			}
			if reveal && key == it.Key {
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
	ui.Text(hint).Style(s.FontSize(max(float32(10), a.tabFontSize()-2)), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Padding(0, 2)).Tooltip(hint)
}

// tabPanelItemLabel 是面板里的过滤文字：控制台沿用标签文字，临时标签带数据源名。
func (a *root) tabPanelItemLabel(it tabStripItem, showConsole bool) string {
	switch it.Kind {
	case tabViewer, tabDB:
		return it.Title + " · " + a.connName(it.ConnID)
	case tabMonitor:
		return it.Title + " · " + it.Sub
	case tabResource:
		return it.Title
	case tabTool:
		return it.Title
	}
	label := it.Title
	if showConsole && it.ShowSub && it.Sub != "" {
		label += " / " + it.Sub
	}
	if it.Warn {
		label = "⚠ " + label
	}
	if it.Dirty {
		label = "● " + label
	}
	return label
}

// tabPanelItemRow 按标签类型渲染面板行；目标已消失时 found 为 false。
func (a *root) tabPanelItemRow(it tabStripItem, showConsole, collapsed bool) (ui.Element, bool) {
	switch it.Kind {
	case tabConsole:
		if a.store != nil {
			if rec, ok := a.store.GetConsole(it.ID); ok {
				return a.tabPanelConsoleRow(rec, showConsole, collapsed), true
			}
		}
	case tabViewer:
		if t := a.viewerByID(it.ID); t != nil {
			return a.tabPanelViewerRow(t, collapsed), true
		}
	case tabDB:
		if t := a.dbByID(it.ID); t != nil {
			return a.tabPanelDBRow(t, collapsed), true
		}
	case tabMonitor:
		if t, ok := a.tabs.tempTabOf(it.ID).(*monitorTab); ok {
			return a.tabPanelMonitorRow(t, collapsed), true
		}
	case tabResource:
		if t := a.resourceByID(it.ID); t != nil {
			return a.tabPanelResourceRow(t, collapsed), true
		}
	case tabTool:
		if t := a.toolByID(it.ID); t != nil {
			return a.tabPanelToolRow(t, collapsed), true
		}
	}
	return ui.Element{}, false
}

// tabPanelGroupHeader 是面板里的分组标题：展开时图标 + 名称 + 数量与折叠箭头，
// 折叠时只留图标/分隔线；点击标题折叠或展开该组。
func (a *root) tabPanelGroupHeader(g tabGroup, count int, groupCollapsed, panelCollapsed bool) {
	c := ui.Current()
	t := themeOf(c)
	if panelCollapsed {
		if g.Kind == "" {
			ui.Row().Style(s.Width(s.Fill), s.Height(1), s.Background(t.Border))
			return
		}
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(t.Space(0.5), 0)).Children(func() {
			if icon := connKindIcon(g.Kind); icon != nil {
				ui.Icon(icon).Style(s.FontSize(14), s.TextColor(connKindColor(g.Kind))).Tooltip(g.Label)
			}
		})
		return
	}
	size := max(float32(10), a.tabFontSize()-2)
	label := g.Label
	if count > 0 {
		label += " " + strconv.Itoa(count)
	}
	row := ui.ButtonBase().Label(label).Tooltip(g.Label)
	row.Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Gap(4),
		s.Padding(t.Space(0.75), t.Space(1.5)),
		s.BorderWidth(1, 0, 0, 0), s.BorderColor(t.Border),
		s.Hover(s.Background(t.SurfaceHover)))
	row.Children(func() {
		icon := iconChevronDown
		tip := locales.TabGroupCollapse()
		if groupCollapsed {
			icon, tip = iconChevronRight, locales.TabGroupExpand()
		}
		ui.Icon(icon).Style(s.FontSize(size+1), s.TextColor(t.TextMuted)).Tooltip(tip)
		if kindIcon := connKindIcon(g.Kind); kindIcon != nil {
			ui.Icon(kindIcon).Style(s.FontSize(size+1), s.TextColor(connKindColor(g.Kind)))
		}
		ui.Text(g.Label).Style(s.FontSize(size), s.FontWeight(s.Bold), s.TextColor(t.TextMuted), s.SingleLine(true)).Tooltip(g.Label)
		ui.Spacer()
		ui.Text(strconv.Itoa(count)).Style(s.FontSize(size), s.TextColor(t.TextMuted))
	})
	row.OnClick(func() {
		a.setTabGroupCollapsed(g.Key, !groupCollapsed)
	})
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
	t := themeOf(c)
	height := max(t.Space(7), a.tabFontSize()*1.6+6)
	row := ui.ButtonBase().Label(label).Tooltip(label).Style(s.Height(height), s.Width(s.Fill), s.Align(s.Center))
	if collapsed {
		row.Style(s.Justify(s.Center))
	} else {
		// ButtonBase 默认把内容居中；面板行要像列表一样左对齐。
		row.Style(s.Justify(s.Start)).Style(s.Gap(5)).Style(s.Padding(0, t.Space(1.5)))
	}
	if active {
		row.Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: 2, H: r.H}, s.Palette.Accent, 0)
		})
		row.Style(s.Background(s.Palette.Accent.Alpha(0.12)))
	} else {
		row.Style(s.Hover(s.Background(s.Palette.SurfaceHover)))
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
			if warn {
				ui.Text("⚠").Style(s.FontSize(10), s.TextColor(s.Palette.Danger))
			}
			if dirty {
				ui.Text("●").Style(s.FontSize(10), s.TextColor(s.Palette.Accent))
			}
		}
		if icon := connKindIcon(kind); icon != nil {
			ui.Icon(icon).Style(s.FontSize(15), s.TextColor(connKindColor(kind)))
		}
		if collapsed {
			return
		}
		srcText := ui.Text(src).Style(s.FontSize(size), s.SingleLine(true))
		if active {
			srcText.Style(s.FontWeight(s.Bold))
		}
		if showConsole {
			sub := max(float32(10), size-2)
			ui.Text("/").Style(s.FontSize(sub), s.TextColor(s.Palette.TextMuted))
			col := s.Palette.TextMuted
			if active {
				col = s.Palette.Text
			}
			ui.Text(rec.Name).Style(s.FontSize(sub), s.TextColor(col), s.SingleLine(true))
		}
	})
	row.OnClick(func() {
		a.deferActivateConsole(rec.ID, "")
	})
	attachTabDrag(row, rec.ID, a.tabGroupKey(rec.ConnectionID))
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
		if icon := objectKindIcon(t.obj.Kind); icon != nil {
			ui.Icon(icon).Style(s.FontSize(15), s.TextColor(s.Palette.TextMuted))
		}
		if collapsed {
			return
		}
		txt := ui.Text(t.obj.Name).Style(s.FontSize(a.tabFontSize()), s.SingleLine(true))
		if active {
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
		title := ui.Text(locales.MonitorTabTitle()).Style(s.FontSize(a.tabFontSize()), s.SingleLine(true))
		if active {
			title.Style(s.FontWeight(s.Bold))
		}
		sub := max(float32(10), a.tabFontSize()-2)
		ui.Text("/").Style(s.FontSize(sub), s.TextColor(s.Palette.TextMuted))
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

// tabPanelToolRow 渲染面板里的工具标签行。
func (a *root) tabPanelToolRow(t *toolTab, collapsed bool) ui.Element {
	active := a.tabs.ActiveTemp == t.id
	label := t.tool.LabelFor(uiLocale())
	row := a.tabPanelRowFrame(label, collapsed, active)
	row.Tooltip(locales.ToolPluginInfo(t.pluginName, t.version))
	row.Children(func() {
		if svg := toolSVG(t.tool.Icon); svg != nil {
			ui.Icon(svg).Style(s.FontSize(15), s.TextColor(s.Palette.TextMuted))
		} else {
			ui.Icon(iconFunction).Style(s.FontSize(15), s.TextColor(s.Palette.TextMuted))
		}
		if collapsed {
			return
		}
		txt := ui.Text(label).Style(s.FontSize(a.tabFontSize()), s.SingleLine(true))
		if active {
			txt.Style(s.FontWeight(s.Bold))
		}
	})
	row.OnClick(func() {
		a.deferActivateTool(t.id)
	})
	row.ContextMenu(func(menu *ui.Menu) {
		menu.Item(locales.TabMenuClose()).OnClick(func() {
			a.closeToolTab(t.id)
		})
	})
	return row
}

// tabNewConsoleButton 在标签行最右侧新建控制台：用当前激活控制台所属的数据源。
// 没有激活控制台时按钮禁用。
func (a *root) tabNewConsoleButton() {
	connID := ""
	if t := a.activeResourceTab(); t != nil {
		connID = t.connID
	} else if a.store != nil {
		if cur, ok := a.store.GetConsole(a.tabs.ActiveConsole); ok {
			connID = cur.ConnectionID
		}
	}
	b := iconButtonPlain(iconPlus, locales.TabNewConsole(), s.Transparent)
	if connID == "" || kindMeta(a.connKindOf(connID)).Console == engine.SyntaxNone {
		b.Disabled(true)
		return
	}
	b.OnClick(func() {
		m := a.consoleMgr()
		if m == nil {
			return
		}
		rec, err := m.Create(connID, "")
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
	t := themeOf(c)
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
		// 行会被 ForStore 保留：菜单打开时重新取当前名字，改名后右键仍是最新值。
		if cur, ok := a.store.GetConsole(rec.ID); ok {
			rec = cur
		}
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

// tabDrag 是标签拖拽的值：控制台 id 与拖出时的分组键（跨组不允许落点）。
type tabDrag struct {
	id       string
	groupKey string
}

func attachTabDrag(btn ui.Element, id, groupKey string) {
	btn.DragFrom(func() any {
		if ui.Current().Modifiers()&ui.Ctrl == 0 {
			return nil
		}
		return tabDrag{id: id, groupKey: groupKey}
	})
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

// attachTabDrop 把标签接成拖拽目标：在边缘画插入线；分组模式下只接受同组落点。
func (a *root) attachTabDrop(btn ui.Element, target app.ConsoleRecord, vertical bool) {
	btn.OnDrop(func(drag tabDrag, at ui.Point) {
		if a.tabGroupMode() != app.TabGroupNone && drag.groupKey != a.tabGroupKey(target.ConnectionID) {
			return
		}
		if spot, ok := tabDropSpot(btn, drag, target, vertical, at); ok {
			a.applyTabDrop(drag, target, spot)
		}
	})
}

// applyTabDrop 把拖动的控制台移到目标前/后。
func (a *root) applyTabDrop(drag tabDrag, target app.ConsoleRecord, spot dropSpot) {
	defer a.tabsChanged()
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
		if id, ok := strings.CutPrefix(key, "tool:"); ok {
			if a.toolByID(id) != nil {
				a.deferActivateTool(id)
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
	if t := a.activeToolTab(); t != nil {
		return toolMRUKey(t.id)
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
	defer a.tabsChanged()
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
			a.setDialogFlag(&a.external.ResolveOpen, true)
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
	defer a.tabsChanged()
	m := a.consoleMgr()
	if m == nil {
		return
	}
	if a.externalHasLocalChanges(id) {
		a.deferActivateConsole(id, "")
		a.setDialogFlag(&a.external.ResolveOpen, true)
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
	defer a.tabsChanged()
	// 结果区也要重画到空态；否则切到空工作区后旧表格仍留在屏幕上。
	defer a.resultChanged()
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
	a.modal.Kind, a.modal.Target, a.modal.Err = kind, target, ""
	a.modal.Text.Set(text)
	// 弹窗注册表只在外壳重建时绘制；仅改字段不会让弹窗出现。
	a.tabsChanged()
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
	open := ui.NewSignal(true)
	ui.Watch(open.Get, func(v, _ bool) {
		if !v {
			a.modal.Kind = ""
			a.tabsChanged()
		}
	})
	ui.Dialog(open, func(panel ui.Element) {
		switch a.modal.Kind {
		case "rename":
			ui.Text(locales.ModalRenameConsole()).Style(s.FontWeight(s.Bold))
			ui.TextInput(a.modal.Text).Placeholder(locales.ModalName()).AutoFocus()
			a.modalButtons(func() {
				if strings.TrimSpace(a.modal.Text.Peek()) == "" {
					a.modal.Err = locales.ModalNameEmpty()
					return
				}
				if err := m.Rename(a.modal.Target, a.modal.Text.Peek()); err != nil {
					a.modal.Err = locales.ModalRenameFailed(err.Error())
					return
				}
				app.LogInfo("console", "rename", "id", a.modal.Target, "name", a.modal.Text.Peek())
				a.modal.Kind = ""
			})
		case "delete":
			ui.Text(locales.ModalDeleteConsole(a.modal.Text.Peek())).Style(s.FontWeight(s.Bold))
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
			ui.TextInput(a.modal.Text).Placeholder(locales.ModalWorkspaceNamePlaceholder()).AutoFocus()
			a.modalButtons(func() {
				ws, err := m.CreateWorkspace(a.modal.Text.Peek())
				a.tabsChanged()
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
			ui.TextInput(a.modal.Text).Placeholder(locales.ModalName()).AutoFocus()
			a.modalButtons(func() {
				if err := m.RenameWorkspace(a.modal.Target, a.modal.Text.Peek()); err != nil {
					a.modal.Err = locales.ModalRenameFailed(err.Error())
					return
				}
				a.modal.Kind = ""
			})
		case "ws-delete":
			ui.Text(locales.ModalDeleteWorkspace(a.modal.Text.Peek())).Style(s.FontWeight(s.Bold))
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
		if a.modal.Err != "" {
			ui.Text(a.modal.Err).Style(s.TextColor(s.Palette.Danger))
		}
	})
}

// modalButtons 渲染「取消 / 保存」两个按钮，保存时执行 save。
func (a *root) modalButtons(save func()) {
	ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
		ui.Button(locales.CommonCancel()).OnClick(func() {
			a.modal.Kind = ""
			a.tabsChanged()
		})
		ui.PrimaryButton(locales.CommonSave()).OnClick(func() {
			save()
			a.tabsChanged()
		})
	})
}
