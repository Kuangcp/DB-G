package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/locales"
)

// passwordField 是带眼睛按钮的单行密码框：眼睛叠在输入框内部右侧，
// 点击在隐藏与明文之间切换。*show 为非零值时直接显示明文。
func passwordField(value *string, show *bool, radius float32, placeholder, label string) *ui.TextInputElement {
	c := ui.Current()
	t := c.Theme()
	padX := t.Space(2.5)
	var in *ui.TextInputElement
	ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		// TODO(mygo 1.0): .Padding(t.Space(1.5)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		in = ui.TextInput(ptrSignal(value))
		in.Placeholder(placeholder)
		in.Label(label)
		in.Style(s.Radius(radius), s.Width(s.Fill), s.Height(s.Fill), s.Padding(t.Space(1.5), padX+26, t.Space(1.5), padX))
		in.Password(!*show)
		icon, tip := iconEye, locales.ConnFormShowPassword()
		if *show {
			icon, tip = iconEyeOff, locales.ConnFormHidePassword()
		}
		// TODO(mygo 1.0): .AttachTo is not in 1.0: see docs/ui/migration.md
		eye := iconButtonPlain(icon, tip, s.Palette.TextMuted).Style(s.Right(6))
		// TODO(mygo 1.0): this handler changes *show, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		eye.OnClick(func() {
			*show = !*show
		})
	})
	return in
}
