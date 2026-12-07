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
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if hint := keymapHint(a); hint != "" {
		// 录制框：拿焦点接住任意键（HandleInput 收到的是控制键与特殊键，
		// 普通字母由它下面的输入路径来，这里只处理按键）。
		ui.Text(hint).Style(s.FontSize(12), s.TextColor(s.Palette.Accent), s.SingleLine(true))
		// Focus（不是 AutoFocus）：录制期间每帧都把焦点钉在框上，
		// 这样按什么键都先到这里，不会被下面的按钮抢走。
		// TODO(mygo 1.0): HandleInput is gone: use OnPointer, OnPointerMove, OnKey, OnScroll and OnTouch
		// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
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
			a.bumpSettings()
			return true
		})
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if n, ok := a.settingsNoticeOf("keymap"); ok {
		ui.Text(n.text).Style(s.FontSize(12), s.TextColor(s.Palette.Danger), s.SingleLine(true))
	}
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	for _, act := range keyActions {
		recording := a.settings.CaptureAction == act.ID
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			label := ui.Text(act.Label()).Style(s.FontSize(12), s.SingleLine(true))
			if recording {
				// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
				label.Style(s.TextColor(s.Palette.Accent))
			}
			ui.Spacer()
			keyText := a.chordText(act.ID)
			col := s.Palette.TextMuted
			if recording {
				keyText, col = locales.KeymapPressNew(), s.Palette.Accent
			}
			ui.Text(keyText).Style(s.FontSize(12), s.TextColor(col), s.SingleLine(true))
			// TODO(mygo 1.0): this handler changes a.settings.CaptureAction, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.KeymapRecord()).Style(s.Radius(cr)).Disabled(recording).OnClick(func() {
				a.settings.CaptureAction = act.ID
				a.bumpSettings()
			})
			ui.Button(locales.KeymapReset()).Style(s.Radius(cr)).Disabled(chordsEqual(a.settings.Chords[act.ID], act.Def)).OnClick(func() {
				a.resetChords(act.ID)
				a.bumpSettings()
			})
		})
	}
	ui.Text(locales.KeymapMouseTitle()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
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
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.settings.CaptureAction != "" {
			ui.Button(locales.KeymapCancelRecord()).Style(s.Radius(cr)).OnClick(func() {
				a.settings.CaptureAction = ""
				a.bumpSettings()
			})
		}
	})
}
