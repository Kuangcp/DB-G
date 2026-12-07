package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	// iconButton 是只显示图标的小按钮。官方写法：Button 不带文字，Label 给读屏命名，
	// Tooltip 说明含义，图标作为子元素（图标取祖先的文字颜色）。放在 ui.Toolbar 里时，
	// 它悬停前没有面孔，正好省空间。
)

func iconButton(icon *ui.SVG, label string, col s.Color) ui.Element {
	b := ui.Button("").Label(label).Tooltip(label)
	b.Children(func() { iconChild(icon, col) })
	return b
}

// iconButtonFlat 是不依赖 ui.Toolbar 上下文的工具条图标按钮：无底、悬停浮浅底、
// 按下加深，横向留工具条的手感，纵向半格（图标 16，按钮高 20）。
func iconButtonFlat(icon *ui.SVG, label string, col s.Color) ui.Element {
	c := ui.Current()
	t := c.Theme()
	// TODO(mygo 1.0): .Padding(t.Space(0.5)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	b := ui.ButtonBase().Label(label).Tooltip(label).
		Style(s.Padding(t.Space(0.5), t.Space(2.5)), s.Radius(t.Radius))
	b.Children(func() { iconChild(icon, col) })
	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	switch {
	case legacyPressed(b):
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Style(s.Background(s.Palette.SurfacePressed))
	case legacyHovered(b):
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Style(s.Background(s.Palette.SurfaceHover))
	}
	return b
}

// iconButtonPlain 是没有常驻面孔的小图标按钮，悬停时才浮出浅底：给标签的关闭
// 按钮这类不必一直占视觉重量的地方用。
func iconButtonPlain(icon *ui.SVG, label string, col s.Color) ui.Element {
	c := ui.Current()
	t := c.Theme()
	// TODO(mygo 1.0): .Padding(t.Space(0.5)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Radius(t.Space(1)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	b := ui.ButtonBase().Label(label).Tooltip(label).Style(s.Padding(t.Space(0.5)), s.Radius(t.Space(1)))
	b.Children(func() { iconChild(icon, col) })
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if legacyHovered(b) {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Style(s.Background(s.Palette.SurfaceHover))
	}
	return b
}

// iconChild 画按钮里的图标；col 全透明时跟随按钮的文字颜色。
func iconChild(icon *ui.SVG, col s.Color) {
	ic := ui.Icon(icon).Style(s.FontSize(16))
	if col.A > 0 {
		// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
		ic.Style(s.TextColor(col))
	}
}
