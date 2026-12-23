package ui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// themeSchemeOption 是设置界面里的一个配色方案选项。
type themeSchemeOption struct {
	key   string
	label func() string
}

var themeSchemeOptions = []themeSchemeOption{
	{app.ThemeSchemeDefault, locales.ThemeSchemeDefault},
	{app.ThemeSchemeOcean, locales.ThemeSchemeOcean},
	{app.ThemeSchemeForest, locales.ThemeSchemeForest},
	{app.ThemeSchemeWarm, locales.ThemeSchemeWarm},
	{app.ThemeSchemeSlate, locales.ThemeSchemeSlate},
	{app.ThemeSchemeMidnight, locales.ThemeSchemeMidnight},
	{app.ThemeSchemeLavender, locales.ThemeSchemeLavender},
	{app.ThemeSchemeSakura, locales.ThemeSchemeSakura},
	{app.ThemeSchemeMint, locales.ThemeSchemeMint},
	{app.ThemeSchemeContrast, locales.ThemeSchemeContrast},
	{app.ThemeSchemeCustom, locales.ThemeSchemeCustom},
}

// themeSchemePalette 是一套配色方案在浅色/深色下的颜色覆盖，以及建议强调色。
// 强调色只在用户没有显式选择时生效。
type themeSchemePalette struct {
	light app.ThemePalette
	dark  app.ThemePalette
	// accentLight/accentDark 为空表示沿用桌面或 Lobe 主题的强调色。
	accentLight string
	accentDark  string
}

var defaultPalettePair = themeSchemePalette{
	light: app.ThemePalette{
		Background: "#f8f8f8", Surface: "#ffffff", Border: "#e3e3e3",
		Text: "#1f1f1f", TextMuted: "#666666",
	},
	dark: app.ThemePalette{
		Background: "#1a1a1a", Surface: "#242424", Border: "#343434",
		Text: "#e6e6e6", TextMuted: "#b4b4b4",
	},
}

var themeSchemePalettes = map[string]themeSchemePalette{
	app.ThemeSchemeDefault: defaultPalettePair,
	app.ThemeSchemeOcean: {
		light: app.ThemePalette{
			Background: "#edf4fb", Surface: "#ffffff", Border: "#cfe0f0",
			Text: "#16232e", TextMuted: "#55677a",
		},
		dark: app.ThemePalette{
			Background: "#0f1822", Surface: "#172433", Border: "#2a3d52",
			Text: "#e6f0fa", TextMuted: "#9fb2c6",
		},
		accentLight: "#0369a1", accentDark: "#38bdf8",
	},
	app.ThemeSchemeForest: {
		light: app.ThemePalette{
			Background: "#eef5ef", Surface: "#ffffff", Border: "#cfe0d3",
			Text: "#14251a", TextMuted: "#52685a",
		},
		dark: app.ThemePalette{
			Background: "#0e1712", Surface: "#16241c", Border: "#2a3e32",
			Text: "#e2efe6", TextMuted: "#9db2a3",
		},
		accentLight: "#15803d", accentDark: "#4ade80",
	},
	app.ThemeSchemeWarm: {
		light: app.ThemePalette{
			Background: "#faf4ec", Surface: "#fffdf9", Border: "#e5d5c2",
			Text: "#241b12", TextMuted: "#6b5b4a",
		},
		dark: app.ThemePalette{
			Background: "#1a1410", Surface: "#251d16", Border: "#3b3026",
			Text: "#f1e7dc", TextMuted: "#b6a695",
		},
		accentLight: "#b45309", accentDark: "#fbbf24",
	},
	app.ThemeSchemeSlate: {
		light: app.ThemePalette{
			Background: "#f1f5f9", Surface: "#ffffff", Border: "#dbe3ec",
			Text: "#0f172a", TextMuted: "#526173",
		},
		dark: app.ThemePalette{
			Background: "#0f172a", Surface: "#1e293b", Border: "#334155",
			Text: "#e2e8f0", TextMuted: "#94a3b8",
		},
		accentLight: "#4f46e5", accentDark: "#818cf8",
	},
	app.ThemeSchemeMidnight: {
		light: app.ThemePalette{
			Background: "#eef2f7", Surface: "#ffffff", Border: "#d6dfea",
			Text: "#0b1220", TextMuted: "#52627a",
		},
		dark: app.ThemePalette{
			Background: "#0b1220", Surface: "#121b2e", Border: "#243049",
			Text: "#e3ecf8", TextMuted: "#93a4bd",
		},
		accentLight: "#0891b2", accentDark: "#22d3ee",
	},
	app.ThemeSchemeLavender: {
		light: app.ThemePalette{
			Background: "#f5f2fb", Surface: "#ffffff", Border: "#e2d9f3",
			Text: "#211a2e", TextMuted: "#61556f",
		},
		dark: app.ThemePalette{
			Background: "#171320", Surface: "#211a2e", Border: "#362c4a",
			Text: "#ede9f6", TextMuted: "#b0a6c0",
		},
		accentLight: "#7c3aed", accentDark: "#a78bfa",
	},
	app.ThemeSchemeSakura: {
		light: app.ThemePalette{
			Background: "#fdf2f4", Surface: "#ffffff", Border: "#f2d8de",
			Text: "#2b151c", TextMuted: "#7a5460",
		},
		dark: app.ThemePalette{
			Background: "#1c1114", Surface: "#291a1f", Border: "#452a31",
			Text: "#f8e8ec", TextMuted: "#c4a3ac",
		},
		accentLight: "#e11d48", accentDark: "#fb7185",
	},
	app.ThemeSchemeMint: {
		light: app.ThemePalette{
			Background: "#effaf6", Surface: "#ffffff", Border: "#d2eae2",
			Text: "#10241e", TextMuted: "#527066",
		},
		dark: app.ThemePalette{
			Background: "#0b1a16", Surface: "#12261f", Border: "#244036",
			Text: "#dff5ec", TextMuted: "#93b5a8",
		},
		accentLight: "#0d9488", accentDark: "#2dd4bf",
	},
	app.ThemeSchemeContrast: {
		light: app.ThemePalette{
			Background: "#ffffff", Surface: "#ffffff", Border: "#767676",
			Text: "#000000", TextMuted: "#333333",
		},
		dark: app.ThemePalette{
			Background: "#000000", Surface: "#0a0a0a", Border: "#949494",
			Text: "#ffffff", TextMuted: "#cccccc",
		},
		accentLight: "#005fcc", accentDark: "#66b2ff",
	},
}

// schemePalette 返回当前配色方案在指定深浅模式下的覆盖。
func schemePalette(p app.ThemePrefs, dark bool) app.ThemePalette {
	if p.Scheme == app.ThemeSchemeCustom {
		if dark {
			if p.CustomDark == (app.ThemePalette{}) {
				return defaultPalettePair.dark
			}
			return p.CustomDark
		}
		if p.CustomLight == (app.ThemePalette{}) {
			return defaultPalettePair.light
		}
		return p.CustomLight
	}
	pair, ok := themeSchemePalettes[p.Scheme]
	if !ok {
		pair = defaultPalettePair
	}
	if dark {
		return pair.dark
	}
	return pair.light
}

// schemeAccent 返回配色方案建议的强调色；default/custom 与未登记方案为空，
// 表示沿用桌面或 Lobe 主题的强调色。
func schemeAccent(p app.ThemePrefs, dark bool) string {
	pair, ok := themeSchemePalettes[p.Scheme]
	if !ok {
		return ""
	}
	if dark {
		return pair.accentDark
	}
	return pair.accentLight
}

// applyThemePalette 把非空的颜色覆盖写进主题。
//
// 只给基础色的配色（旧文件、自定义编辑器的五项输入）也能得到同色系的
// hover/pressed/强边框/滚动条：从 Surface/Border/Text 推导，方向随深浅
// 自然变化（向 Text 混合：浅色变深，深色变浅）。
func applyThemePalette(t *ui.Theme, p app.ThemePalette) {
	set := func(dst *s.Color, hex string) {
		if hex = strings.TrimSpace(hex); hex != "" {
			*dst = s.Hex(hex)
		}
	}
	set(&t.Background, p.Background)
	set(&t.Surface, p.Surface)
	set(&t.Border, p.Border)
	set(&t.Text, p.Text)
	set(&t.TextMuted, p.TextMuted)
	set(&t.Danger, p.Danger)
	set(&t.Warning, p.Warning)
	set(&t.Success, p.Success)

	hoverMix, pressedMix := float32(0.06), float32(0.12)
	if t.Dark {
		hoverMix, pressedMix = 0.05, 0.10
	}
	if p.SurfaceHover != "" {
		set(&t.SurfaceHover, p.SurfaceHover)
	} else if p.Surface != "" {
		t.SurfaceHover = t.Surface.MixOklab(t.Text, hoverMix)
	}
	if p.SurfacePressed != "" {
		set(&t.SurfacePressed, p.SurfacePressed)
	} else if p.Surface != "" {
		t.SurfacePressed = t.Surface.MixOklab(t.Text, pressedMix)
	}
	if p.BorderStrong != "" {
		set(&t.BorderStrong, p.BorderStrong)
	} else if p.Border != "" {
		t.BorderStrong = t.Border.MixOklab(t.Text, 0.5)
	}
	if p.TextMuted != "" {
		t.Scrollbar = t.TextMuted.Alpha(0.35)
	}
}

// defaultCustomPalettes 是自定义配色的初始值（即可编辑的默认方案）。
func defaultCustomPalettes() (app.ThemePalette, app.ThemePalette) {
	return defaultPalettePair.light, defaultPalettePair.dark
}

// WindowBackgroundColor 返回无边框窗口的底色（允许 light-dark 语法）。
func WindowBackgroundColor(p app.ThemePrefs) string {
	light := defaultPalettePair.light.Background
	dark := defaultPalettePair.dark.Background
	if bg := schemePalette(p, false).Background; bg != "" {
		light = bg
	}
	if bg := schemePalette(p, true).Background; bg != "" {
		dark = bg
	}
	switch p.Mode {
	case app.ThemeModeLight:
		return light
	case app.ThemeModeDark:
		return dark
	}
	return "light-dark(" + light + ", " + dark + ")"
}

// loadPaletteDrafts 把自定义配色装进编辑草稿。
// 已有自定义配色时保留；第一次从预设切到自定义时，以该预设为草稿。
func (a *root) loadPaletteDrafts(prefs app.ThemePrefs) {
	light, dark := prefs.CustomLight, prefs.CustomDark
	if prefs.Scheme != app.ThemeSchemeCustom &&
		light == (app.ThemePalette{}) && dark == (app.ThemePalette{}) {
		light = schemePalette(prefs, false)
		dark = schemePalette(prefs, true)
	}
	defLight, defDark := defaultCustomPalettes()
	if light == (app.ThemePalette{}) {
		light = defLight
	}
	if dark == (app.ThemePalette{}) {
		dark = defDark
	}
	a.settings.PaletteLight, a.settings.PaletteDark = light, dark
	a.settings.PaletteLoaded, a.settings.PaletteErr = true, ""
}

// applyPaletteDrafts 校验草稿并应用；非法颜色只提示，不落盘。
// 从当前的 ThemePrefs 出发（不信任调用处的快照），否则并发改过的
// 模式/密度会被旧副本覆盖回去。
func (a *root) applyPaletteDrafts() {
	prefs := a.settings.ThemePrefs
	for _, p := range []app.ThemePalette{a.settings.PaletteLight, a.settings.PaletteDark} {
		for _, color := range []string{
			p.Background, p.Surface, p.Border, p.Text, p.TextMuted,
			p.Danger, p.Warning, p.Success,
		} {
			if !app.ValidThemePaletteColor(color) {
				a.settings.PaletteErr = locales.PaletteHexInvalid()
				return
			}
		}
	}
	a.settings.PaletteErr = ""
	prefs.Scheme = app.ThemeSchemeCustom
	prefs.CustomLight, prefs.CustomDark = a.settings.PaletteLight, a.settings.PaletteDark
	a.setThemePrefs(prefs)
}
