package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/locales"
)

// editorToolButtons 是查找/格式化/AI 补全三个图标，放在顶栏下第二行的最右侧。
// 命令式控制台只保留查找：SQL 格式化与 SQL 补全不适用。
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
			// TODO(mygo 1.0): this handler changes prefs.CmdHistoryOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			iconButtonPlain(iconHistory, locales.CmdHistoryOpen(), color).OnClick(func() {
				prefs.CmdHistoryOpen = !prefs.CmdHistoryOpen
				a.saveCommandHistoryPrefs()
			})
			return
		}
		iconButtonPlain(iconFormat, locales.KeyFormat(), s.Palette.TextMuted).OnClick(func() {
			a.formatActive()
		})
		iconButtonPlain(iconSparkles, locales.TopAIComplete(), s.Palette.TextMuted).OnClick(func() {
			a.requestAICompletion()
		})
	})
}
