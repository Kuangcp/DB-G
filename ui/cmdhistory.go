package ui

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// commandHistoryPanel 是命令控制台右侧的历史面板：当前数据源最近 100 条命令，
// 点击图标插入光标或复制。完整记录仍在 history/<connectionID>.jsonl。
func (a *root) commandHistoryPanel() {
	ui.Dynamic(func() {
		a.cmdHistoryFilterSig.Get()
		a.tabsVersion.Get()
		a.commandHistoryPanelNow()
	})
}

func (a *root) commandHistoryPanelNow() {
	connID := a.activeConnID()
	if a.cmdHistoryStale || a.cmdHistoryConn != connID {
		a.cmdHistoryConn = connID
		a.cmdHistoryEntries = nil
		if a.history != nil && connID != "" {
			a.cmdHistoryEntries = a.history.List(connID, 100)
		}
		a.cmdHistoryStale = false
	}
	entries := a.cmdHistoryEntries
	filter := strings.ToLower(strings.TrimSpace(a.cmdHistoryFilterSig.Peek()))
	shown := make([]app.HistoryEntry, 0, len(entries))
	for _, e := range entries {
		if filter != "" && !strings.Contains(strings.ToLower(e.SQL), filter) {
			continue
		}
		shown = append(shown, e)
	}

	ui.Column().Style(s.Height(s.Fill), s.Gap(6), s.Padding(6, 8)).Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Icon(iconHistory).Style(s.FontSize(15), s.TextColor(s.Palette.TextMuted))
			ui.Text(locales.CmdHistoryTitle()).Style(s.FontWeight(s.Bold), s.SingleLine(true))
			ui.Textf("%d", len(shown)).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
			ui.Spacer()
			// TODO(mygo 1.0): this handler changes a.settings.ConsolePrefs.CmdHistoryOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			iconButtonPlain(iconClose, locales.CommonClose(), s.Palette.TextMuted).OnClick(func() {
				a.settings.ConsolePrefs.CmdHistoryOpen = false
				a.saveCommandHistoryPrefs()
			})
		})
		ui.TextInput(a.cmdHistoryFilterSig).Placeholder(locales.CmdHistoryFilter()).Style(s.Width(s.Fill))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if connID == "" {
			ui.Text(locales.HistoryNoDatasource()).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
			return
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(shown) == 0 {
			ui.Text(locales.CmdHistoryEmpty()).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
			return
		}
		ui.ScrollView().Style(s.Grow(1)).Children(func() {
			for _, e := range shown {
				a.commandHistoryRow(e)
			}
		})
	})
}

func (a *root) commandHistoryRow(e app.HistoryEntry) {
	c := ui.Current()
	status := "✓"
	if !e.OK {
		status = "✗"
	}
	when := time.UnixMilli(e.Time).Format("01-02 15:04:05")
	summary := firstLine(e.SQL)
	if r := []rune(summary); len(r) > 80 {
		summary = string(r[:80]) + "…"
	}
	ui.Row().Style(s.Gap(6), s.PaddingEnd(4)).Children(func() {
		ui.Text(status).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		ui.Text(when).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
		text := ui.Text(summary).Style(s.Font("monospace"), s.FontSize(11), s.SingleLine(true), s.Grow(1))
		if e.SQL != "" {
			text.Tooltip(e.SQL)
			text.OnClick(func() {
				a.runHistoryCommand(e.SQL)
			})
		}
		iconButtonPlain(iconPlay, locales.CmdHistoryRun(), s.Transparent).OnClick(func() {
			a.runHistoryCommand(e.SQL)
		})
		iconButtonPlain(iconInsert, locales.HistoryInsertAtCursor(), s.Transparent).OnClick(func() {
			a.code.Insert(e.SQL)
		})
		iconButtonPlain(iconCopy, locales.HistoryCopyCommand(), s.Transparent).OnClick(func() {
			c.WriteClipboard(e.SQL)
		})
	})
}

const cmdHistoryWidthSaveDelay = 400 * time.Millisecond

// rememberCmdHistoryWidth 在拖动分隔线后延迟落盘，避免每帧写 console.json。
func (a *root) rememberCmdHistoryWidth(now time.Time) {
	a.cmdHistoryWidthDirty = true
	a.cmdHistoryWidthSaveAt = now.Add(cmdHistoryWidthSaveDelay)
}

func (a *root) tickCmdHistoryWidth() {
	a.tickCmdHistoryWidthAt(ui.Current())
}

func (a *root) tickCmdHistoryWidthAt(c *ui.Context) {
	if !a.cmdHistoryWidthDirty {
		return
	}
	now := c.Now()
	if now.Before(a.cmdHistoryWidthSaveAt) {
		// TODO(mygo 1.0): c.After(d, func(){}) asked for a frame later; c.After(d, fn, func(){}) runs fn then (returning a cancel func): change state in fn
		c.After(a.cmdHistoryWidthSaveAt.Sub(now), func() { a.tickCmdHistoryWidthAt(c) })
		return
	}
	a.saveCommandHistoryPrefs()
}

// saveCommandHistoryPrefs 保存开关与宽度（console.json）。
func (a *root) saveCommandHistoryPrefs() {
	a.cmdHistoryWidthDirty = false
	a.cmdHistoryWidthSaveAt = time.Time{}
	a.setConsolePrefs(a.settings.ConsolePrefs)
}
