package ui

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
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
	// 上边线与激活颜色都不改尺寸和字重，切换时尺寸与文字位置不动；激活变化会由
	// 标题/颜色绑定带回一次重绘。
	btn.Draw(func(p *ui.Painter, r ui.Rect) {
		if active.Peek() {
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 2}, t.Accent, 0)
		}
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
			ui.Text(title).Style(s.FontSize(size), s.SingleLine(true), s.TextColor(titleCol))
			ui.Show(showSub, func() {
				small := max(float32(10), size-2)
				ui.Text("/").Style(s.FontSize(small), s.TextColor(s.Palette.TextMuted))
				ui.Text(sub).Style(s.FontSize(small), s.SingleLine(true), s.TextColor(subCol))
			})
		case tabViewer:
			if icon := objectKindIcon(item.ObjectKind); icon != nil {
				ui.Icon(icon).Style(s.FontSize(size), s.TextColor(s.Palette.TextMuted))
			}
			ui.Text(title).Style(s.FontSize(size), s.SingleLine(true), s.TextColor(titleCol))
		case tabDB:
			ui.Icon(iconDatabase).Style(s.FontSize(size), s.TextColor(s.Palette.TextMuted))
			ui.Text(title).Style(s.FontSize(size), s.SingleLine(true), s.TextColor(titleCol))
		case tabResource:
			if kind := a.connKindOf(connID); true {
				if icon := connKindIcon(kind); icon != nil {
					ui.Icon(icon).Style(s.FontSize(size), s.TextColor(connKindColor(kind)))
				}
			}
			ui.Text(title).Style(s.FontSize(size), s.SingleLine(true), s.TextColor(titleCol))
		case tabMonitor:
			ui.Icon(iconActivity).Style(s.FontSize(size), s.TextColor(s.Palette.TextMuted))
			ui.Text(title).Style(s.FontSize(size), s.SingleLine(true), s.TextColor(titleCol))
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
			ui.Text(title).Style(s.FontSize(size), s.SingleLine(true), s.TextColor(titleCol))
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
