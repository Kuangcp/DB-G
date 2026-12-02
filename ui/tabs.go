package ui

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// consoleTabs 渲染当前工作区的控制台标签，现在放在顶部标题栏里。
// 标签行横向滚动：放不下就裁掉，滚轮/横向滚动看前后，不再折叠成 More 菜单。
func (a *root) consoleTabs(c *ui.Context) {
	m := a.consoleMgr()
	var open []app.ConsoleRecord
	if m != nil {
		open = m.Open()
	}
	counts := map[string]int{}
	for _, rec := range open {
		counts[rec.ConnectionID]++
	}
	if len(open) == 0 && len(a.tabs.TempOrder) == 0 {
		ui.Text(c, locales.TabEmptyHint()).TextColor(c.Theme().TextMuted).FontSize(a.tabFontSize()).SingleLine()
		ui.Spacer(c)
		return
	}
	// 活动标签换了就把它滚进可视区；同一标签不重复抢用户手动滚动的位置。
	key, reveal := a.activeTabReveal()
	// 滚动条平时不出现：滚动时才亮起，停手 2 秒后消失（预留的空档还在，
	// 标签位置不跳）。
	now := c.Now()
	// 拖动滑块不经过 InputScroll，靠滚动位置的变化续命：拖动途中滚动条
	// 不会到点消失，指针停住不拖了才开始计时。
	if a.tabs.TabScroll.X != a.tabs.TabScrollSeen {
		a.tabs.TabScrollSeen = a.tabs.TabScroll.X
		a.tabs.TabScrollUntil = now.Add(tabScrollbarLinger)
	}
	shown := now.Before(a.tabs.TabScrollUntil)
	a.tabs.TabScrollShown = shown
	if shown {
		// 到点排一帧，把已经过期的滚动条藏回去。
		c.After(a.tabs.TabScrollUntil.Sub(now))
	}
	// 隐藏只靠颜色，不关 ScrollbarAxes：关掉正在拖动的轴会让 mygo 立刻
	// 终止拖动，表现为「拖着拖着滚动条和拖动一起消失」。坐标轴常开，
	// 隐藏时画成全透明；颜色必须非零（零值 Color 会被当成「沿用主题」）。
	barStyle := ui.ScrollbarStyle{ThumbWidth: 2, TrackWidth: 6}
	if !shown {
		invisible := ui.RGBA(255, 255, 255, 0)
		barStyle.Thumb, barStyle.Hover, barStyle.Active, barStyle.Track = invisible, invisible, invisible, invisible
	}
	sc := ui.ScrollHorizontal(c).Grow(1).MinWidth(0).TrackScroll(&a.tabs.TabScroll).Label(locales.TabToolbarLabel()).
		Padding(tabScrollRoom/2, 0).
		KeepScrollbars(shown).ScrollbarAxes(true, false).
		ScrollbarStyle(barStyle)
	// 标签行只横向滚动：把竖向滚轮转成横向滚动，省得必须按 Shift；
	// 横向滚轮/触控板交给容器自己平滑处理。滚到两端时不吃事件，交还给外层。
	sc.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind != ui.InputScroll {
			return false
		}
		// 任何滚动都让细滚动条现身；建帧时按这个截止时间排一帧把它藏回去。
		a.tabs.TabScrollUntil = now.Add(tabScrollbarLinger)
		if ev.DX != 0 || ev.DY == 0 {
			return false
		}
		x := a.tabs.TabScroll.X + ev.DY
		if x < 0 {
			x = 0
		}
		if x > a.tabs.TabScroll.MaxX {
			x = a.tabs.TabScroll.MaxX
		}
		if x == a.tabs.TabScroll.X {
			return false
		}
		a.tabs.TabScroll.X = x
		return true
	})
	sc.Children(func() {
		first := true
		for _, rec := range open {
			btn := a.tab(c, rec, counts[rec.ConnectionID] > 1, first)
			if reveal && key == "c:"+rec.ID {
				btn.ScrollIntoView()
			}
			first = false
		}
		// 表视图与键查看器是临时标签，排在控制台之后。
		for _, id := range a.tabs.TempOrder {
			switch t := a.tabs.TempTabs[id].(type) {
			case *viewerTab:
				btn := a.viewerTabButton(c, t, first)
				if reveal && key == "v:"+t.id {
					btn.ScrollIntoView()
				}
				first = false
			case *keyTab:
				btn := a.keyTabButton(c, t, first)
				if reveal && key == "k:"+t.id {
					btn.ScrollIntoView()
				}
				first = false
			case *dbTab:
				btn := a.dbTabButton(c, t, first)
				if reveal && key == "d:"+t.id {
					btn.ScrollIntoView()
				}
				first = false
			case *monitorTab:
				btn := a.monitorTabButton(c, t, first)
				if reveal && key == "m:"+t.tempID() {
					btn.ScrollIntoView()
				}
				first = false
			}
		}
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
	case a.activeMonitorTab() != nil:
		key = "m:" + activeTemp
	case a.activeViewerTab() != nil:
		key = "v:" + activeTemp
	case a.activeKeyTab() != nil:
		key = "k:" + activeTemp
	case a.activeDBTab() != nil:
		key = "d:" + activeTemp
	case activeConsole != "":
		key = "c:" + activeConsole
	}
	reveal := key != "" && key != a.tabs.ShownTab
	a.tabs.ShownTab = key
	return key, reveal
}

// viewerTabButton 渲染一个表/视图浏览标签（图标 + 对象名，关闭/刷新走右键菜单）。
func (a *root) viewerTabButton(c *ui.Context, t *viewerTab, first bool) ui.Element {
	th := c.Theme()
	size := a.tabFontSize()
	height := a.tabContentHeight(c)
	active := a.tabs.ActiveTemp == t.id
	btn := ui.ButtonBase(c).Label(t.obj.Name).Gap(5).Height(height).Padding(2, 9)
	if !first {
		btn.BorderWidth(0, 0, 0, 1).BorderColor(th.Border)
	}
	if active {
		btn.Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 2}, th.Accent, 0)
		})
	} else if btn.Hovered() {
		btn.Background(th.SurfaceHover)
	}
	label := t.obj.Name
	btn.Children(func() {
		if icon := objectKindIcon(t.obj.Kind); icon != nil {
			ui.Icon(c, icon).FontSize(size).TextColor(th.TextMuted)
		}
		txt := ui.Text(c, t.obj.Name).FontSize(size).SingleLine()
		if active {
			txt.Bold()
		}
	})
	btn.Tooltip(locales.ViewerTabTooltip(a.connName(t.connID), label))
	if btn.Clicked() {
		a.deferActivateViewer(t.id)
	}
	a.viewerTabMenu(btn, t)
	return btn
}

// viewerTabMenu 是表/视图浏览标签的右键菜单（标签行与标签面板共用）。
func (a *root) viewerTabMenu(btn ui.Element, t *viewerTab) {
	btn.ContextMenu(func(menu *ui.Menu) {
		if menu.Item(locales.ViewerRefresh()).Chosen() {
			if es := a.edit.Sets[viewerRuntimeID(t.id)]; es != nil && es.Count() > 0 {
				a.toastError(locales.PageDirty())
			} else {
				a.viewerReload(t, nil)
			}
		}
		if menu.Item(locales.TabMenuClose()).Chosen() {
			a.closeViewerTab(t.id)
		}
	})
}

// monitorTabButton 渲染一个数据源监控标签。
func (a *root) monitorTabButton(c *ui.Context, t *monitorTab, first bool) ui.Element {
	th := c.Theme()
	size := a.tabFontSize()
	height := a.tabContentHeight(c)
	active := a.tabs.ActiveTemp == t.tempID()
	btn := ui.ButtonBase(c).Label(locales.MonitorTabTooltip(t.name)).Gap(5).Height(height).Padding(2, 9)
	if !first {
		btn.BorderWidth(0, 0, 0, 1).BorderColor(th.Border)
	}
	if active {
		btn.Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 2}, th.Accent, 0)
		})
	} else if btn.Hovered() {
		btn.Background(th.SurfaceHover)
	}
	btn.Children(func() {
		ui.Icon(c, iconActivity).FontSize(size).TextColor(th.TextMuted)
		title := ui.Text(c, locales.MonitorTabTitle()).FontSize(size).SingleLine()
		if active {
			title.Bold()
		}
		sub := max(float32(10), size-2)
		ui.Text(c, "/").FontSize(sub).TextColor(th.TextMuted)
		nameColor := th.TextMuted
		if active {
			nameColor = th.Text
		}
		ui.Text(c, t.name).FontSize(sub).TextColor(nameColor).SingleLine()
	})
	btn.Tooltip(locales.MonitorTabTooltip(t.name))
	if btn.Clicked() {
		a.deferActivateMonitor(t.connID)
	}
	btn.ContextMenu(func(menu *ui.Menu) {
		if menu.Item(locales.TabMenuClose()).Chosen() {
			a.closeMonitorTab(t.connID)
		}
	})
	return btn
}

// tabsRow 是标题栏下的控制台标签行（标签之间用竖线分隔）。最左侧是标签设置，
// 右侧留给当前数据源的新建控制台入口。超出可视区的标签靠横向滚动看，
// 不再放右箭头提示（它随滚动出现/消失会改变可用宽度，滚到右边时一跳一跳）。
func (a *root) tabsRow(c *ui.Context) {
	ui.Row(c).AlignItems(ui.Center).FillWidth().Padding(0, 8).Gap(2).Children(func() {
		a.tabSettingsButton(c)
		a.consoleTabs(c)
		a.tabNewConsoleButton(c)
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
func (a *root) tabSettingsButton(c *ui.Context) ui.Element {
	b := iconButtonPlain(c, iconSettings, locales.TabSettings(), c.Theme().TextMuted)
	b.Menu(func(m *ui.Menu) {
		pos := a.tabPosition()
		options := []struct{ pos, label string }{
			{app.TabPositionTop, locales.TabPositionTop()},
			{app.TabPositionLeft, locales.TabPositionLeft()},
			{app.TabPositionRight, locales.TabPositionRight()},
		}
		for _, opt := range options {
			if m.Item(opt.label).Radio(pos == opt.pos).Chosen() {
				a.setTabPosition(opt.pos)
			}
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
func (a *root) tickTabPanelWidth(c *ui.Context) {
	if !a.tabs.PanelWidthDirty {
		return
	}
	now := c.Now()
	if now.Before(a.tabs.PanelWidthSaveAt) {
		c.After(a.tabs.PanelWidthSaveAt.Sub(now))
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
func (a *root) tabsPanel(c *ui.Context, left bool) {
	t := c.Theme()
	collapsed := a.tabPanelCollapsed()
	width := a.settings.ConsolePrefs.TabPanelWidth
	if collapsed {
		width = tabPanelCollapsedWidth
	}
	panel := ui.Column(c).Direction(ui.LeftToRight).Width(width).FillHeight().
		Background(t.Surface).Padding(0, t.Space(1)).
		Gap(t.Space(0.5)).BorderColor(t.Border)
	if left {
		panel.BorderWidth(0, 1, 0, 0)
	} else {
		panel.BorderWidth(0, 0, 0, 1)
	}
	panel.Children(func() {
		if collapsed {
			ui.Row(c).FillWidth().Justify(ui.Center).Padding(t.Space(0.5), 0).Children(func() {
				a.tabPanelToggleButton(c, left)
			})
		} else {
			a.tabPanelHeader(c, left)
			if a.tabs.PanelSearch {
				ui.TextInput(c, &a.tabs.PanelFilter).Label(locales.TabPanelSearchPlaceholder()).
					FontSize(12).FillWidth().Radius(t.Space(1)).Padding(t.Space(0.5), t.Space(1)).
					AutoFocus()
			}
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			a.tabPanelTabs(c, collapsed)
		})
	})
}

// tabPanelHeader 是展开态面板顶部的一行控制图标。
func (a *root) tabPanelHeader(c *ui.Context, left bool) {
	t := c.Theme()
	ui.Row(c).FillWidth().Gap(1).AlignItems(ui.Center).Padding(t.Space(0.5), 0).Children(func() {
		a.tabNewConsoleButton(c)
		search := iconButtonPlain(c, iconSearch, locales.TabPanelSearch(), t.TextMuted)
		if a.tabs.PanelSearch {
			search.Background(t.SurfaceHover)
		}
		if search.Clicked() {
			a.tabs.PanelSearch = !a.tabs.PanelSearch
			if !a.tabs.PanelSearch {
				a.tabs.PanelFilter = ""
			}
		}
		a.tabSettingsButton(c)
		ui.Spacer(c)
		a.tabPanelToggleButton(c, left)
	})
}

// tabPanelToggleButton 是折叠/展开按钮：箭头指向内容一侧。
func (a *root) tabPanelToggleButton(c *ui.Context, left bool) {
	collapsed := a.tabPanelCollapsed()
	label := locales.TabPanelCollapse()
	icon := iconChevronLeft
	if left == collapsed {
		icon = iconChevronRight
	}
	if collapsed {
		label = locales.TabPanelExpand()
	}
	if iconButtonPlain(c, icon, label, c.Theme().TextMuted).Clicked() {
		a.setTabPanelCollapsed(!collapsed)
	}
}

// tabPanelTabs 渲染面板里的控制台行与表视图行，按搜索关键字过滤。
func (a *root) tabPanelTabs(c *ui.Context, collapsed bool) {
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
		row := a.tabPanelConsoleRow(c, rec, counts[rec.ConnectionID] > 1, collapsed)
		if reveal && key == "c:"+rec.ID {
			row.ScrollIntoView()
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
			row := a.tabPanelViewerRow(c, t, collapsed)
			if reveal && key == "v:"+t.id {
				row.ScrollIntoView()
			}
			shown++
		case *keyTab:
			label := displayKey(t.key) + " · " + a.connName(t.connID)
			if !tabMatchesFilter(filter, label) {
				continue
			}
			row := a.tabPanelKeyRow(c, t, collapsed)
			if reveal && key == "k:"+t.id {
				row.ScrollIntoView()
			}
			shown++
		case *dbTab:
			label := t.db + " · " + a.connName(t.connID)
			if !tabMatchesFilter(filter, label) {
				continue
			}
			row := a.tabPanelDBRow(c, t, collapsed)
			if reveal && key == "d:"+t.id {
				row.ScrollIntoView()
			}
			shown++
		case *monitorTab:
			label := locales.MonitorTabTitle() + " · " + t.name
			if !tabMatchesFilter(filter, label) {
				continue
			}
			row := a.tabPanelMonitorRow(c, t, collapsed)
			if reveal && key == "m:"+t.tempID() {
				row.ScrollIntoView()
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
	ui.Text(c, hint).FontSize(max(float32(10), a.tabFontSize()-2)).TextColor(c.Theme().TextMuted).
		SingleLine().Padding(0, 2).Tooltip(hint)
}

// tabMatchesFilter 判断标签文字是否命中面板搜索关键字（大小写不敏感）。
func tabMatchesFilter(filter, label string) bool {
	if filter == "" {
		return true
	}
	return strings.Contains(strings.ToLower(label), strings.ToLower(filter))
}

// tabPanelRowFrame 是面板行共用的底子：整行按钮、激活左侧 accent 条/浅底、悬停浮底。
func (a *root) tabPanelRowFrame(c *ui.Context, label string, collapsed, active bool) ui.Element {
	t := c.Theme()
	height := max(t.Space(7), a.tabFontSize()*1.6+6)
	row := ui.ButtonBase(c).Label(label).Tooltip(label).Height(height).FillWidth().AlignItems(ui.Center)
	if collapsed {
		row.Justify(ui.Center)
	} else {
		// ButtonBase 默认把内容居中；面板行要像列表一样左对齐。
		row.Justify(ui.Start).Gap(5).Padding(0, t.Space(1.5))
	}
	if active {
		row.Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: 2, H: r.H}, t.Accent, 0)
		})
		row.Background(t.Accent.Alpha(0.12))
	} else if row.Hovered() {
		row.Background(t.SurfaceHover)
	}
	return row
}

// tabPanelConsoleRow 渲染面板里的一个控制台行；折叠时只画数据源类型图标。
func (a *root) tabPanelConsoleRow(c *ui.Context, rec app.ConsoleRecord, showConsole, collapsed bool) ui.Element {
	t := c.Theme()
	src, kind, dirty, warn := a.consoleTabState(rec)
	label := a.consoleTabLabel(rec, showConsole)
	active := rec.ID == a.tabs.ActiveConsole && !a.tempActive()
	size := a.tabFontSize()
	row := a.tabPanelRowFrame(c, label, collapsed, active)
	row.Children(func() {
		if !collapsed {
			if warn {
				ui.Text(c, "⚠").FontSize(10).TextColor(t.Danger)
			}
			if dirty {
				ui.Text(c, "●").FontSize(10).TextColor(t.Accent)
			}
		}
		if icon := connKindIcon(kind); icon != nil {
			ui.Icon(c, icon).FontSize(15).TextColor(connKindColor(kind))
		}
		if collapsed {
			return
		}
		srcText := ui.Text(c, src).FontSize(size).SingleLine()
		if active {
			srcText.Bold()
		}
		if showConsole {
			sub := max(float32(10), size-2)
			ui.Text(c, "/").FontSize(sub).TextColor(t.TextMuted)
			col := t.TextMuted
			if active {
				col = t.Text
			}
			ui.Text(c, rec.Name).FontSize(sub).TextColor(col).SingleLine()
		}
	})
	if row.Clicked() {
		a.deferActivateConsole(rec.ID, "")
	}
	attachTabDrag(c, row, rec.ID)
	a.attachTabDrop(c, row, rec, true)
	a.consoleTabMenu(row, rec)
	return row
}

// tabPanelViewerRow 渲染面板里的表视图行。
func (a *root) tabPanelViewerRow(c *ui.Context, t *viewerTab, collapsed bool) ui.Element {
	th := c.Theme()
	active := a.tabs.ActiveTemp == t.id
	row := a.tabPanelRowFrame(c, t.obj.Name, collapsed, active)
	row.Tooltip(locales.ViewerTabTooltip(a.connName(t.connID), t.obj.Name))
	row.Children(func() {
		if icon := objectKindIcon(t.obj.Kind); icon != nil {
			ui.Icon(c, icon).FontSize(15).TextColor(th.TextMuted)
		}
		if collapsed {
			return
		}
		txt := ui.Text(c, t.obj.Name).FontSize(a.tabFontSize()).SingleLine()
		if active {
			txt.Bold()
		}
	})
	if row.Clicked() {
		a.deferActivateViewer(t.id)
	}
	a.viewerTabMenu(row, t)
	return row
}

// tabPanelMonitorRow 渲染面板里的监控标签行。
func (a *root) tabPanelMonitorRow(c *ui.Context, t *monitorTab, collapsed bool) ui.Element {
	th := c.Theme()
	active := a.tabs.ActiveTemp == t.tempID()
	label := locales.MonitorTabTitle() + " · " + t.name
	row := a.tabPanelRowFrame(c, label, collapsed, active)
	row.Tooltip(locales.MonitorTabTooltip(t.name))
	row.Children(func() {
		ui.Icon(c, iconActivity).FontSize(15).TextColor(th.TextMuted)
		if collapsed {
			return
		}
		title := ui.Text(c, locales.MonitorTabTitle()).FontSize(a.tabFontSize()).SingleLine()
		if active {
			title.Bold()
		}
		sub := max(float32(10), a.tabFontSize()-2)
		ui.Text(c, "/").FontSize(sub).TextColor(th.TextMuted)
		ui.Text(c, t.name).FontSize(sub).TextColor(th.TextMuted).SingleLine()
	})
	if row.Clicked() {
		a.deferActivateMonitor(t.connID)
	}
	row.ContextMenu(func(menu *ui.Menu) {
		if menu.Item(locales.TabMenuClose()).Chosen() {
			a.closeMonitorTab(t.connID)
		}
	})
	return row
}

// tabNewConsoleButton 在标签行最右侧新建控制台：用当前激活控制台所属的数据源。
// 没有激活控制台时按钮禁用。
func (a *root) tabNewConsoleButton(c *ui.Context) {
	var cur app.ConsoleRecord
	ok := false
	if a.store != nil {
		cur, ok = a.store.GetConsole(a.tabs.ActiveConsole)
	}
	b := iconButtonPlain(c, iconPlus, locales.TabNewConsole(), ui.Transparent)
	if !ok {
		b = b.Disabled(true)
	}
	if !b.Clicked() || !ok {
		return
	}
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
}

// tabScrollRoom 是标签行为横向滚动条留出的高度：上下各一半，滚动条落在
// 下半的空档里，不压住标签文字；整行高度与侧栏搜索框行保持一致。
const tabScrollRoom float32 = 6

// tabScrollbarLinger 是滚动条在最后一次滚动后继续显示的时间。
const tabScrollbarLinger = 2 * time.Second

// tabRowHeight 是控制台标签行的高度（含滚动条空档）；侧栏搜索框行按同一高度对齐。
func (a *root) tabRowHeight(c *ui.Context) float32 {
	t := c.Theme()
	return max(t.Space(6.5), a.tabFontSize()*1.7+4) + tabScrollRoom
}

// tabContentHeight 是标签按钮自身的高度：行高扣掉滚动条空档。
func (a *root) tabContentHeight(c *ui.Context) float32 {
	return a.tabRowHeight(c) - tabScrollRoom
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
		if menu.Item(locales.TabMenuReload()).Chosen() {
			a.requestReloadConsole(rec.ID)
		}
		if menu.Item(locales.TabMenuClose()).Chosen() {
			a.deferCloseConsole(rec.ID)
		}
		if menu.Item(locales.TabMenuCloseAll()).Chosen() {
			a.deferCloseAllConsoles()
		}
		if menu.Item(locales.TabMenuRename()).Chosen() {
			a.openModal("rename", rec.ID, rec.Name)
		}
		if menu.Item(locales.TabMenuDelete()).Chosen() {
			a.openModal("delete", rec.ID, rec.Name)
		}
	})
}

// tab 是一个控制台标签：数据源名在前，控制台名在后且字号更小；
// 当前工作区里这个数据源只打开一个控制台时，省略控制台名。
// first 为真时不画左侧分隔线（行里第一个标签）。
func (a *root) tab(c *ui.Context, rec app.ConsoleRecord, showConsole, first bool) ui.Element {
	t := c.Theme()
	src, kind, dirty, warn := a.consoleTabState(rec)
	label := a.consoleTabLabel(rec, showConsole)
	active := rec.ID == a.tabs.ActiveConsole && !a.tempActive()
	size := a.tabFontSize()
	height := a.tabContentHeight(c)
	// 简约标签：无边框无底色，标签之间一条竖分隔线（第一个没有）。
	// 激活标签用 2px accent 上边线；上边线画出来而不是边框，切换时尺寸与文字位置不动。
	btn := ui.ButtonBase(c).Label(label).Gap(5).Height(height).Padding(2, 9)
	if !first {
		btn.BorderWidth(0, 0, 0, 1).BorderColor(t.Border)
	}
	if active {
		btn.Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 2}, t.Accent, 0)
		})
	} else if btn.Hovered() {
		btn.Background(t.SurfaceHover)
	}
	btn.Children(func() {
		if warn {
			ui.Text(c, "⚠").FontSize(10).TextColor(t.Danger).
				Tooltip(locales.TabExtWarnTooltip())
		}
		if dirty {
			ui.Text(c, "●").FontSize(10).TextColor(t.Accent)
		}
		if icon := connKindIcon(kind); icon != nil {
			ui.Icon(c, icon).FontSize(size).TextColor(connKindColor(kind))
		}
		srcText := ui.Text(c, src).FontSize(size).SingleLine()
		if active {
			srcText.Bold()
		}
		if showConsole {
			sub := max(float32(10), size-2)
			ui.Text(c, "/").FontSize(sub).TextColor(t.TextMuted)
			col := t.TextMuted
			if active {
				col = t.Text
			}
			ui.Text(c, rec.Name).FontSize(sub).TextColor(col).SingleLine()
		}
	})
	if btn.Clicked() {
		a.deferActivateConsole(rec.ID, "")
	}
	attachTabDrag(c, btn, rec.ID)
	a.attachTabDrop(c, btn, rec, false)
	a.consoleTabMenu(btn, rec)
	return btn
}

// tabDrag 是标签拖拽的值：控制台 id。
type tabDrag struct{ id string }

// attachTabDrag 只在按住 Ctrl 时把标签接成拖拽源，避免普通点击误拖（与侧栏树一致）。
func attachTabDrag(c *ui.Context, btn ui.Element, id string) {
	held := c.Modifiers()&ui.Ctrl != 0
	if !held && !btn.Dragging() {
		return
	}
	btn.Drag(tabDrag{id: id})
	if held {
		btn.Cursor(ui.CursorGrab).Tooltip(locales.TabDragTooltip())
	}
	if btn.Dragging() {
		btn.Opacity(0.45)
	}
}

// tabDropSpot 根据指针在标签内的位置决定插到前面还是后面：横向标签看 X，
// 竖向面板看 Y。
func tabDropSpot(btn ui.Element, drag tabDrag, target app.ConsoleRecord, vertical bool) (dropSpot, bool) {
	if drag.id == target.ID {
		return dropNone, false
	}
	x, y, ok := btn.PointerPosition()
	if !ok {
		return dropNone, false
	}
	b := btn.Bounds()
	at, size := x, b.W
	if vertical {
		at, size = y, b.H
	}
	if at < size/2 {
		return dropBefore, true
	}
	return dropAfter, true
}

// attachTabDrop 把标签接成拖拽目标：在边缘画插入线。
func (a *root) attachTabDrop(c *ui.Context, btn ui.Element, target app.ConsoleRecord, vertical bool) {
	if drag, over := ui.DragOver[tabDrag](btn); over {
		if spot, ok := tabDropSpot(btn, drag, target, vertical); ok {
			styleTabDrop(btn, spot, vertical, c.Theme())
		}
	}
	if drag, ok := ui.Drop[tabDrag](btn); ok {
		if spot, ok := tabDropSpot(btn, drag, target, vertical); ok {
			a.applyTabDrop(drag, target, spot)
		}
	}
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
	if t := a.activeKeyTab(); t != nil {
		return "key:" + t.id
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
	a.saveStmtRuns(a.tabs.ActiveConsole)
	a.tabs.StmtRuns, a.tabs.ActiveStmt = nil, 0
	a.tabs.ActiveConsole = ""
	a.code.Clear()
	a.refreshStmtMarks()
	a.tabs.LastCaret = [2]int{}
}

// workspaceMenu 构建工作区切换菜单。
func (a *root) workspaceMenu(menu *ui.Menu) {
	m := a.consoleMgr()
	if m == nil {
		return
	}
	active, hasActive := m.ActiveWorkspace()
	for _, ws := range m.Workspaces() {
		if menu.Item(ws.Name).Checked(hasActive && ws.ID == active.ID).Chosen() {
			a.deferSwitchWorkspace(ws.ID)
		}
	}
	menu.Separator()
	if menu.Item(locales.WsMenuNew()).Chosen() {
		a.openModal("ws-new", "", "")
	}
	if menu.Item(locales.WsMenuRenameCurrent()).Disabled(!hasActive).Chosen() {
		a.openModal("ws-rename", active.ID, active.Name)
	}
	if menu.Item(locales.WsMenuDeleteCurrent()).Disabled(!hasActive).Chosen() {
		a.openModal("ws-delete", active.ID, active.Name)
	}
}

// openModal 打开标签/工作区相关弹窗。
func (a *root) openModal(kind, target, text string) {
	a.modal.Kind, a.modal.Target, a.modal.Text, a.modal.Err = kind, target, text, ""
}

// tabModal 渲染重命名/删除/工作区弹窗。
func (a *root) tabModal(c *ui.Context) {
	if a.modal.Kind == "" {
		return
	}
	m := a.consoleMgr()
	if m == nil {
		a.modal.Kind = ""
		return
	}
	open := true
	ui.Modal(c, &open, func() {
		switch a.modal.Kind {
		case "rename":
			ui.Text(c, locales.ModalRenameConsole()).Bold()
			ui.TextInput(c, &a.modal.Text).Placeholder(locales.ModalName()).AutoFocus()
			a.modalButtons(c, func() {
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
			ui.Text(c, locales.ModalDeleteConsole(a.modal.Text)).Bold()
			hint := locales.ModalDeleteConsoleHint()
			if rec, ok := a.store.GetConsole(a.modal.Target); ok && rec.External {
				hint = locales.ModalUnlinkConsoleHint()
			}
			ui.Text(c, hint).TextColor(c.Theme().TextMuted)
			a.modalButtons(c, func() {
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
			ui.Text(c, locales.ModalNewWorkspace()).Bold()
			ui.TextInput(c, &a.modal.Text).Placeholder(locales.ModalWorkspaceNamePlaceholder()).AutoFocus()
			a.modalButtons(c, func() {
				ws, err := m.CreateWorkspace(a.modal.Text)
				if err != nil {
					a.modal.Err = locales.ModalNewWorkspaceFailed(err.Error())
					return
				}
				a.modal.Kind = ""
				a.clearEditorConsole()
				_ = ws
			})
		case "ws-rename":
			ui.Text(c, locales.ModalRenameWorkspace()).Bold()
			ui.TextInput(c, &a.modal.Text).Placeholder(locales.ModalName()).AutoFocus()
			a.modalButtons(c, func() {
				if err := m.RenameWorkspace(a.modal.Target, a.modal.Text); err != nil {
					a.modal.Err = locales.ModalRenameFailed(err.Error())
					return
				}
				a.modal.Kind = ""
			})
		case "ws-delete":
			ui.Text(c, locales.ModalDeleteWorkspace(a.modal.Text)).Bold()
			ui.Text(c, locales.ModalDeleteWorkspaceHint()).TextColor(c.Theme().TextMuted)
			a.modalButtons(c, func() {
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
			ui.Text(c, a.modal.Err).TextColor(c.Theme().Danger)
		}
	})
	if !open {
		a.modal.Kind = ""
	}
}

// modalButtons 渲染「取消 / 保存」两个按钮，保存时执行 save。
func (a *root) modalButtons(c *ui.Context, save func()) {
	ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
		if ui.Button(c, locales.CommonCancel()).Clicked() {
			a.modal.Kind = ""
		}
		if ui.PrimaryButton(c, locales.CommonSave()).Clicked() {
			save()
		}
	})
}
