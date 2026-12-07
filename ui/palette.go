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
	a.modal.PaletteQuery = ""
	a.modal.PaletteOpen = true
}

// palette 渲染命令面板：搜索框 + 操作 / 控制台 / 控制台内 SQL 三段结果。
func (a *root) palette() {
	if !a.modal.PaletteOpen {
		return
	}

	q := strings.ToLower(strings.TrimSpace(a.modal.PaletteQuery))
	actions := a.paletteActions()
	if q != "" {
		actions = filterPalette(actions, q)
	}
	consoles := a.paletteConsoles()
	if q != "" {
		consoles = filterPalette(consoles, q)
	}
	sql := a.paletteSQL(q)
	var first *paletteItem
	for _, group := range [][]paletteItem{actions, consoles, sql} {
		if len(group) > 0 {
			it := group[0]
			first = &it
			break
		}
	}
	// TODO(mygo 1.0): legacyModal takes a signal in 1.0, not a pointer: keep a.modal.PaletteOpen in a *ui.Signal and pass it
	// TODO(mygo 1.0): legacyModal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	legacyModal(&a.modal.PaletteOpen, func() {
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.modal.PaletteQuery in a *ui.Signal and pass it
		in := ui.TextInput(ptrSignal(&a.modal.PaletteQuery)).
			Placeholder(locales.PaletteSearchPlaceholder()).
			Label(locales.PaletteOpen()).AutoFocus()
		ui.ScrollView().Style(s.Grow(1)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(actions) == 0 && len(consoles) == 0 && len(sql) == 0 {
				ui.Text(locales.PaletteEmpty()).Style(s.TextColor(s.Palette.TextMuted), s.FontSize(12))
				return
			}
			a.paletteSection(locales.PaletteSectionActions(), actions)
			a.paletteSection(locales.PaletteSectionConsoles(), consoles)
			a.paletteSection(locales.PaletteSectionSQL(), sql)
		})
		// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
		if legacySubmitted(in) && first != nil {
			item := *first
			a.modal.PaletteOpen = false
			if item.run != nil {
				item.run()
			}
		}
	}).Style(s.Width(paletteWidth), s.Height(paletteHeight))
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
		row := ui.ButtonBase().Label(item.label).Style(s.Justify(s.Start), s.Gap(8), s.Padding(t.Space(1.25), t.Space(2)), s.Radius(t.Space(1)))
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if legacyHovered(row) {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			row.Style(s.Background(s.Palette.SurfaceHover))
		}
		row.Children(func() {
			ui.Text(item.label).Style(s.FontSize(12.5), s.SingleLine(true))
			if item.hint != "" {
				ui.Text(item.hint).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Grow(1))
			}
		})
		// TODO(mygo 1.0): this handler changes a.modal.PaletteOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		row.OnClick(func() {
			a.modal.PaletteOpen = false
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
		{label: locales.TopHistory(), run: func() { a.modal.HistoryOpen = true }},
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
					a.deferActivateConsole(id, "")
					a.modal.PaletteJumpID = id
					a.modal.PaletteJumpSel = [2]int{selStart, selEnd}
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
