package ui

import (
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// 外观分区的强调色选项：值对应 app.ThemePrefs.Accent（空 = 主题/桌面强调色）。
type themeAccentOption struct {
	label func() string
	value string
}

var themeAccentOptions = []themeAccentOption{
	{locales.ThemeDefault, ""},
	{locales.ThemeBlue, "blue"},
	{locales.ThemeIndigo, "indigo"},
	{locales.ThemeViolet, "violet"},
	{locales.ThemeRose, "rose"},
	{locales.ThemePink, "pink"},
	{locales.ThemeOrange, "orange"},
	{locales.ThemeAmber, "amber"},
	{locales.ThemeGreen, "green"},
	{locales.ThemeTeal, "teal"},
}

// modeIndex 把设置里的模式换成 Segmented 的下标。
func modeIndex(mode string) int {
	switch mode {
	case app.ThemeModeLight:
		return 1
	case app.ThemeModeDark:
		return 2
	}
	return 0
}

// themeMode 是 modeIndex 的反向：0 跟随系统、1 浅色、2 深色。
func themeMode(idx int) string {
	switch idx {
	case 1:
		return app.ThemeModeLight
	case 2:
		return app.ThemeModeDark
	}
	return app.ThemeModeSystem
}

// densityIndex 把密度换成 Segmented 下标。
func densityIndex(d string) int {
	switch d {
	case app.ThemeDensityCompact:
		return 0
	case app.ThemeDensityRoomy:
		return 2
	}
	return 1
}

// themeDensity 是 densityIndex 的反向。
func themeDensity(idx int) string {
	switch idx {
	case 0:
		return app.ThemeDensityCompact
	case 2:
		return app.ThemeDensityRoomy
	}
	return app.ThemeDensityNormal
}

// paletteEditor 是自定义配色的分组颜色输入；留空沿用默认或由基础色派生。
func (a *root) paletteEditor(cr float32) {
	ui.Text(locales.SettingsCustomPalette()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	type field struct {
		label       func() string
		light, dark *string
	}
	groups := []struct {
		title  func() string
		fields []field
	}{
		{locales.SettingsPaletteBasics, []field{
			{locales.PaletteBackground, &a.settings.PaletteLight.Background, &a.settings.PaletteDark.Background},
			{locales.PaletteSurface, &a.settings.PaletteLight.Surface, &a.settings.PaletteDark.Surface},
			{locales.PaletteBorder, &a.settings.PaletteLight.Border, &a.settings.PaletteDark.Border},
		}},
		{locales.SettingsPaletteTextGroup, []field{
			{locales.PaletteText, &a.settings.PaletteLight.Text, &a.settings.PaletteDark.Text},
			{locales.PaletteMutedText, &a.settings.PaletteLight.TextMuted, &a.settings.PaletteDark.TextMuted},
		}},
		{locales.SettingsPaletteStatus, []field{
			{locales.PaletteDanger, &a.settings.PaletteLight.Danger, &a.settings.PaletteDark.Danger},
			{locales.PaletteWarning, &a.settings.PaletteLight.Warning, &a.settings.PaletteDark.Warning},
			{locales.PaletteSuccess, &a.settings.PaletteLight.Success, &a.settings.PaletteDark.Success},
		}},
	}
	for _, g := range groups {
		ui.Text(g.title()).Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text))
		for _, f := range g.fields {
			f := f
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				name := f.label()
				ui.Text(name).Style(s.Width(68), s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				// 输入回调发生在构建之后，必须在回调里直接应用；
				// 早先在构建期看本地 changed 标志，导致改动既不生效也不落盘。
				light := ui.NewSignal(*f.light)
				textInput(light).Placeholder(locales.PaletteLightField(name)).Label(locales.PaletteLightField(name)).
					Style(s.Radius(cr), s.Width(s.Fill), s.Height(s.Fill)).OnChange(func() {
					*f.light = light.Peek()
					a.applyPaletteDrafts()
				})
				dark := ui.NewSignal(*f.dark)
				textInput(dark).Placeholder(locales.PaletteDarkField(name)).Label(locales.PaletteDarkField(name)).
					Style(s.Radius(cr), s.Width(s.Fill), s.Height(s.Fill)).OnChange(func() {
					*f.dark = dark.Peek()
					a.applyPaletteDrafts()
				})
			})
		}
	}
	if a.settings.PaletteErr != "" {
		ui.Text(a.settings.PaletteErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger), s.SingleLine(true))
	}
	ui.Button(locales.SettingsResetPalette()).Style(s.Radius(cr)).OnClick(func() {
		a.settings.PaletteLight, a.settings.PaletteDark = defaultCustomPalettes()
		a.settings.PaletteErr = ""
		a.applyPaletteDrafts()
	})
}

// schemeGallery 画配色方案卡片墙：每张卡片用该方案自己的颜色预览，
// 当前深浅模式决定取浅色还是深色一档。
func (a *root) schemeGallery(cr float32, prefs app.ThemePrefs) {
	dark := themeOf(ui.Current()).Dark
	baseAccent := lobeUITheme(dark).Accent
	ui.Row().Style(s.Gap(8), s.Wrap(true)).Children(func() {
		for _, opt := range themeSchemeOptions {
			opt := opt
			preview := prefs
			preview.Scheme = opt.key
			pal := schemePalette(preview, dark)
			accent := baseAccent
			if c, ok := themeAccentPresets[prefs.Accent]; ok {
				accent = c
			} else if strings.HasPrefix(prefs.Accent, "#") {
				accent = s.Hex(prefs.Accent)
			}
			if hex := schemeAccent(preview, dark); hex != "" && prefs.Accent == "" {
				accent = s.Hex(hex)
			}
			selected := prefs.Scheme == opt.key

			card := ui.ButtonBase().Label(opt.label()).Style(
				s.Width(118), s.Height(48), s.Padding(6, 7), s.Gap(4), s.Radius(cr),
				s.Background(s.Hex(pal.Background)),
				s.BorderWidth(1), s.BorderColor(s.Hex(pal.Border)),
			)
			if selected {
				card.Style(s.BorderWidth(2), s.BorderColor(s.Palette.Accent))
			} else {
				card.Style(s.Hover(s.BorderColor(s.Hex(pal.TextMuted))))
			}
			card.OnClick(func() {
				prefs.Scheme = opt.key
				if prefs.Scheme == app.ThemeSchemeCustom {
					a.loadPaletteDrafts(a.settings.ThemePrefs)
					prefs.CustomLight, prefs.CustomDark = a.settings.PaletteLight, a.settings.PaletteDark
				}
				a.setThemePrefs(prefs)
			})
			card.Children(func() {
				ui.Row().Style(s.Gap(4)).Children(func() {
					for _, color := range []s.Color{
						s.Hex(pal.Surface), s.Hex(pal.Border), s.Hex(pal.TextMuted), accent,
					} {
						ui.Box().Style(s.Width(10), s.Height(10), s.Radius(3),
							s.Background(color), s.BorderWidth(1), s.BorderColor(s.Palette.Border))
					}
				})
				ui.Text(opt.label()).Style(s.FontSize(12), s.TextColor(s.Hex(pal.Text)), s.SingleLine(true))
			})
		}
	})
}

// appearanceSection 是外观设置：模式 / 配色方案 / 强调色 / 密度 / 圆角 / 界面字号 + 预览。
func (a *root) appearanceSection() {
	c := ui.Current()
	cr := controlRadius()
	prefs := a.settings.ThemePrefs
	ui.Text(locales.SettingsAppearance()).Style(s.FontWeight(s.Bold))
	ui.Text(locales.SettingsAppearanceHint()).Style(s.FontSize(12), s.TextColor(s.Palette.
		TextMuted))

	// 语言：外观的第一项，切完立即生效（跟随系统 / 简体中文 / English）。
	ui.Text(locales.SettingsLanguage()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted)).
		Tooltip(locales.LanguageHint())
	lang := 0
	switch a.settings.LocalePref {
	case app.LocaleZhHans:
		lang = 1
	case app.LocaleEn:
		lang = 2
	}
	langSig := ui.NewSignal(lang)
	bindChange(langSig, func(v int) {
		tag := []string{app.LocaleSystem, app.LocaleZhHans, app.LocaleEn}[v]
		a.setLocalePref(tag)
	})
	ui.Segmented(langSig, locales.LanguageSystem(), locales.LanguageChinese(), locales.LanguageEnglish()).
		Style(s.Radius(cr))
	a.settingsNoticeLine("locale")

	// 模式
	ui.Text(locales.SettingsTheme()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	mode := modeIndex(prefs.Mode)
	modeSig := ui.NewSignal(mode)
	bindChange(modeSig, func(v int) {
		prefs.Mode = themeMode(v)
		a.setThemePrefs(prefs)
	})
	ui.Segmented(modeSig, locales.LanguageSystem(), locales.SettingsModeLight(), locales.SettingsModeDark()).Style(s.Radius(cr))

	// 配色方案
	ui.Text(locales.SettingsScheme()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	a.schemeGallery(cr, prefs)
	if prefs.Scheme == app.ThemeSchemeCustom {
		if !a.settings.PaletteLoaded {
			a.loadPaletteDrafts(prefs)
		}
		a.paletteEditor(cr)
	}

	// 强调色
	ui.Text(locales.SettingsAccent()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
		for _, opt := range themeAccentOptions {
			opt := opt
			sw := ui.ButtonBase().Label(locales.SettingsAccentLabel(opt.label())).Style(s.Width(20), s.Height(20), s.Radius(10))
			if opt.value == "" {
				sw.Style(s.Background(s.Palette.Accent))
			} else {
				sw.Style(s.Background(themeAccentPresets[opt.value]))
			}
			if opt.value == prefs.Accent {
				sw.Style(s.BorderWidth(2), s.BorderColor(s.Palette.Text))
			}
			sw.OnClick(func() {
				prefs.Accent = opt.value
				a.settings.ThemeHex = ""
				a.settings.ThemeHexErr = ""
				a.setThemePrefs(prefs)
			})
		}
		hexSig := ui.NewSignal(a.settings.ThemeHex)
		bindChange(hexSig, func(v string) {
			a.settings.ThemeHex = v
			want := strings.ToLower(strings.TrimSpace(v))
			if want == "" {
				a.settings.ThemeHexErr = ""
				prefs.Accent = ""
				a.setThemePrefs(prefs)
			} else if p, warn := (app.ThemePrefs{
				Mode: prefs.Mode, Accent: want, Density: prefs.Density,
				Radius: prefs.Radius, FontSize: prefs.FontSize,
			}).Normalize(); len(warn) > 0 {
				a.settings.ThemeHexErr = locales.SettingsHexError()
			} else {
				a.settings.ThemeHexErr = ""
				a.setThemePrefs(p)
			}
		})
		textInput(hexSig).Placeholder("#rrggbb").Label(locales.SettingsCustomAccent()).
			Style(s.Width(110), s.Radius(cr))
		ui.Text(locales.SettingsApplies()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	})
	if a.settings.ThemeHexErr != "" {
		ui.Text(a.settings.ThemeHexErr).Style(s.FontSize(12), s.TextColor(s.Palette.Danger), s.SingleLine(true))
	}

	// 密度 / 圆角 / 字号
	ui.Text(locales.SettingsDensity()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	density := densityIndex(prefs.Density)
	densitySig := ui.NewSignal(density)
	bindChange(densitySig, func(v int) {
		prefs.Density = themeDensity(v)
		a.setThemePrefs(prefs)
	})
	ui.Segmented(densitySig, locales.SettingsDensityCompact(), locales.SettingsDensityNormal(), locales.SettingsDensityRoomy()).
		Style(s.Radius(cr))
	ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
		ui.Text(locales.SettingsRadius()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		radius := float64(prefs.Radius)
		radiusSig := ui.NewSignal(radius)
		bindChange(radiusSig, func(v float64) {
			prefs.Radius = int(v)
			a.setThemePrefs(prefs)
		})
		numberInput(radiusSig, app.MinThemeRadius, app.MaxThemeRadius, 1).Label(locales.SettingsRadius()).
			Style(s.Width(90), s.Radius(cr))
	})

	// 预览：直接使用当前主题（改动已经是全局的）。
	ui.Text(locales.SettingsPreview()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	ui.Box().Style(s.Width(s.Fill), s.Padding(12), s.Radius(themeOf(c).Radius), s.Background(s.Palette.
		Surface), s.BorderWidth(1), s.BorderColor(s.Palette.
		Border)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.PrimaryButton(locales.SettingsPrimaryButton()).Style(s.Radius(cr))
			ui.Button(locales.SettingsSecondaryButton()).Style(s.Radius(cr))
			ui.Badge(locales.SettingsBadge())
			ui.Text(locales.PaletteMutedText()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		})
		ui.Row().Style(s.Gap(6)).Children(func() {
			ui.Text(locales.SettingsSelectedRow()).Style(s.Padding(4, 8), s.Radius(themeOf(c).Radius), s.Background(s.Palette.
				Accent), s.TextColor(s.Palette.
				AccentText))
			ui.Text(locales.SettingsNormalRow()).Style(s.Padding(4, 8), s.TextColor(s.Palette.Text))
		})
	})

	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Button(locales.SettingsRestoreDefaults()).Style(s.Radius(cr)).OnClick(func() {
			a.settings.ThemeHex, a.settings.ThemeHexErr = "", ""
			a.settings.PaletteLoaded, a.settings.PaletteErr = false, ""
			a.setThemePrefs(app.DefaultThemePrefs())
		})
		ui.Button(locales.SettingsExportTheme()).Style(s.Radius(cr)).OnClick(func() {
			a.pickExportTheme()
		})
		ui.Button(locales.SettingsImportTheme()).Style(s.Radius(cr)).OnClick(func() {
			a.pickImportTheme()
		})
	})
	a.settingsNoticeLine("theme")
}

// exportThemeFile 只把主题写到文件，不读 root。
func exportThemeFile(path string, prefs app.ThemePrefs) error {
	return app.ExportThemePrefs(path, prefs)
}

// importThemeFile 只解析主题文件，不应用；warn 是被忽略项说明。
func importThemeFile(path string) (app.ThemePrefs, []string, error) {
	prefs, warn, err := app.ImportThemePrefs(path)
	if err != nil {
		return app.ThemePrefs{}, nil, err
	}
	return prefs, warn, nil
}

// applyImportedTheme 在 UI 线程应用导入的主题并给出提示。
func (a *root) applyImportedTheme(prefs app.ThemePrefs, warn []string) {
	a.settings.ThemeHex, a.settings.ThemeHexErr = "", ""
	a.settings.PaletteLoaded, a.settings.PaletteErr = false, ""
	a.setThemePrefs(prefs)
	if len(warn) > 0 {
		a.setSettingsNotice("theme", locales.SettingsImported(strings.Join(warn, "；")), true)
	}
	app.LogInfo("startup", "theme imported")
}

// pickExportTheme 弹保存对话框导出主题。
func (a *root) pickExportTheme() {
	win := a.settingsDialogParent()
	if win == nil {
		return
	}
	prefs := a.settings.ThemePrefs
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent: win, Title: locales.SettingsExportThemeTitle(), DefaultPath: "db-g-theme.json",
		})
		if err != nil || path == "" {
			a.safeUpdateOnly(win, func() { a.refocusSettings() })
			return
		}
		err = exportThemeFile(path, prefs)
		a.safeUpdate(win, func() {
			if err != nil {
				a.reportSettingsResult("theme", locales.SettingsExportFailed(err.Error()), true)
				a.refocusSettings()
				return
			}
			a.reportSettingsResult("theme", locales.SettingsExported(path), false)
			a.refocusSettings()
		})
	}()
}

// pickImportTheme 弹选择对话框导入主题。
func (a *root) pickImportTheme() {
	win := a.settingsDialogParent()
	if win == nil {
		return
	}
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, Title: locales.SettingsImportThemeTitle()})
		if err != nil || len(paths) == 0 {
			a.safeUpdateOnly(win, func() { a.refocusSettings() })
			return
		}
		prefs, warn, err := importThemeFile(paths[0])
		a.safeUpdate(win, func() {
			if err != nil {
				a.reportSettingsResult("theme", locales.SettingsImportFailed(err.Error()), true)
				a.refocusSettings()
				return
			}
			a.applyImportedTheme(prefs, warn)
			a.refocusSettings()
		})
	}()
}
