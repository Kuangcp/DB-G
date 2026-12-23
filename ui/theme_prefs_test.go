package ui

import (
	"image"
	"path/filepath"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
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
	tt := newRootTester(t, a, 1000, 700)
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
	want := app.ThemePrefs{Mode: "light", Scheme: app.ThemeSchemeDefault, Accent: "violet", Density: "compact", Radius: 9, FontSize: 16, Renderer: app.RendererAuto}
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
	if light.Theme.Background != s.Hex("#eef5ef") || light.Theme.Border != s.Hex("#cfe0d3") {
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

func TestLoadPaletteDraftsSeedsFromScheme(t *testing.T) {
	a := newConsoleRoot(t)
	a.loadPaletteDrafts(app.ThemePrefs{Scheme: app.ThemeSchemeOcean})
	if want := schemePalette(app.ThemePrefs{Scheme: app.ThemeSchemeOcean}, false); a.settings.PaletteLight != want {
		t.Fatalf("light draft = %+v want %+v", a.settings.PaletteLight, want)
	}
	if want := schemePalette(app.ThemePrefs{Scheme: app.ThemeSchemeOcean}, true); a.settings.PaletteDark != want {
		t.Fatalf("dark draft = %+v want %+v", a.settings.PaletteDark, want)
	}

	custom := app.ThemePalette{Background: "#010203", Surface: "#040506"}
	a.loadPaletteDrafts(app.ThemePrefs{
		Scheme: app.ThemeSchemeWarm, CustomLight: custom, CustomDark: custom,
	})
	if a.settings.PaletteLight != custom || a.settings.PaletteDark != custom {
		t.Fatalf("existing custom palette must be preserved: %+v %+v",
			a.settings.PaletteLight, a.settings.PaletteDark)
	}
}

func TestThemeAccentCatalog(t *testing.T) {
	for _, opt := range themeAccentOptions {
		if opt.value == "" {
			continue
		}
		if _, ok := themeAccentPresets[opt.value]; !ok {
			t.Errorf("accent %q has no color", opt.value)
		}
		got, warn := (app.ThemePrefs{Accent: opt.value}).Normalize()
		if got.Accent != opt.value || len(warn) != 0 {
			t.Errorf("accent %q: normalized %q warn=%v", opt.value, got.Accent, warn)
		}
	}
	for name := range themeAccentPresets {
		found := false
		for _, opt := range themeAccentOptions {
			if opt.value == name {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("accent color %q is not selectable", name)
		}
	}
}

func TestThemeSchemeCatalog(t *testing.T) {
	for _, opt := range themeSchemeOptions {
		if opt.key == app.ThemeSchemeCustom {
			continue
		}
		if _, ok := themeSchemePalettes[opt.key]; !ok {
			t.Errorf("scheme %q has no palette", opt.key)
		}
	}
	for key := range themeSchemePalettes {
		found := false
		for _, opt := range themeSchemeOptions {
			if opt.key == key {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("palette %q is not selectable", key)
		}
	}
}

func TestThemeSchemeAccentPrecedence(t *testing.T) {
	ocean := resolveTheme(ui.LightTheme(), app.ThemePrefs{Mode: app.ThemeModeDark, Scheme: app.ThemeSchemeOcean}, ui.Preferences{})
	if ocean.Theme.Accent != s.Hex("#38bdf8") {
		t.Fatalf("ocean dark accent = %v", ocean.Theme.Accent)
	}
	warm := resolveTheme(ui.DarkTheme(), app.ThemePrefs{Mode: app.ThemeModeLight, Scheme: app.ThemeSchemeWarm}, ui.Preferences{})
	if warm.Theme.Accent != s.Hex("#b45309") {
		t.Fatalf("warm light accent = %v", warm.Theme.Accent)
	}
	// 用户显式强调色优先于配色方案的建议色。
	explicit := resolveTheme(ui.LightTheme(), app.ThemePrefs{
		Mode: app.ThemeModeDark, Scheme: app.ThemeSchemeOcean, Accent: "violet",
	}, ui.Preferences{})
	if explicit.Theme.Accent != themeAccentPresets["violet"] {
		t.Fatalf("explicit accent must win: %v", explicit.Theme.Accent)
	}
	// 默认方案没有建议色：桌面强调色仍然生效。
	desk := ui.Preferences{Accent: s.Hex("#ff8800")}
	plain := resolveTheme(ui.LightTheme(), app.ThemePrefs{Mode: app.ThemeModeDark}, desk)
	if plain.Theme.Accent != desk.Accent {
		t.Fatalf("default scheme must keep desktop accent: %v", plain.Theme.Accent)
	}
}

func TestThemePaletteDerivesFullColors(t *testing.T) {
	light := resolveTheme(ui.DarkTheme(), app.ThemePrefs{
		Mode: app.ThemeModeLight, Scheme: app.ThemeSchemeCustom,
		CustomLight: app.ThemePalette{
			Background: "#ffffff", Surface: "#ffffff", Border: "#e3e3e3",
			Text: "#1f1f1f", TextMuted: "#666666",
		},
	}, ui.Preferences{}).Theme
	if light.SurfaceHover == light.Surface || light.SurfacePressed == light.SurfaceHover {
		t.Fatalf("light hover/pressed not derived: %v %v %v", light.Surface, light.SurfaceHover, light.SurfacePressed)
	}
	if themeLuminance(light.SurfaceHover) >= themeLuminance(light.Surface) ||
		themeLuminance(light.SurfacePressed) >= themeLuminance(light.SurfaceHover) {
		t.Fatalf("light hover/pressed must darken: %v -> %v -> %v",
			light.Surface, light.SurfaceHover, light.SurfacePressed)
	}
	if light.BorderStrong == light.Border {
		t.Fatal("strong border not derived")
	}
	if light.Scrollbar.A == 0 {
		t.Fatal("scrollbar not derived")
	}

	dark := resolveTheme(ui.LightTheme(), app.ThemePrefs{
		Mode: app.ThemeModeDark, Scheme: app.ThemeSchemeCustom,
		CustomDark: app.ThemePalette{
			Background: "#1a1a1a", Surface: "#242424", Border: "#343434",
			Text: "#e6e6e6", TextMuted: "#b4b4b4",
		},
	}, ui.Preferences{}).Theme
	if themeLuminance(dark.SurfaceHover) <= themeLuminance(dark.Surface) ||
		themeLuminance(dark.SurfacePressed) <= themeLuminance(dark.SurfaceHover) {
		t.Fatalf("dark hover/pressed must lighten: %v -> %v -> %v",
			dark.Surface, dark.SurfaceHover, dark.SurfacePressed)
	}
}

func TestThemePaletteExplicitAndSemanticColors(t *testing.T) {
	got := resolveTheme(ui.DarkTheme(), app.ThemePrefs{
		Mode: app.ThemeModeLight, Scheme: app.ThemeSchemeCustom,
		CustomLight: app.ThemePalette{
			Surface: "#ffffff", SurfaceHover: "#112233", SurfacePressed: "#223344",
			Border: "#e3e3e3", BorderStrong: "#334455",
			Text: "#1f1f1f", Danger: "#010203", Warning: "#040506", Success: "#070809",
		},
	}, ui.Preferences{}).Theme
	if got.SurfaceHover != s.Hex("#112233") || got.SurfacePressed != s.Hex("#223344") ||
		got.BorderStrong != s.Hex("#334455") || got.Danger != s.Hex("#010203") ||
		got.Warning != s.Hex("#040506") || got.Success != s.Hex("#070809") {
		t.Fatalf("explicit palette fields not applied: %+v", got)
	}
}

// themeContrast 返回 WCAG 对比度（1–21）。
func themeContrast(a, b s.Color) float32 {
	la, lb := themeLuminance(a), themeLuminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func TestThemeSchemeContrast(t *testing.T) {
	for key := range themeSchemePalettes {
		for _, mode := range []string{app.ThemeModeLight, app.ThemeModeDark} {
			th := resolveTheme(ui.LightTheme(), app.ThemePrefs{Mode: mode, Scheme: key}, ui.Preferences{}).Theme
			checks := []struct {
				name string
				got  float32
			}{
				{"text/background", themeContrast(th.Text, th.Background)},
				{"muted/background", themeContrast(th.TextMuted, th.Background)},
				{"muted/surface", themeContrast(th.TextMuted, th.Surface)},
				{"accent text/accent", themeContrast(th.AccentText, th.Accent)},
			}
			for _, c := range checks {
				if c.got < 4.5 {
					t.Errorf("%s/%s %s contrast %.2f < 4.5", key, mode, c.name, c.got)
				}
			}
		}
	}
}

func TestThemeSchemeStrongBorderContrast(t *testing.T) {
	for key := range themeSchemePalettes {
		for _, mode := range []string{app.ThemeModeLight, app.ThemeModeDark} {
			th := resolveTheme(ui.LightTheme(), app.ThemePrefs{Mode: mode, Scheme: key}, ui.Preferences{}).Theme
			if got := themeContrast(th.BorderStrong, th.Surface); got < 3 {
				t.Errorf("%s/%s strong border contrast %.2f < 3", key, mode, got)
			}
		}
	}
}

func TestAppearanceSchemeSwitch(t *testing.T) {
	a := newConsoleRoot(t)
	a.settings.ThemePath = filepath.Join(t.TempDir(), "theme.json")
	tt := openSettingsSection(t, a, "外观")
	tt.SetSize(720, 900)
	tt.Frame()
	for _, want := range []string{
		"配色方案", "默认", "海洋", "森林", "暖阳",
		"石墨", "午夜", "薰衣草", "樱花", "薄荷", "高对比", "自定义",
	} {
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
	tt.Frame()
	if err := tt.Click("石墨"); err != nil {
		t.Fatal(err)
	}
	if a.settings.ThemePrefs.Scheme != app.ThemeSchemeSlate {
		t.Fatalf("scheme = %q", a.settings.ThemePrefs.Scheme)
	}
	tt.Frame()
	if err := tt.Click("自定义"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.settings.ThemePrefs.Scheme != app.ThemeSchemeCustom || !a.settings.PaletteLoaded {
		t.Fatalf("custom scheme: %+v loaded=%v", a.settings.ThemePrefs, a.settings.PaletteLoaded)
	}
	if want := schemePalette(app.ThemePrefs{Scheme: app.ThemeSchemeSlate}, false); a.settings.PaletteLight != want {
		t.Fatalf("custom draft should start from slate: %+v want %+v", a.settings.PaletteLight, want)
	}
	if want := schemePalette(app.ThemePrefs{Scheme: app.ThemeSchemeSlate}, false); a.settings.ThemePrefs.CustomLight != want {
		t.Fatalf("custom palette not applied from slate: %+v want %+v", a.settings.ThemePrefs.CustomLight, want)
	}
	for _, want := range []string{"基础", "文字", "状态色", "错误", "警告", "成功"} {
		if !tt.HasText(want) {
			t.Fatalf("palette group %q missing: %q", want, tt.Texts())
		}
	}
	if !tt.HasText("自定义配色（颜色留空则沿用默认）") {
		t.Fatalf("palette editor missing: %q", tt.Texts())
	}
}

// 自定义配色里改颜色必须立即应用并落盘（旧实现只在构建期看本地 changed 标志，
// 输入回调永远赶不上，改完既不生效也不保存）。
func TestAppearanceCustomPaletteEditPersists(t *testing.T) {
	a := newConsoleRoot(t)
	path := filepath.Join(t.TempDir(), "theme.json")
	a.settings.ThemePath = path
	tt := openSettingsSection(t, a, "外观")
	tt.SetSize(720, 1200)
	tt.Frame()
	if err := tt.Click("自定义"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	label := locales.PaletteLightField(locales.PaletteBackground())
	if err := tt.Focus(label); err != nil {
		t.Fatalf("focus %q: %v", label, err)
	}
	tt.Key(ui.Ctrl, ui.KeyA)
	// 逐字符输入（真实按键一帧一个），确认每帧重建输入框不会丢焦点或吞字。
	for _, ch := range "#102030" {
		tt.Type(string(ch))
	}
	tt.Frame()

	if got := a.settings.PaletteLight.Background; got != "#102030" {
		t.Fatalf("draft = %q, want #102030", got)
	}
	if got := a.settings.ThemePrefs.CustomLight.Background; got != "#102030" {
		t.Fatalf("applied = %q, want #102030", got)
	}
	if a.settings.PaletteErr != "" {
		t.Fatalf("unexpected error: %s", a.settings.PaletteErr)
	}

	// 落盘后重启仍要读回来。
	saved, warn := app.LoadThemePrefs(path)
	if warn != "" {
		t.Fatalf("load warn: %s", warn)
	}
	if saved.Scheme != app.ThemeSchemeCustom || saved.CustomLight.Background != "#102030" {
		t.Fatalf("persisted = %+v", saved)
	}

	// 非法颜色只提示，不覆盖已保存的值。
	if err := tt.Focus(label); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Type("#zzz")
	tt.Frame()
	if a.settings.PaletteErr == "" {
		t.Fatal("invalid color must be reported")
	}
	if got := a.settings.ThemePrefs.CustomLight.Background; got != "#102030" {
		t.Fatalf("invalid color leaked into prefs: %q", got)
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
	mainTT := newRootTester(t, a, 1200, 800)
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
