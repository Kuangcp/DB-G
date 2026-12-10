package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/locales"
)

// keymapSection 是设置窗口里的「快捷键」分区：每个动作一行，点「录制」后
// 按新的组合即可改绑（Esc 取消），也可以单项/全部恢复默认。
func (a *root) keymapSection() {
	cr := controlRadius()
	ui.Text(locales.KeymapTitle()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	if hint := keymapHint(a); hint != "" {
		// 录制框：拿焦点接住任意键（HandleInput 收到的是控制键与特殊键，
		// 普通字母由它下面的输入路径来，这里只处理按键）。
		ui.Text(hint).Style(s.FontSize(12), s.TextColor(s.Palette.Accent), s.SingleLine(true))
		// Focus（不是 AutoFocus）：录制期间每帧都把焦点钉在框上，
		// 这样按什么键都先到这里，不会被下面的按钮抢走。
		capture := ui.Box().Style(s.Width(s.Fill), s.Height(20)).Focusable().AutoFocus()
		capture.OnKey(func(ev ui.KeyEvent) bool {
			act := a.settings.CaptureAction
			if act == "" {
				return false
			}
			a.settings.CaptureAction = ""
			if ev.Key != ui.KeyEscape {
				a.setChords(act, []chord{{ev.Mods, ev.Key}})
			}
			a.settingsChanged()
			return true
		})
	}
	if n, ok := a.settingsNoticeOf("keymap"); ok {
		ui.Text(n.text).Style(s.FontSize(12), s.TextColor(s.Palette.Danger), s.SingleLine(true))
	}
	for _, act := range keyActions {
		recording := a.settings.CaptureAction == act.ID
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			label := ui.Text(act.Label()).Style(s.FontSize(12), s.SingleLine(true))
			if recording {
				label.Style(s.TextColor(s.Palette.Accent))
			}
			ui.Spacer()
			keyText := a.chordText(act.ID)
			col := s.Palette.TextMuted
			if recording {
				keyText, col = locales.KeymapPressNew(), s.Palette.Accent
			}
			ui.Text(keyText).Style(s.FontSize(12), s.TextColor(col), s.SingleLine(true))
			ui.Button(locales.KeymapRecord()).Style(s.Radius(cr)).Disabled(recording).OnClick(func() {
				a.settings.CaptureAction = act.ID
				a.settingsChanged()
			})
			ui.Button(locales.KeymapReset()).Style(s.Radius(cr)).Disabled(chordsEqual(a.settings.Chords[act.ID], act.Def)).OnClick(func() {
				a.resetChords(act.ID)
				a.settingsChanged()
			})
		})
	}
	ui.Text(locales.KeymapMouseTitle()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	for _, act := range mouseActions {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(act.Label()).Style(s.FontSize(12), s.SingleLine(true))
			ui.Spacer()
			ui.MenuButton(mouseGestureText(a.settings.MouseBindings[act.ID]), func(menu *ui.Menu) {
				for _, mods := range mouseGestureOptions() {
					menu.Item(mouseGestureText(mods)).
						Checked(a.settings.MouseBindings[act.ID] == mods).OnClick(func() {
						a.setMouseBinding(act.ID, mods)
					})
				}
			})
			ui.Button(locales.KeymapReset()).Style(s.Radius(cr)).
				Disabled(a.settings.MouseBindings[act.ID] == act.Def).OnClick(func() {
				a.resetMouseBinding(act.ID)
			})
		})
	}
	ui.Row().Style(s.Gap(8)).Children(func() {
		ui.Button(locales.KeymapResetAll()).Style(s.Radius(cr)).OnClick(func() {
			a.resetChords("")
			for _, act := range mouseActions {
				a.resetMouseBinding(act.ID)
			}
			a.settings.CaptureAction = ""
		})
		if a.settings.CaptureAction != "" {
			ui.Button(locales.KeymapCancelRecord()).Style(s.Radius(cr)).OnClick(func() {
				a.settings.CaptureAction = ""
				a.settingsChanged()
			})
		}
	})
}
