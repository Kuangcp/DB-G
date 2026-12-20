package ui

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// windowRim paints a 1px outline around a frameless window. The window is
// transparent on Linux so that mygo can cut its corners to the theme radius;
// the compositor draws no frame of its own around it, and two overlapping
// windows of the same theme otherwise blend into one another.
//
// The radius is read while painting rather than while building: mygo drops
// the rounded corners as the window maximizes or goes full screen without
// rebuilding the view.
func (a *root) windowRim() {
	ui.Box().
		Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0), style.Bottom(0)).
		IgnoreInput(true).
		AccessHidden(true).
		Draw(func(p *ui.Painter, r ui.Rect) {
			radius := themeOf(ui.Current()).Radius
			if win := mygo.CurrentWindow(); win != nil {
				if win.IsMaximized() || win.IsFullScreen() {
					radius = 0
				} else if cr := float32(win.CornerRadius()); cr > 0 {
					radius = cr
				}
			}
			p.Border(r, style.Palette.Border, 1, radius)
		})
}
