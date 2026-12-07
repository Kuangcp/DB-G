package ui

import (
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// historyPanel 渲染 SQL 历史面板：当前数据源最近 100 条，可插入光标或复制。
// 完整记录在面板标题显示的 <connectionID>.jsonl 里。
func (a *root) historyPanel() {
	if !a.modal.HistoryOpen {
		return
	}
	connID := a.activeConnID()
	commands := a.commandConsole()
	entries := []app.HistoryEntry(nil)
	path := ""
	if a.history != nil && connID != "" {
		entries = a.history.List(connID, 100)
		path = a.history.Path(connID)
	}
	// TODO(mygo 1.0): legacyModal takes a signal in 1.0, not a pointer: keep a.modal.HistoryOpen in a *ui.Signal and pass it
	// TODO(mygo 1.0): legacyModal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	legacyModal(&a.modal.HistoryOpen, func() {
		title := locales.HistoryTitle()
		if commands {
			title = locales.CmdHistoryTitle()
		}
		if connID != "" {
			if commands {
				title = locales.CmdHistoryTitleConn(a.activeConnName(), len(entries))
			} else {
				title = locales.HistoryTitleConn(a.activeConnName(), len(entries))
			}
		}
		ui.Text(title).Style(style.FontWeight(style.Bold), style.SingleLine(true))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if connID == "" {
			ui.Text(locales.HistoryNoDatasource()).Style(style.TextColor(style.Palette.TextMuted))
		} else {
			ui.Text(path).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.SingleLine(true)).Tooltip(locales.HistoryFileTooltip())
			ui.Text(locales.HistoryPanelHint()).
				Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(entries) == 0 && connID != "" {
			empty := locales.HistoryEmpty()
			if commands {
				empty = locales.CmdHistoryEmpty()
			}
			ui.Text(empty).Style(style.TextColor(style.Palette.TextMuted))
		}
		ui.ScrollView().Style(style.Height(360)).Children(func() {
			for _, e := range entries {
				a.historyRow(e)
			}
		})
		ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
			// TODO(mygo 1.0): this handler changes a.modal.HistoryOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.PrimaryButton(locales.CommonClose()).OnClick(func() {
				a.modal.HistoryOpen = false
			})
		})
	})
}

func (a *root) historyRow(e app.HistoryEntry) {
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
	ui.Row().Style(style.Gap(8), style.PaddingEnd(8)).Children(func() {
		ui.Text(status).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		ui.Text(when).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		if e.ConnName != "" {
			ui.Text(e.ConnName).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		}
		ui.Textf("%dms", e.DurMS).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		ui.Text(summary).Style(style.FontSize(12), style.SingleLine(true), style.Grow(1))
		// TODO(mygo 1.0): this handler changes a.modal.HistoryOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		iconButtonPlain(iconInsert, locales.HistoryInsertAtCursor(), style.Transparent).OnClick(func() {
			a.code.Insert(e.SQL)
			a.modal.HistoryOpen = false
		})
		copyLabel := locales.HistoryCopySQL()
		if a.commandConsole() {
			copyLabel = locales.HistoryCopyCommand()
		}
		iconButtonPlain(iconCopy, copyLabel, style.Transparent).OnClick(func() {
			c.WriteClipboard(e.SQL)
		})
	})
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
