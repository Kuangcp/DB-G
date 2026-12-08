package ui

import (
	"image"
	"path/filepath"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	lobe "db-g/ui/lobe"
)

func TestResolveThemeSystemNoOverrides(t *testing.T) {
	base := ui.DarkTheme()
	got := resolveTheme(base, app.DefaultThemePrefs(), ui.Preferences{})
	if got.Theme == base || !got.Theme.Dark {
		t.Fatalf("system mode must apply the Lobe dark theme: %+v", got)
	}
	if got.Theme.Background != s.Hex(defaultPalettePair.dark.Background) {
		t.Fatalf("dark background must be softened, got %v", got.Theme.Background)
	}
	if got.Theme.Background == lobe.Dark().BgLayout {
		t.Fatal("dark background must not stay pure black")
	}
}

func TestResolveThemeSystemWithOverrides(t *testing.T) {
	base := ui.DarkTheme()
	p := app.DefaultThemePrefs()
	p.Accent = "violet"
	got := resolveTheme(base, p, ui.Preferences{})
	if !got.Theme.Dark {
		t.Fatalf("system with overrides must keep dark: %+v", got)
	}
	if got.Theme.Accent != themeAccentPresets["violet"] {
		t.Fatalf("accent: %v", got.Theme.Accent)
	}
	if got.Theme.AccentText != s.Hex("#ffffff") {
		t.Fatalf("violet takes white text: %v", got.Theme.AccentText)
	}
}

func TestResolveThemeExplicitLightDark(t *testing.T) {
	light := resolveTheme(ui.DarkTheme(), app.ThemePrefs{Mode: "light"}, ui.Preferences{})
	if light.Theme.Dark {
		t.Fatal("explicit light mode must be light")
	}
	dark := resolveTheme(ui.LightTheme(), app.ThemePrefs{Mode: "dark"}, ui.Preferences{})
	if !dark.Theme.Dark {
		t.Fatal("explicit dark mode must be dark")
	}
	// 默认强调色：桌面有强调色时用它。
	desk := ui.Preferences{Accent: s.Hex("#ff8800")}
	got := resolveTheme(ui.LightTheme(), app.ThemePrefs{Mode: "dark"}, desk)
	if got.Theme.Accent != desk.Accent {
		t.Fatalf("desktop accent: %v want %v", got.Theme.Accent, desk.Accent)
	}
	// 桌面没有强调色：保留 Lobe 主题自带的强调色。
	got = resolveTheme(ui.LightTheme(), app.ThemePrefs{Mode: "dark"}, ui.Preferences{})
	if got.Theme.Accent != lobe.Dark().Theme().Accent {
		t.Fatalf("theme accent fallback: %v", got.Theme.Accent)
	}
}

func TestResolveThemeAccentContrast(t *testing.T) {
	// 亮黄强调色需要深色文字。
	got := resolveTheme(ui.LightTheme(), app.ThemePrefs{Mode: "light", Accent: "#facc15"}, ui.Preferences{})
	if got.Theme.AccentText.R > 40 {
		t.Fatalf("bright accent needs dark text: %+v", got.Theme.AccentText)
	}
	// 深色强调色用白字。
	got = resolveTheme(ui.LightTheme(), app.ThemePrefs{Mode: "light", Accent: "#1d4ed8"}, ui.Preferences{})
	if got.Theme.AccentText != s.Hex("#ffffff") {
		t.Fatalf("dark accent needs white text: %+v", got.Theme.AccentText)
	}
	if got.Theme.AccentHover == got.Theme.Accent || got.Theme.AccentPressed == got.Theme.Accent {
		t.Fatal("hover/pressed must be derived")
	}
}

func TestResolveThemeDensityRadiusFontSize(t *testing.T) {
	p := app.ThemePrefs{Mode: "dark", Density: "compact", Radius: 10, FontSize: 16}
	got := resolveTheme(ui.LightTheme(), p, ui.Preferences{TextScale: 1.5})
	if got.Theme.Spacing != 3 || got.Theme.Radius != 10 {
		t.Fatalf("density/radius: spacing=%v radius=%v", got.Theme.Spacing, got.Theme.Radius)
	}
	if got.Theme.FontSize != 16 {
		t.Fatalf("font size: %v", got.Theme.FontSize)
	}
	// 字号 0 = 跟随主题并乘桌面 TextScale。
	p.FontSize = 0
	p.Density = "roomy"
	got = resolveTheme(ui.LightTheme(), p, ui.Preferences{TextScale: 1.5})
	want := lobe.Dark().Theme().FontSize * 1.5
	if got.Theme.FontSize != want || got.Theme.Spacing != 5 {
		t.Fatalf("scale: font=%v want %v spacing=%v", got.Theme.FontSize, want, got.Theme.Spacing)
	}
}

func TestResolveThemeSystemKeepsBaseMetrics(t *testing.T) {
	p := app.DefaultThemePrefs()
	// 仅调圆角：其他字段保持 Lobe 主题原值。
	p.Radius = 2
	got := resolveTheme(ui.LightTheme(), p, ui.Preferences{})
	if got.Theme.Radius != 2 {
		t.Fatalf("radius override: %+v", got)
	}
	lobeTheme := lobe.Light().Theme()
	if got.Theme.Spacing != lobeTheme.Spacing || got.Theme.FontSize != lobeTheme.FontSize {
		t.Fatal("unrelated metrics must keep the Lobe theme's")
	}
}

// 帧首接入：显式模式把主题换掉，系统+无覆盖时不干预。
func TestApplyThemeInFrame(t *testing.T) {
	a := newTestRoot()
	a.settings.ThemePrefs = app.ThemePrefs{Mode: "dark"}
	tt := newRootTester(a, 1000, 700)
	tt.Frame() // 不 panic 且能出帧
	if !tt.HasText("编辑器") {
		t.Fatalf("frame should build: %q", tt.Texts())
	}
	got := a.resolvedThemeFor(ui.LightTheme(), ui.Preferences{})
	if !got.Theme.Dark {
		t.Fatalf("dark mode must apply: %+v", got)
	}
	a.settings.ThemePrefs = app.DefaultThemePrefs()
	got = a.resolvedThemeFor(ui.LightTheme(), ui.Preferences{})
	if got.Theme.Dark {
		t.Fatalf("system mode must still apply the Lobe theme: %+v", got)
	}
}

// 设置修改同步落盘（headless），并可用 LoadThemePrefs 读回。
func TestSetThemePrefsPersists(t *testing.T) {
	a := newTestRoot()
	a.settings.ThemePath = filepath.Join(t.TempDir(), "theme.json")
	a.setThemePrefs(app.ThemePrefs{Mode: "light", Accent: "violet", Density: "compact", Radius: 9, FontSize: 16})
	got, warn := app.LoadThemePrefs(a.settings.ThemePath)
	if warn != "" {
		t.Fatalf("warn: %s", warn)
	}
	want := app.ThemePrefs{Mode: "light", Scheme: app.ThemeSchemeDefault, Accent: "violet", Density: "compact", Radius: 9, FontSize: 16}
	if got != want {
		t.Fatalf("persisted: %+v want %+v", got, want)
	}
	if n, ok := a.settingsNoticeOf("theme"); ok {
		t.Fatalf("unexpected warning: %s", n.text)
	}
}

func TestResolveThemeSchemesAndCustomPalette(t *testing.T) {
	ocean := resolveTheme(ui.LightTheme(), app.ThemePrefs{Mode: app.ThemeModeDark, Scheme: app.ThemeSchemeOcean}, ui.Preferences{})
	if ocean.Theme.Background != s.Hex("#0f1822") || ocean.Theme.Surface != s.Hex("#172433") {
		t.Fatalf("ocean dark palette: bg=%v surface=%v", ocean.Theme.Background, ocean.Theme.Surface)
	}
	light := resolveTheme(ui.DarkTheme(), app.ThemePrefs{Mode: app.ThemeModeLight, Scheme: app.ThemeSchemeForest}, ui.Preferences{})
	if light.Theme.Background != s.Hex("#eef5ef") || light.Theme.Border != s.Hex("#d2e3d5") {
		t.Fatalf("forest light palette: %+v", light.Theme)
	}

	custom := app.ThemePrefs{
		Mode:   app.ThemeModeDark,
		Scheme: app.ThemeSchemeCustom,
		CustomDark: app.ThemePalette{
			Background: "#101820", Surface: "#182430", Border: "#2c3e50",
			Text: "#f0f4f8", TextMuted: "#8fa3b8",
		},
	}
	got := resolveTheme(ui.LightTheme(), custom, ui.Preferences{})
	if got.Theme.Background != s.Hex("#101820") || got.Theme.Surface != s.Hex("#182430") ||
		got.Theme.Border != s.Hex("#2c3e50") || got.Theme.Text != s.Hex("#f0f4f8") ||
		got.Theme.TextMuted != s.Hex("#8fa3b8") {
		t.Fatalf("custom palette not applied: %+v", got.Theme)
	}
	if WindowBackgroundColor(custom) != "#101820" {
		t.Fatalf("window background = %q", WindowBackgroundColor(custom))
	}
	if got := WindowBackgroundColor(app.ThemePrefs{Scheme: app.ThemeSchemeOcean}); got != "light-dark(#edf4fb, #0f1822)" {
		t.Fatalf("system window background = %q", got)
	}
}

func TestAppearanceSchemeSwitch(t *testing.T) {
	a := newConsoleRoot(t)
	a.settings.ThemePath = filepath.Join(t.TempDir(), "theme.json")
	tt := openSettingsSection(t, a, "外观")
	tt.SetSize(720, 900)
	tt.Frame()
	for _, want := range []string{"配色方案", "默认", "海洋", "森林", "暖阳", "自定义"} {
		if !tt.HasText(want) {
			t.Fatalf("scheme option %q missing: %q", want, tt.Texts())
		}
	}
	if err := tt.Click("海洋"); err != nil {
		t.Fatal(err)
	}
	if a.settings.ThemePrefs.Scheme != app.ThemeSchemeOcean {
		t.Fatalf("scheme = %q", a.settings.ThemePrefs.Scheme)
	}
	if err := tt.Click("自定义"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.settings.ThemePrefs.Scheme != app.ThemeSchemeCustom || !a.settings.PaletteLoaded {
		t.Fatalf("custom scheme: %+v loaded=%v", a.settings.ThemePrefs, a.settings.PaletteLoaded)
	}
	if !tt.HasText("自定义配色（颜色留空则沿用默认）") {
		t.Fatalf("palette editor missing: %q", tt.Texts())
	}
}

// 切换主题后主窗口必须按新配色重建，而不是等重启。
func TestThemePrefsRebuildMainView(t *testing.T) {
	a, tt := focusEditor(t, "SELECT 1")
	tt.Frame()
	r, ok := tt.Find("编辑器")
	if !ok {
		t.Fatalf("editor missing: %q", tt.Texts())
	}
	pt := image.Pt(int(r.X+10), int(r.Y+10))
	before := tt.Image().At(pt.X, pt.Y)
	a.setThemePrefs(app.ThemePrefs{Mode: app.ThemeModeDark})
	tt.Frame()
	tt.Frame()
	after := tt.Image().At(pt.X, pt.Y)
	if before == after {
		t.Fatalf("theme change did not repaint main view at %v: %v", pt, before)
	}
	if a.settings.ThemePrefs.Mode != app.ThemeModeDark {
		t.Fatalf("theme prefs not applied: %+v", a.settings.ThemePrefs)
	}
}

// 在设置窗口切主题后，主窗口必须立即按新配色重画。
func TestSettingsThemeSwitchRepaintsMain(t *testing.T) {
	a := newTestRoot()
	mainTT := newRootTester(a, 1200, 800)
	mainTT.Frame()
	before := mainTT.Image().At(600, 400)
	st := openSettingsSection(t, a, "外观")
	if err := st.Click("深色"); err != nil {
		t.Fatal(err)
	}
	st.Frame()
	mainTT.Frame()
	if a.settings.ThemePrefs.Mode != app.ThemeModeDark {
		t.Fatalf("theme mode = %q", a.settings.ThemePrefs.Mode)
	}
	if after := mainTT.Image().At(600, 400); after == before {
		t.Fatalf("main view did not repaint after theme switch: %v", after)
	}
}
