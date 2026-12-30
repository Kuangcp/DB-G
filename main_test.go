package main

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"testing"

	"db-g/app"
	"db-g/engine"
)

// TestAppIconPixels 验证图标真的画出来了：浅色圆角底 + 紫→蓝渐变的描边 G，中心镂空。
func TestAppIconPixels(t *testing.T) {
	img, err := png.Decode(bytes.NewReader(appIconPNG))
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	if b.Dx() != 256 || b.Dy() != 256 {
		t.Fatalf("size: %v", b)
	}
	at := func(x, y int) (uint8, uint8, uint8, uint8) {
		r, g, bl, a := img.At(x, y).RGBA()
		return uint8(r >> 8), uint8(g >> 8), uint8(bl >> 8), uint8(a >> 8)
	}
	// 圆角外透明，上边缘内侧是浅色底（#FBFBFF）。
	if _, _, _, a := at(0, 0); a > 60 {
		t.Fatalf("corner must be transparent, got a=%d", a)
	}
	if r, g, bl, a := at(128, 20); a < 200 || r < 245 || g < 245 || bl < 250 {
		t.Fatalf("background must be light, got %d,%d,%d a=%d", r, g, bl, a)
	}
	// 渐变方向：上环偏紫、下环偏蓝青、横杠偏蓝，且不是纯色。
	tr, tg, tb, _ := at(128, 68)
	br, bg2, bb, _ := at(128, 188)
	mr, mg, mb, _ := at(170, 137)
	if tr < 90 || tr > 140 || tg > 130 || tb < 245 {
		t.Fatalf("top of G must be purple, got %d,%d,%d", tr, tg, tb)
	}
	if br > 110 || bg2 < 125 || bg2 > 185 || bb < 240 {
		t.Fatalf("bottom of G must be blue-cyan, got %d,%d,%d", br, bg2, bb)
	}
	if mr < 55 || mr > 120 || mg < 115 || mg > 180 || mb < 240 {
		t.Fatalf("G bar must be blue, got %d,%d,%d", mr, mg, mb)
	}
	if tr == br && tg == bg2 && tb == bb {
		t.Fatal("G must be a gradient, not a flat color")
	}
	// 环内是浅色底
	if r, g, bl, _ := at(128, 100); r < 245 || g < 245 || bl < 250 {
		t.Fatalf("hole must be light, got %d,%d,%d", r, g, bl)
	}
	if _, err := os.Stat("assets/icon.svg"); err != nil {
		t.Fatalf("svg source missing: %v", err)
	}
}

// TestAllConnKindsLinked 保证 main 把每个数据源的 driver 都链接进来了。少一个
// `_ "db-g/driver/xxx"`，它的 init() 就不跑，注册表里没有这个类型，新建连接时
// 一打开就报 "engine: unknown data source kind"。
func TestAllConnKindsLinked(t *testing.T) {
	for _, kind := range []string{"sqlite", "mysql", "mariadb", "tidb", "postgres", "timescaledb", "neon", "supabase", "clickhouse", "rqlite", "redis"} {
		if !engine.Registered(kind) {
			t.Fatalf("%s 未注册：main.go 缺 _ \"db-g/driver/%s\"", kind, kind)
		}
	}
}

func TestFilterOpenFiles(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "ok.sql")
	if err := os.WriteFile(good, []byte("SELECT 1;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "missing.sql")
	notSQL := filepath.Join(dir, "note.txt")
	if err := os.WriteFile(notSQL, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	var errOut bytes.Buffer
	got := filterOpenFiles([]string{good, missing, notSQL}, &errOut)
	want, err := app.NormalizeExternalPath(good)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []string{want}) {
		t.Fatalf("valid = %v, want [%s]", got, want)
	}
	msg := errOut.String()
	if !strings.Contains(msg, "missing.sql") || !strings.Contains(msg, "note.txt") {
		t.Fatalf("errors = %q", msg)
	}
	if got := filterOpenFiles([]string{missing}, &errOut); len(got) != 0 {
		t.Fatalf("missing must be filtered: %v", got)
	}
}

func TestOpenLaunchArgs(t *testing.T) {
	got := openLaunchArgs("/tmp/cfg", []string{"/a.sql", "/b.sql"})
	want := []string{"--config-path", "/tmp/cfg", "-o", "/a.sql", "-o", "/b.sql"}
	if !slices.Equal(got, want) {
		t.Fatalf("args = %v, want %v", got, want)
	}
	if got := openLaunchArgs("", nil); len(got) != 0 {
		t.Fatalf("no config/files must produce no args: %v", got)
	}
}

func TestOpenPathsFromSecondInstance(t *testing.T) {
	wd := t.TempDir()
	abs := filepath.Join(t.TempDir(), "b.sql")
	got := openPathsFromArgs([]string{"-o", "a.sql", "-o=" + abs}, wd)
	want := []string{filepath.Join(wd, "a.sql"), abs}
	if !slices.Equal(got, want) {
		t.Fatalf("paths = %v, want %v", got, want)
	}
	if got := openPathsFromArgs(nil, wd); len(got) != 0 {
		t.Fatalf("no -o must open nothing: %v", got)
	}
}

// The NVIDIA Vulkan workaround turns sync-file presentation off, unless
// the user set it or the app draws in software; on other machines and
// systems it leaves the environment alone.
func TestApplyVulkanSyncFile(t *testing.T) {
	t.Setenv("MYGO_VULKAN_SYNC_FILE", "1")
	applyVulkanSyncFile(false, app.VulkanPresentFence)
	if got := os.Getenv("MYGO_VULKAN_SYNC_FILE"); got != "1" {
		t.Fatalf("explicit setting overridden: %q", got)
	}
	t.Setenv("MYGO_VULKAN_SYNC_FILE", "")
	applyVulkanSyncFile(true, app.VulkanPresentFence)
	if got := os.Getenv("MYGO_VULKAN_SYNC_FILE"); got != "" {
		t.Fatalf("software rendering must not set the GPU variable: %q", got)
	}
	if runtime.GOOS != "linux" {
		return
	}
	applyVulkanSyncFile(false, app.VulkanPresentFence)
	if got := os.Getenv("MYGO_VULKAN_SYNC_FILE"); got != "0" {
		t.Fatalf("wait for GPU: MYGO_VULKAN_SYNC_FILE = %q", got)
	}
	t.Setenv("MYGO_VULKAN_SYNC_FILE", "")
	applyVulkanSyncFile(false, app.VulkanPresentSyncFile)
	if got := os.Getenv("MYGO_VULKAN_SYNC_FILE"); got != "1" {
		t.Fatalf("sync file: MYGO_VULKAN_SYNC_FILE = %q", got)
	}
	t.Setenv("MYGO_VULKAN_SYNC_FILE", "")
	applyVulkanSyncFile(false, app.VulkanPresentAuto)
	want := ""
	if nvidiaDriverPresent() {
		want = "0"
	}
	if got := os.Getenv("MYGO_VULKAN_SYNC_FILE"); got != want {
		t.Fatalf("auto: MYGO_VULKAN_SYNC_FILE = %q, want %q", got, want)
	}
}

// GTK_A11Y=none is set only when requested, on Linux, and never overrides
// an explicit environment value.
func TestApplyGTKA11Y(t *testing.T) {
	t.Setenv("GTK_A11Y", "")
	applyGTKA11Y(false)
	if got := os.Getenv("GTK_A11Y"); got != "" {
		t.Fatalf("GTK_A11Y set without the setting: %q", got)
	}
	if runtime.GOOS != "linux" {
		applyGTKA11Y(true)
		if got := os.Getenv("GTK_A11Y"); got != "" {
			t.Fatalf("GTK_A11Y set off Linux: %q", got)
		}
		return
	}
	t.Setenv("GTK_A11Y", "atspi")
	applyGTKA11Y(true)
	if got := os.Getenv("GTK_A11Y"); got != "atspi" {
		t.Fatalf("explicit GTK_A11Y overridden: %q", got)
	}
	t.Setenv("GTK_A11Y", "")
	applyGTKA11Y(true)
	if got := os.Getenv("GTK_A11Y"); got != "none" {
		t.Fatalf("GTK_A11Y after disabling: %q", got)
	}
}

// The GPU switch turns mygo's renderer off before the first frame.
func TestApplySoftwareRender(t *testing.T) {
	t.Setenv("MYGO_GPU", "")
	applySoftwareRender(false)
	if got := os.Getenv("MYGO_GPU"); got != "" {
		t.Fatalf("GPU env set without the setting: %q", got)
	}
	applySoftwareRender(true)
	if got := os.Getenv("MYGO_GPU"); got != "0" {
		t.Fatalf("GPU env after software rendering: %q", got)
	}
}

func TestParseDriverMajor(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want int
		ok   bool
	}{
		{"470.256.02\n", 470, true},
		{"NVRM version: NVIDIA UNIX x86_64 Kernel Module  535.183.01  Thu", 535, true},
		{"GCC version: 16.2.1", 16, true},
		{"no version", 0, false},
	} {
		got, ok := parseDriverMajor(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Fatalf("parseDriverMajor(%q) = %d,%v want %d,%v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestResolveSoftwareRenderer(t *testing.T) {
	for _, tc := range []struct {
		renderer string
		auto     bool
		want     bool
	}{
		{app.RendererSoftware, false, true},
		{app.RendererGPU, true, false},
		{app.RendererAuto, true, true},
		{app.RendererAuto, false, false},
	} {
		if got := resolveSoftwareRenderer(tc.renderer, tc.auto); got != tc.want {
			t.Fatalf("resolveSoftwareRenderer(%q, %v) = %v, want %v", tc.renderer, tc.auto, got, tc.want)
		}
	}
}

func TestTuneMemory(t *testing.T) {
	t.Setenv("GOGC", "")
	t.Setenv("GOMEMLIMIT", "")
	oldGC := debug.SetGCPercent(100)
	oldLimit := debug.SetMemoryLimit(1 << 62)
	t.Cleanup(func() {
		debug.SetGCPercent(oldGC)
		debug.SetMemoryLimit(oldLimit)
	})
	tuneMemory()
	if got := debug.SetGCPercent(100); got != 50 {
		t.Fatalf("GC percent = %d, want 50", got)
	}
	if got := debug.SetMemoryLimit(1 << 62); got != 512<<20 {
		t.Fatalf("memory limit = %d, want 512MiB", got)
	}
}
