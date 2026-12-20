package ui

import (
	"testing"

	"github.com/egoist/mygo/style"
	my "github.com/egoist/mygo/ui"
)

// TestWindowRim checks that a frameless window gets a one-pixel rim along
// every edge, in the theme's border color.
func TestWindowRim(t *testing.T) {
	a := newConsoleRoot(t)
	tt, th := newRootTesterTheme(t, a, 900, 600)
	tt.Frame()
	img := tt.Image()
	want := a.resolvedThemeFor(th, my.Preferences{}).Theme.Resolve(style.Palette.Border)
	edges := []struct {
		name string
		x, y int
	}{
		{"top", 450, 0},
		{"bottom", 450, 599},
		{"left", 0, 300},
		{"right", 899, 300},
	}
	for _, p := range edges {
		c := img.RGBAAt(p.x, p.y)
		if c.R != want.R || c.G != want.G || c.B != want.B || c.A != 255 {
			t.Errorf("%s edge = %v, want the border %v", p.name, c, want)
		}
	}
	if c := img.RGBAAt(450, 1); c.R == want.R && c.G == want.G && c.B == want.B {
		t.Errorf("the rim is wider than one pixel at the top: %v", c)
	}
}
