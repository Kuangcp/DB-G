package ui

import (
	"sort"
	"strings"
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/locales"
)

// fontPicker edits a font family: type any family, or choose one from
// the system's families, filtered by what is typed. monoFirst puts
// monospaced families first, for code fonts.
func (a *root) fontPicker(value *string, label, placeholder string, monoFirst bool) {
	cr := controlRadius()
	t := themeOf(ui.Current())
	sig := ui.NewSignal(*value)
	// Typing saves quietly so the settings view keeps the combobox open
	// while it filters; choosing a family applies it in full.
	save := func(quiet bool) {
		*value = strings.TrimSpace(sig.Peek())
		if quiet {
			a.applyFontFamilyPrefs()
		} else {
			a.applyFontPrefs()
		}
	}
	var cb *ui.ComboboxParts
	ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
		// The combobox's input joins the row as it is made: creating it
		// before the row would add it to the column above it.
		cb = ui.ComboboxBase(sig)
		cb.Input.Placeholder(placeholder)
		cb.Input.Style(
			style.Padding(6, 10), style.MinHeight(28), style.MinWidth(80), style.Grow(1),
			style.Radius(cr), style.Background(style.Palette.Surface),
			style.BorderWidth(1), style.BorderColor(style.Palette.Border),
			style.Hover(style.BorderColor(style.Palette.BorderStrong)),
			style.Focused(style.BorderColor(style.Palette.Accent)),
		).Label(label)
		cb.Input.OnChange(func() { save(true) })
		arrow := iconButtonPlain(iconChevronDown, locales.SettingsFontChooseSystem(), style.Palette.TextMuted)
		arrow.OnClick(func() {
			cb.SetOpen(!cb.Open())
			cb.Input.Focus()
		})
	})
	cb.Popup(func(panel ui.Element) {
		panel.Style(
			style.Padding(4), style.Radius(t.Space(1.5)), style.Background(style.Palette.Surface),
			style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.MaxWidth(420),
		)
		ui.ScrollView().Style(style.Height(240), style.Width(style.Fill)).Children(func() {
			ui.For(
				func() []ui.FontFamily { return fontOptions(systemFontFamilies(), cb.Filter(), monoFirst) },
				func(f ui.FontFamily) string { return f.Name },
				func(f ui.FontFamily) {
					item := cb.Item(f.Name).Style(
						style.Padding(4, 8), style.Radius(cr),
						style.Hover(style.Background(style.Palette.SurfaceHover)),
					)
					item.OnClick(func() { save(false) })
					item.Children(func() {
						ui.Text(f.Name).Style(style.FontSize(12), style.SingleLine(true), style.Grow(1))
						if f.Monospaced {
							ui.Text(locales.SettingsFontMonospaced()).Style(
								style.FontSize(10), style.TextColor(style.Palette.TextMuted),
							)
						}
					})
				},
			)
		})
		cb.Empty(func() {
			ui.Text(locales.SettingsFontNoMatches()).Style(
				style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.Padding(4, 8),
			)
		})
	})
}

var (
	systemFontsOnce sync.Once
	systemFonts     []ui.FontFamily
	// loadSystemFonts is a variable for tests to replace the system's list.
	loadSystemFonts = func() []ui.FontFamily {
		systemFontsOnce.Do(func() { systemFonts = ui.FontFamilies() })
		return systemFonts
	}
)

func systemFontFamilies() []ui.FontFamily { return loadSystemFonts() }

// fontOptions keeps the families matching query, monospaced ones first,
// and the list short enough to scroll quickly.
func fontOptions(all []ui.FontFamily, query string, monoFirst bool) []ui.FontFamily {
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]ui.FontFamily, 0, len(all))
	for _, f := range all {
		if q == "" || strings.Contains(strings.ToLower(f.Name), q) {
			out = append(out, f)
		}
	}
	if monoFirst {
		sort.SliceStable(out, func(i, j int) bool {
			return out[i].Monospaced && !out[j].Monospaced
		})
	}
	const limit = 80
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}
