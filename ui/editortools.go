package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/locales"
)

// editorToolButtons 是查找/格式化两个图标，放在顶栏下第二行的最右侧。
// 命令式控制台只保留查找（及其命令历史）：SQL 格式化不适用。
// 内联 AI 补全入口暂时下线，等交互重新设计后再恢复。
func (a *root) editorToolButtons(commands bool) {
	ui.Row().Style(s.Gap(2), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		iconButtonPlain(iconSearch, locales.TopFind(), s.Palette.TextMuted).OnClick(func() {
			a.code.Find()
		})
		if commands {
			prefs := &a.settings.ConsolePrefs
			color := s.Palette.TextMuted
			if prefs.CmdHistoryOpen {
				color = s.Palette.Accent
			}
			iconButtonPlain(iconHistory, locales.CmdHistoryOpen(), color).OnClick(func() {
				prefs.CmdHistoryOpen = !prefs.CmdHistoryOpen
				a.saveCommandHistoryPrefs()
			})
			return
		}
		iconButtonPlain(iconFormat, locales.KeyFormat(), s.Palette.TextMuted).OnClick(func() {
			a.formatActive()
		})
	})
}
