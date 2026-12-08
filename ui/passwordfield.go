package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/locales"
)

// passwordField 是带眼睛按钮的单行密码框：眼睛叠在输入框内部右侧，
// 点击在隐藏与明文之间切换。*show 为非零值时直接显示明文；
// onToggle 在切换后调用，用来让所在表单按新的 *show 重建。
func passwordField(value *string, show *bool, radius float32, placeholder, label string, onToggle func()) *ui.TextInputElement {
	return passwordSignalField(ptrSignal(value), show, radius, placeholder, label, onToggle)
}

// passwordSignalField 是 passwordField 的信号版：字段已是信号时不再套桥接。
func passwordSignalField(value *ui.Signal[string], show *bool, radius float32, placeholder, label string, onToggle func()) *ui.TextInputElement {
	c := ui.Current()
	t := themeOf(c)
	padX := t.Space(2.5)
	var in *ui.TextInputElement
	ui.Box().Style(s.Grow(1), s.Height(s.Fill)).Children(func() {
		in = ui.TextInput(value)
		in.Placeholder(placeholder)
		in.Label(label)
		in.Style(s.Radius(radius), s.Width(s.Fill), s.Height(s.Fill), s.Padding(t.Space(1.5), padX+26, t.Space(1.5), padX))
		in.Password(!*show)
		icon, tip := iconEye, locales.ConnFormShowPassword()
		if *show {
			icon, tip = iconEyeOff, locales.ConnFormHidePassword()
		}
		eye := iconButtonPlain(icon, tip, s.Palette.TextMuted).Style(
			s.Position(s.Absolute), s.Right(0), s.Top(0), s.Bottom(0), s.Width(26), s.Radius(radius),
			s.Justify(s.Center), s.Align(s.Center))
		eye.OnClick(func() {
			*show = !*show
			if onToggle != nil {
				onToggle()
			}
		})
	})
	return in
}
