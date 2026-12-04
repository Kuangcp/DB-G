package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// commandHistoryPanel 是命令控制台右侧的历史面板：当前数据源最近 100 条命令，
// 点击图标插入光标或复制。完整记录仍在 history/<connectionID>.jsonl。
func (a *root) commandHistoryPanel(c *ui.Context) {
	th := c.Theme()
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
	filter := strings.ToLower(strings.TrimSpace(a.cmdHistoryFilter))
	shown := make([]app.HistoryEntry, 0, len(entries))
	for _, e := range entries {
		if filter != "" && !strings.Contains(strings.ToLower(e.SQL), filter) {
			continue
		}
		shown = append(shown, e)
	}

	ui.Column(c).FillHeight().Gap(6).Padding(6, 8).Children(func() {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, iconHistory).FontSize(15).TextColor(th.TextMuted)
			ui.Text(c, locales.CmdHistoryTitle()).Bold().SingleLine()
			ui.Text(c, fmt.Sprintf("%d", len(shown))).FontSize(11).TextColor(th.TextMuted)
			ui.Spacer(c)
			if iconButtonPlain(c, iconClose, locales.CommonClose(), th.TextMuted).Clicked() {
				a.settings.ConsolePrefs.CmdHistoryOpen = false
				a.saveCommandHistoryPrefs()
			}
		})
		ui.TextInput(c, &a.cmdHistoryFilter).Placeholder(locales.CmdHistoryFilter()).FillWidth()
		if connID == "" {
			ui.Text(c, locales.HistoryNoDatasource()).FontSize(11.5).TextColor(th.TextMuted)
			return
		}
		if len(shown) == 0 {
			ui.Text(c, locales.CmdHistoryEmpty()).FontSize(11.5).TextColor(th.TextMuted)
			return
		}
		ui.Scroll(c).Grow(1).Children(func() {
			for _, e := range shown {
				a.commandHistoryRow(c, e)
			}
		})
	})
}

func (a *root) commandHistoryRow(c *ui.Context, e app.HistoryEntry) {
	th := c.Theme()
	status := "✓"
	if !e.OK {
		status = "✗"
	}
	when := time.UnixMilli(e.Time).Format("01-02 15:04:05")
	summary := firstLine(e.SQL)
	if r := []rune(summary); len(r) > 80 {
		summary = string(r[:80]) + "…"
	}
	ui.Row(c).Gap(6).PaddingEnd(4).Children(func() {
		ui.Text(c, status).FontSize(11).TextColor(th.TextMuted)
		ui.Text(c, when).FontSize(10.5).TextColor(th.TextMuted)
		text := ui.Text(c, summary).Font("monospace").FontSize(11).SingleLine().Grow(1)
		if e.SQL != "" {
			text.Tooltip(e.SQL)
			if text.Clicked() {
				a.runHistoryCommand(e.SQL)
			}
		}
		if iconButtonPlain(c, iconPlay, locales.CmdHistoryRun(), ui.Transparent).Clicked() {
			a.runHistoryCommand(e.SQL)
		}
		if iconButtonPlain(c, iconInsert, locales.HistoryInsertAtCursor(), ui.Transparent).Clicked() {
			a.code.Insert(e.SQL)
		}
		if iconButtonPlain(c, iconCopy, locales.HistoryCopyCommand(), ui.Transparent).Clicked() {
			c.WriteClipboard(e.SQL)
		}
	})
}

const cmdHistoryWidthSaveDelay = 400 * time.Millisecond

// rememberCmdHistoryWidth 在拖动分隔线后延迟落盘，避免每帧写 console.json。
func (a *root) rememberCmdHistoryWidth(now time.Time) {
	a.cmdHistoryWidthDirty = true
	a.cmdHistoryWidthSaveAt = now.Add(cmdHistoryWidthSaveDelay)
}

func (a *root) tickCmdHistoryWidth(c *ui.Context) {
	if !a.cmdHistoryWidthDirty {
		return
	}
	now := c.Now()
	if now.Before(a.cmdHistoryWidthSaveAt) {
		c.After(a.cmdHistoryWidthSaveAt.Sub(now))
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
