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

// 历史弹窗像新建连接弹窗一样定尺寸：内容随记录条数变化，窗口不能跟着一弹一弹。
const (
	historyPanelWidth  float32 = 1260 // 原 840 的 1.5 倍；小窗口按窗口宽度收缩
	historyPanelHeight float32 = 640
)

// historyPanel 渲染 SQL 历史面板：当前数据源最近 100 条，可插入光标或复制。
// 完整记录在面板标题显示的 <connectionID>.jsonl 里。
func (a *root) historyPanel() {
	open := a.modal.HistoryOpen
	if open == nil {
		return
	}
	c := ui.Current()
	ui.Dialog(open, func(panel ui.Element) {
		t := themeOf(c)
		sz := ui.Untrack(func() ui.Size { return c.Size().Get() })
		w := min(historyPanelWidth, sz.Width-t.Space(10))
		h := min(historyPanelHeight, sz.Height-t.Space(10))
		panel.Style(style.Width(w), style.MaxWidth(w), style.Height(h), style.MaxHeight(h))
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
		// 右上角留出关闭点的位置，长数据源名不会钻到圆点下面。
		ui.Text(title).Style(style.FontWeight(style.Bold), style.SingleLine(true), style.Width(style.Fill), style.PaddingEnd(t.Space(4)))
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
		ui.ScrollView().Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
			for _, e := range entries {
				a.historyRow(e)
			}
		})
		// 关闭点脱离内容列的 flex 流，绝对定位在面板右上角；和主窗口标题栏的
		// 红色关闭点同一外观与交互，不再在底部放一个「关闭」按钮。
		dialogCloseDot("history", locales.CommonClose(), func() {
			open.Set(false)
		}).Style(style.Position(style.Absolute), style.Top(t.Space(2)), style.Right(t.Space(2)))
	})
}

// historyStatusDot 是历史行的执行状态：和编辑器 gutter 的语句圆点同一套颜色
// （成功绿、失败红），不再用 ✓/✗ 文字。
func (a *root) historyStatusDot(ok bool) ui.Element {
	dot := ui.Text("●").Style(style.FontSize(10))
	if ok {
		return dot.Style(style.TextColor(a.stmtOKColor)).Label(locales.ResultStateSuccess())
	}
	return dot.Style(style.TextColor(a.stmtErrColor)).Label(locales.ResultStateFailed())
}

func (a *root) historyRow(e app.HistoryEntry) {
	c := ui.Current()
	commands := a.commandConsole()
	when := time.UnixMilli(e.Time).Format("01-02 15:04:05")
	summary := firstLine(e.SQL)
	if summary == "" && e.Source == "mcp" {
		summary = e.Tool
	}
	// 摘要不再按固定 80 字截断：交给 SingleLine 按行内实际宽度省略，
	// 弹窗变宽后能看到更多内容。
	ui.Row().Style(style.Gap(8), style.PaddingEnd(8)).Children(func() {
		a.historyStatusDot(e.OK)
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
		iconButtonPlain(iconInsert, locales.HistoryInsertBelowStatement(), style.Transparent).OnClick(func() {
			// 和对象树「插入预览 SQL」同一条路径：落在光标语句结束后的下一行，
			// 不从光标处切断已有语句；光标停在新语句末尾。SQL 末尾补分号，
			// 命令控制台（Redis）的分号是普通参数，原样插入。
			sql := e.SQL
			if !commands {
				sql = terminateSQL(sql)
			}
			a.insertSQLAtCaret(sql)
			if a.modal.HistoryOpen != nil {
				a.modal.HistoryOpen.Set(false)
			}
		})
		copyLabel := locales.HistoryCopySQL()
		if commands {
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
