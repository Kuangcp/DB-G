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
				textInput(a.tabs.PanelFilter).Label(locales.TabPanelSearchPlaceholder()).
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
		ui.Text(src).Style(s.FontSize(size), s.SingleLine(true))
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
		ui.Text(t.obj.Name).Style(s.FontSize(a.tabFontSize()), s.SingleLine(true))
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
		ui.Text(locales.MonitorTabTitle()).Style(s.FontSize(a.tabFontSize()), s.SingleLine(true))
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
		ui.Text(label).Style(s.FontSize(a.tabFontSize()), s.SingleLine(true))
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
