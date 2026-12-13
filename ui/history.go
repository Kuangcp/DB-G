package ui

import (
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// openHistoryPanel 打开 SQL/命令历史面板。
func (a *root) openHistoryPanel() {
	if a.modal.HistoryOpen != nil {
		a.modal.HistoryOpen.Set(true)
	}
}

// historyPanel 渲染 SQL 历史面板：当前数据源最近 100 条，可插入光标或复制。
// 完整记录在面板标题显示的 <connectionID>.jsonl 里。
func (a *root) historyPanel() {
	open := a.modal.HistoryOpen
	if open == nil {
		return
	}
	ui.Dialog(open, func(panel ui.Element) {
		connID := a.activeConnID()
		commands := a.commandConsole()
		entries := []app.HistoryEntry(nil)
		path := ""
		if a.history != nil && connID != "" {
			entries = a.history.List(connID, 100)
			path = a.history.Path(connID)
		}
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
		if connID == "" {
			ui.Text(locales.HistoryNoDatasource()).Style(style.TextColor(style.Palette.TextMuted))
		} else {
			ui.Text(path).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.SingleLine(true)).Tooltip(locales.HistoryFileTooltip())
			ui.Text(locales.HistoryPanelHint()).
				Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		}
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
			ui.PrimaryButton(locales.CommonClose()).OnClick(func() {
				open.Set(false)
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
	if summary == "" && e.Source == "mcp" {
		summary = e.Tool
	}
	if r := []rune(summary); len(r) > 80 {
		summary = string(r[:80]) + "…"
	}
	ui.Row().Style(style.Gap(8), style.PaddingEnd(8)).Children(func() {
		ui.Text(status).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		ui.Text(when).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		switch e.Source {
		case "mcp":
			ui.Text(locales.HistoryMCP()).Style(style.FontSize(11), style.TextColor(style.Palette.Accent))
		case "ai":
			ui.Text(locales.HistoryAI()).Style(style.FontSize(11), style.TextColor(style.Palette.Accent))
		}
		if e.ConnName != "" {
			ui.Text(e.ConnName).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		}
		ui.Textf("%dms", e.DurMS).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		ui.Text(summary).Style(style.FontSize(12), style.SingleLine(true), style.Grow(1))
		iconButtonPlain(iconInsert, locales.HistoryInsertAtCursor(), style.Transparent).OnClick(func() {
			a.code.Insert(e.SQL)
			if a.modal.HistoryOpen != nil {
				a.modal.HistoryOpen.Set(false)
			}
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
