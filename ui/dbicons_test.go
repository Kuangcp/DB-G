package ui

import (
	"image"
	"math"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestConnKindIcons(t *testing.T) {
	seen := map[style.Color]bool{}
	for _, m := range connKindMetas() {
		icon := connKindIcon(m.Kind)
		if icon == nil {
			t.Fatalf("icon missing for %q", m.Kind)
		}
		// ui.Icon 按字号定高、按 viewBox 比例定宽：viewBox 不是正方形，这一行图标就窄一截，
		// 侧栏/新建连接里图标后的文字跟着错位。
		if w, h := icon.Size(); w != h {
			t.Fatalf("%q icon viewBox must be square, got %vx%v", m.Kind, w, h)
		}
		col := connKindColor(m.Kind)
		if seen[col] {
			t.Fatalf("duplicate brand color for %q", m.Kind)
		}
		seen[col] = true
	}
	if connKindIcon("oracle") != nil {
		t.Fatal("unknown kind must have no icon")
	}
}

// 新增数据源的 SVG 路径必须真的画出图形（路径写坏时 icon 仍非 nil）。
func TestAliasKindIconsPaint(t *testing.T) {
	labels := map[string]string{
		"mariadb": "MariaDB", "tidb": "TiDB", "timescaledb": "TimescaleDB",
		"neon": "Neon", "supabase": "Supabase", "duckdb": "DuckDB",
	}
	for kind := range labels {
		col := connKindColor(kind)
		icon := connKindIcon(kind)
		tt := newTester(t, func() {
			ui.Column().Style(style.Width(96), style.Height(96), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
				ui.Icon(icon).Style(style.FontSize(64), style.TextColor(col))
			})
		}, 96, 96)
		tt.Frame()
		if !rectHasColor(tt.Image(), ui.Rect{X: 0, Y: 0, W: 96, H: 96}, col) {
			t.Fatalf("%s icon did not paint brand color", kind)
		}
	}
}

// 数据源图标在行内必须等宽，否则图标后的文字在不同类型之间左右跳。
func TestConnKindIconRowsAlign(t *testing.T) {
	metas := connKindMetas()
	tt := newTester(t, func() {
		ui.Column().Style(style.Width(400)).Children(func() {
			for _, m := range metas {
				sideNavRow(m.Label, connKindIcon(m.Kind), connKindColor(m.Kind), false)
			}
		})
	}, 400, 400)
	tt.Frame()
	first, ok := tt.Find(metas[0].Label)
	if !ok {
		t.Fatalf("label %q not found", metas[0].Label)
	}
	want := first.X
	for _, m := range metas[1:] {
		r, ok := tt.Find(m.Label)
		if !ok {
			t.Fatalf("label %q not found", m.Label)
		}
		if r.X != want {
			t.Fatalf("%q label x = %v, want %v (icon widths differ)", m.Label, r.X, want)
		}
	}
}

// rectHasColor 在矩形里找是否有指定颜色（用于确认品牌图标真的画出来了）。
func rectHasColor(img *image.RGBA, r ui.Rect, want style.Color) bool {
	x0, y0 := int(r.X), int(r.Y)
	x1, y1 := int(r.X+r.W), int(r.Y+r.H)
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x1 > img.Bounds().Dx() {
		x1 = img.Bounds().Dx()
	}
	if y1 > img.Bounds().Dy() {
		y1 = img.Bounds().Dy()
	}
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			if c.R == want.R && c.G == want.G && c.B == want.B {
				return true
			}
		}
	}
	return false
}

func rectHasColorNear(img *image.RGBA, r ui.Rect, want style.Color, tol int) bool {
	x0, y0 := max(int(r.X), 0), max(int(r.Y), 0)
	x1, y1 := min(int(r.X+r.W), img.Bounds().Dx()), min(int(r.Y+r.H), img.Bounds().Dy())
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			if math.Abs(float64(c.R)-float64(want.R)) <= float64(tol) && math.Abs(float64(c.G)-float64(want.G)) <= float64(tol) && math.Abs(float64(c.B)-float64(want.B)) <= float64(tol) {
				return true
			}
		}
	}
	return false
}

func TestDuckDBIconRegistered(t *testing.T) {
	icon := connKindIcon("duckdb")
	if icon == nil {
		t.Fatal("duckdb icon missing")
	}
	if w, h := icon.Size(); w != h {
		t.Fatalf("duckdb icon viewBox must be square, got %vx%v", w, h)
	}
	if connKindColor("duckdb") == connKindColor("clickhouse") {
		t.Fatal("duckdb brand color must differ from clickhouse")
	}
}
