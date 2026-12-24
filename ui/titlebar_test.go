package ui

import (
	"bytes"
	"image"
	"image/png"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
)

func TestTopBarRendersActionsWithoutAppName(t *testing.T) {
	a := newTestRoot()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	a.SetAppIconPNG(buf.Bytes())
	tt := newTester(t, func() {
		a.applyTheme()
		a.topBar()
	}, 800, 80)
	tt.Frame()
	if tt.HasText(app.DisplayName) {
		t.Fatalf("top bar must not show app name: %v", tt.Texts())
	}
	if tt.HasText("SQL 工作台") {
		t.Fatalf("top bar must not show subtitle: %v", tt.Texts())
	}
	for _, label := range []string{"打开 SQL 文件", "历史", "AI 助手", "设置"} {
		if _, ok := tt.Find(label); !ok {
			t.Fatalf("title bar action %q missing: %v", label, tt.Texts())
		}
	}
	open, _ := tt.Find("打开 SQL 文件")
	settings, _ := tt.Find("设置")
	if open.X >= settings.X {
		t.Fatalf("title bar actions out of order: open=%v settings=%v", open, settings)
	}
}

type fakeTitleWindow struct{ maximized bool }

func (w *fakeTitleWindow) Minimize()         {}
func (w *fakeTitleWindow) IsMaximized() bool { return w.maximized }
func (w *fakeTitleWindow) ToggleMaximize()   { w.maximized = !w.maximized }
func (w *fakeTitleWindow) Close()            {}

func TestWindowButtonsMaximizeAndRestore(t *testing.T) {
	a := newTestRoot()
	for _, max := range []bool{false, true} {
		w := &fakeTitleWindow{maximized: max}
		tt := newTester(t, func() {
			a.applyTheme()
			windowButtons(w)
		}, 300, 80)
		tt.Frame()
		want := "最大化"
		if max {
			want = "还原"
		}
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("window button %q missing: %v", want, tt.Texts())
		}
	}
}

// 窗口控制是三颗彩色圆点：关掉悬停时只看到颜色，指针落下后圆点中央浮出图标。
func TestWindowButtonsTrafficLights(t *testing.T) {
	a := newTestRoot()
	w := &fakeTitleWindow{}
	tt := newTester(t, func() {
		a.applyTheme()
		windowButtons(w)
	}, 300, 80)
	tt.Frame()
	buttons := map[string]s.Color{
		"最小化":  windowDotMinimize,
		"最大化":  windowDotMaximize,
		"关闭窗口": windowDotClose,
	}
	for label, dot := range buttons {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("window button %q missing: %v", label, tt.Texts())
		}
		if r.W < windowDotSize || r.H < windowDotSize {
			t.Fatalf("%s hit area %v smaller than its dot %v", label, r, windowDotSize)
		}
		if !rectHasColor(tt.Image(), r, dot) {
			t.Fatalf("%s should be the traffic light %v", label, dot)
		}
	}
	// 悬停哪一颗，哪一颗才放大并浮出图标；另外两颗保持原样。
	minimize, _ := tt.Find("最小化")
	idle := colorWidth(tt.Image(), minimize, windowDotMinimize)
	tt.Move(minimize.X+minimize.W/2, minimize.Y+minimize.H/2)
	tt.Advance(300 * time.Millisecond)
	img := tt.Image()
	if !rectHasColor(img, minimize, windowInkMinimize) {
		t.Fatal("hovered dot should show its glyph")
	}
	// 图标必须落在圆点中央，不能缩在左上角。
	if cx, cy, ok := inkCenter(img, minimize, windowInkMinimize); !ok {
		t.Fatal("glyph pixels missing")
	} else if math.Abs(float64(cx-(minimize.X+minimize.W/2))) > 1.5 || math.Abs(float64(cy-(minimize.Y+minimize.H/2))) > 1.5 {
		t.Fatalf("glyph off center: at (%.1f,%.1f), box %v", cx, cy, minimize)
	}
	if w := colorWidth(img, minimize, windowDotMinimize); w <= idle {
		t.Fatalf("hovered dot should grow: %d -> %d", idle, w)
	}
	for label, ink := range map[string]s.Color{
		"最大化":  windowInkMaximize,
		"关闭窗口": windowInkClose,
	} {
		r, _ := tt.Find(label)
		if rectHasColor(img, r, ink) {
			t.Fatalf("%s should keep its glyph hidden", label)
		}
	}
}

// inkCenter 返回矩形里指定颜色像素的几何中心。
func inkCenter(img *image.RGBA, r ui.Rect, want s.Color) (float32, float32, bool) {
	minX, minY, maxX, maxY := 1<<30, 1<<30, -1, -1
	for y := max(0, int(r.Y)); y < int(r.Y+r.H) && y < img.Bounds().Dy(); y++ {
		for x := max(0, int(r.X)); x < int(r.X+r.W) && x < img.Bounds().Dx(); x++ {
			c := img.RGBAAt(x, y)
			if c.R != want.R || c.G != want.G || c.B != want.B {
				continue
			}
			minX, minY = min(minX, x), min(minY, y)
			maxX, maxY = max(maxX, x), max(maxY, y)
		}
	}
	if maxX < 0 {
		return 0, 0, false
	}
	return float32(minX+maxX) / 2, float32(minY+maxY) / 2, true
}

// colorWidth 返回矩形里指定颜色的横向跨度，用来量圆点直径。
func colorWidth(img *image.RGBA, r ui.Rect, want s.Color) int {
	minX, maxX := -1, -1
	for y := int(r.Y); y < int(r.Y+r.H) && y < img.Bounds().Dy(); y++ {
		for x := int(r.X); x < int(r.X+r.W) && x < img.Bounds().Dx(); x++ {
			c := img.RGBAAt(x, y)
			if c.R != want.R || c.G != want.G || c.B != want.B {
				continue
			}
			if minX < 0 || x < minX {
				minX = x
			}
			if x > maxX {
				maxX = x
			}
		}
	}
	return maxX - minX + 1
}

// 最大化/还原只能画同一个矩形：以前还原的“两个窗口”图形会叠出重影。
func TestMaximizeGlyphStaysOneRectangle(t *testing.T) {
	a := newTestRoot()
	var shots []map[[2]int]bool
	for _, max := range []bool{false, true} {
		w := &fakeTitleWindow{maximized: max}
		tt := newTester(t, func() {
			a.applyTheme()
			windowButtons(w)
		}, 300, 80)
		tt.Frame()
		label := "最大化"
		if max {
			label = "还原"
		}
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("%q button missing", label)
		}
		tt.Move(r.X+r.W/2, r.Y+r.H/2)
		tt.Advance(300 * time.Millisecond)
		img := tt.Image()
		ink := map[[2]int]bool{}
		for y := int(r.Y); y < int(r.Y+r.H); y++ {
			for x := int(r.X); x < int(r.X+r.W); x++ {
				c := img.RGBAAt(x, y)
				if c.R == windowInkMaximize.R && c.G == windowInkMaximize.G && c.B == windowInkMaximize.B {
					ink[[2]int{x - int(r.X), y - int(r.Y)}] = true
				}
			}
		}
		if len(ink) == 0 {
			t.Fatalf("maximized=%v: glyph pixels missing", max)
		}
		shots = append(shots, ink)
	}
	if len(shots[0]) != len(shots[1]) {
		t.Fatalf("glyph changed when maximized: %d vs %d pixels", len(shots[0]), len(shots[1]))
	}
	for p := range shots[0] {
		if !shots[1][p] {
			t.Fatalf("glyph differs when maximized at %v", p)
		}
	}
}
