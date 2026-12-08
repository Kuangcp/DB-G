package ui

import (
	"fmt"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/app"
	"db-g/locales"
)

const (
	paletteWidth  = 560
	paletteHeight = 440
	paletteMaxSQL = 30
)

// paletteItem 是命令面板里的一行：label 为主文案，hint 是右侧/下方的补充。
type paletteItem struct {
	label string
	hint  string
	run   func()
}

// openPalette 打开命令面板（标题栏搜索框或 Ctrl+P）。
func (a *root) openPalette() {
	if a.modal.PaletteQuery != nil {
		a.modal.PaletteQuery.Set("")
	}
	if a.modal.PaletteOpen != nil {
		a.modal.PaletteOpen.Set(true)
	}
}

// palette 渲染命令面板：搜索框 + 操作 / 控制台 / 控制台内 SQL 三段结果。
func (a *root) palette() {
	open, query := a.modal.PaletteOpen, a.modal.PaletteQuery
	if open == nil || query == nil {
		return
	}
	ui.Dialog(open, func(panel ui.Element) {
		panel.Style(s.Width(paletteWidth), s.Height(paletteHeight))
		in := ui.TextInput(query).
			Placeholder(locales.PaletteSearchPlaceholder())
		in.Label(locales.PaletteOpen()).AutoFocus()
		ui.ScrollView().Style(s.Grow(1)).Children(func() {
			ui.Dynamic(func() {
				actions, consoles, sql := a.paletteMatches(query.Get())
				if len(actions) == 0 && len(consoles) == 0 && len(sql) == 0 {
					ui.Text(locales.PaletteEmpty()).Style(s.TextColor(s.Palette.TextMuted), s.FontSize(12))
					return
				}
				a.paletteSection(locales.PaletteSectionActions(), actions)
				a.paletteSection(locales.PaletteSectionConsoles(), consoles)
				a.paletteSection(locales.PaletteSectionSQL(), sql)
			})
		})
		in.OnSubmit(func() {
			item, ok := a.paletteFirst(query.Get())
			if !ok {
				return
			}
			open.Set(false)
			if item.run != nil {
				item.run()
			}
		})
	})
}

// paletteMatches 按当前查询过滤三段结果；空查询只给操作与控制台。
func (a *root) paletteMatches(raw string) (actions, consoles, sql []paletteItem) {
	q := strings.ToLower(strings.TrimSpace(raw))
	actions = a.paletteActions()
	consoles = a.paletteConsoles()
	if q == "" {
		return actions, consoles, nil
	}
	return filterPalette(actions, q), filterPalette(consoles, q), a.paletteSQL(q)
}

// paletteFirst 返回三段里第一项，回车即执行。
func (a *root) paletteFirst(raw string) (paletteItem, bool) {
	actions, consoles, sql := a.paletteMatches(raw)
	for _, group := range [][]paletteItem{actions, consoles, sql} {
		if len(group) > 0 {
			return group[0], true
		}
	}
	return paletteItem{}, false
}

// paletteSection 渲染一段标题与它的行。
func (a *root) paletteSection(title string, items []paletteItem) {
	c := ui.Current()
	if len(items) == 0 {
		return
	}
	t := c.Theme()
	// TODO(mygo 1.0): .Padding(t.Space(1)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(title).Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted), s.Padding(t.Space(1), t.Space(2)))
	for _, item := range items {
		item := item
		// TODO(mygo 1.0): .Padding(t.Space(1.25)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Radius(t.Space(1)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		row := ui.ButtonBase().Label(item.label).Style(s.Justify(s.Start), s.Gap(8), s.Padding(t.Space(1.25), t.Space(2)), s.Radius(t.Space(1)),
			s.Hover(s.Background(s.Palette.SurfaceHover)))
		row.Children(func() {
			ui.Text(item.label).Style(s.FontSize(12.5), s.SingleLine(true))
			if item.hint != "" {
				ui.Text(item.hint).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Grow(1))
			}
		})
		row.OnClick(func() {
			if a.modal.PaletteOpen != nil {
				a.modal.PaletteOpen.Set(false)
			}
			if item.run != nil {
				item.run()
			}
		})
	}
}

// paletteActions 是可搜索的操作：窗口级快捷键动作 + 常用入口。
func (a *root) paletteActions() []paletteItem {
	var items []paletteItem
	for _, act := range keyActions {
		if act.ID == "commandPalette" || act.Cmd != myeditor.NoCommand {
			continue
		}
		id := act.ID
		items = append(items, paletteItem{
			label: act.Label(),
			hint:  formatChords(a.settings.Chords[id]),
			run:   func() { a.runKeyAction(id) },
		})
	}
	sidebarLabel := locales.SidebarHide()
	if a.sidebarHidden {
		sidebarLabel = locales.SidebarShow()
	}
	extras := []paletteItem{
		{label: locales.SidebarNewConn(), run: func() { a.openNewConnForm("") }},
		{label: locales.TopOpenSQLFile(), run: a.pickOpenSQLFiles},
		{label: locales.TopHistory(), run: a.openHistoryPanel},
		{label: locales.TopAIAssistant(), run: a.toggleAIChat},
		{label: locales.SidebarReloadTree(), run: a.reloadTree},
		{label: sidebarLabel, run: func() { a.sidebarHidden = !a.sidebarHidden }},
	}
	return append(items, extras...)
}

// paletteConsoles 是当前工作区打开的控制台，选中即切换。
func (a *root) paletteConsoles() []paletteItem {
	m := a.consoleMgr()
	if m == nil {
		return nil
	}
	var items []paletteItem
	for _, rec := range m.Open() {
		rec := rec
		items = append(items, paletteItem{
			label: a.consoleLabel(rec),
			run:   func() { a.deferActivateConsole(rec.ID, "") },
		})
	}
	// 表视图标签也进面板：搜到就能直接切过去。
	for _, id := range a.tabs.TempOrder {
		t := a.viewerByID(id)
		if t == nil {
			continue
		}
		name := t.obj.Name
		if t.schema != "" {
			name = t.schema + "." + t.obj.Name
		}
		label := name
		if n := a.connName(t.connID); n != "" {
			label = n + " / " + name
		}
		run := t.id
		items = append(items, paletteItem{
			label: label,
			run:   func() { a.deferActivateViewer(run) },
		})
	}
	for _, id := range a.tabs.TempOrder {
		t := a.monitorByID(id)
		if t == nil {
			continue
		}
		run := t.connID
		items = append(items, paletteItem{
			label: locales.MonitorTabTitle() + " · " + t.name,
			run:   func() { a.deferActivateMonitor(run) },
		})
	}
	return items
}

// paletteSQL 在打开的控制台正文里找匹配行；一行一项，点击切到那个控制台。
func (a *root) paletteSQL(q string) []paletteItem {
	if q == "" {
		return nil
	}
	m := a.consoleMgr()
	if m == nil {
		return nil
	}
	var items []paletteItem
	for _, rec := range m.Open() {
		text, ok := m.Text(rec.ID)
		if !ok {
			continue
		}
		label := a.consoleLabel(rec)
		id := rec.ID
		lines := strings.Split(text, "\n")
		lineOff := 0
		for i, line := range lines {
			at := strings.Index(strings.ToLower(line), q)
			if at < 0 {
				lineOff += utf8.RuneCountInString(line) + 1 // + 行尾换行
				continue
			}
			snippet := strings.TrimSpace(line)
			if r := []rune(snippet); len(r) > 80 {
				snippet = string(r[:80]) + "…"
			}
			// 跳转时的选区：命中处到查询末尾（rune 偏移）。
			selStart := lineOff + utf8.RuneCountInString(line[:at])
			selEnd := selStart + utf8.RuneCountInString(q)
			items = append(items, paletteItem{
				label: label,
				hint:  fmt.Sprintf("%d: %s", i+1, snippet),
				run: func() {
					a.modal.PaletteJumpID = id
					a.modal.PaletteJumpSel = [2]int{selStart, selEnd}
					a.deferActivateConsole(id, "")
					a.deferUI(a.applyPaletteJump)
				},
			})
			if len(items) >= paletteMaxSQL {
				return items
			}
			lineOff += utf8.RuneCountInString(line) + 1
		}
	}
	return items
}

// applyPaletteJump 在命令面板选中 SQL 命中后把光标/选区放到命中行并滚到可见。
func (a *root) applyPaletteJump() {
	if a.modal.PaletteJumpID == "" {
		return
	}
	id := a.modal.PaletteJumpID
	a.modal.PaletteJumpID = ""
	if a.tabs.ActiveConsole != id {
		return
	}
	a.code.SetSelection(a.modal.PaletteJumpSel[0], a.modal.PaletteJumpSel[1])
	a.code.state.ScrollTo(a.code.state.CursorPos().Line)
}

// consoleLabel 是面板/标签里控制台的展示名：「数据源 / 控制台」。
func (a *root) consoleLabel(rec app.ConsoleRecord) string {
	src := rec.ConnectionID
	if a.store != nil {
		if p, ok := a.store.Get(rec.ConnectionID); ok {
			src = p.Name
		}
	}
	return src + " / " + rec.Name
}

// filterPalette 按 label 过滤（已转小写的查询）。
func filterPalette(items []paletteItem, q string) []paletteItem {
	out := items[:0]
	for _, it := range items {
		if strings.Contains(strings.ToLower(it.label), q) {
			out = append(out, it)
		}
	}
	return out
}
