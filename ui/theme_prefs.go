package ui

import (
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
	lobe "db-g/ui/lobe"
)

// applyTheme 在帧首应用外观设置；跟随系统且无覆盖时不调 SetTheme。
// 功能界面字体单独于 theme.json，设置后强制 SetTheme（只改字体，不动桌面主题）。
func (a *root) applyTheme() {
	t := a.setWindowTheme()
	a.themeFontSize = t.FontSize
	a.refreshThemeMarks(t)
}

// setWindowTheme 只把当前窗口锁到设置解析出的主题；Dynamic 重建前调用，
// 保证用新配色建树（SetTheme 本身不会重建已建好的视图）。
func (a *root) setWindowTheme() *ui.Theme {
	c := ui.Current()
	// 主题/桌面偏好是信号：在 Dynamic 里读会被跟踪，SetTheme 又改主题，
	// 会互相唤醒。这里只取一次值、不建立依赖；值没变就不 SetTheme。
	pair := ui.Untrack(func() struct{ cur, next *ui.Theme } {
		t := resolveTheme(c.Theme(), a.settings.ThemePrefs, c.Preferences()).Theme
		if fam := strings.TrimSpace(a.settings.FontPrefs.UI); fam != "" {
			cp := *t
			cp.Font = fam
			t = &cp
		}
		return struct{ cur, next *ui.Theme }{c.Theme(), t}
	})
	if pair.cur == nil || *pair.cur != *pair.next {
		c.SetTheme(pair.next)
	}
	return pair.next
}

// refreshThemeMarks 在主题色变化时重算语句状态圆点，避免每帧重写编辑器状态。
func (a *root) refreshThemeMarks(t *ui.Theme) {
	if a.stmtOKColor != t.Success || a.stmtErrColor != t.Danger || a.stmtRunColor != t.Accent {
		a.stmtOKColor, a.stmtErrColor, a.stmtRunColor = t.Success, t.Danger, t.Accent
		a.refreshStmtMarks()
	}
}

// resolvedThemeFor 是 resolvedTheme 的测试友好入口（用当前设置）。
func (a *root) resolvedThemeFor(base *ui.Theme, desk ui.Preferences) resolvedTheme {
	return resolveTheme(base, a.settings.ThemePrefs, desk)
}

// setThemePrefs 更新外观设置：规范化、持久化（有窗口时防抖）、重画两个窗口。
func (a *root) setThemePrefs(p app.ThemePrefs) {
	defer a.settingsChanged()
	prefs, warn := p.Normalize()
	a.settings.ThemePrefs = prefs
	// 主题色在构建视图时取值；已建好的树不会因为 SetTheme 自动重取。
	// Dynamic 重建前会先 setWindowTheme，保证用新配色建树。
	a.bumpTheme()
	if strings.HasPrefix(prefs.Accent, "#") {
		a.settings.ThemeHex = prefs.Accent
	} else {
		a.settings.ThemeHex = ""
	}
	if len(warn) > 0 {
		a.setSettingsNotice("theme", strings.Join(warn, "；"), true)
	} else {
		a.setSettingsNotice("theme", "", false)
	}
	a.saveThemePrefs()
	a.updateSettingsWindow()
	bg := WindowBackgroundColor(prefs)
	if a.hasWindow() {
		_ = a.win.SetBackgroundColor(bg)
		win := a.win
		a.safeUpdate(win, func() {})
	}
	if a.settings.Win != nil {
		_ = a.settings.Win.SetBackgroundColor(bg)
	}
}

// saveThemePrefs 写盘：有窗口时延迟 300ms 合并连续改动（滑杆/输入框），
// headless（测试）同步写，便于断言。
func (a *root) saveThemePrefs() {
	path := a.settings.ThemePath
	if path == "" {
		return
	}
	prefs := a.settings.ThemePrefs
	if a.headless() {
		if err := app.SaveThemePrefs(path, prefs); err != nil {
			app.LogError("startup", "theme save failed", "path", path, "err", err.Error())
			a.setSettingsNotice("theme", locales.ThemeSaveFailed(err.Error()), true)
		}
		return
	}
	seq := a.settings.ThemeSaveSeq.Add(1)
	win := a.win
	go func() {
		time.Sleep(300 * time.Millisecond)
		if a.settings.ThemeSaveSeq.Load() != seq {
			return
		}
		if err := app.SaveThemePrefs(path, prefs); err != nil {
			app.LogError("startup", "theme save failed", "path", path, "err", err.Error())
			a.safeUpdate(win, func() { a.setSettingsNotice("theme", locales.ThemeSaveFailed(err.Error()), true) })
		}
	}()
}

// resolvedTheme 是外观设置解析后的主题。
type resolvedTheme struct {
	Theme *ui.Theme
}

// themeAccentPresets 是内置强调色（浅/深色共用，派生 hover/pressed）。
var themeAccentPresets = map[string]s.Color{
	"blue":   s.Hex("#2563eb"),
	"indigo": s.Hex("#4f46e5"),
	"violet": s.Hex("#7c3aed"),
	"rose":   s.Hex("#e11d48"),
	"pink":   s.Hex("#be185d"),
	"orange": s.Hex("#ea580c"),
	"amber":  s.Hex("#d97706"),
	"green":  s.Hex("#16a34a"),
	"teal":   s.Hex("#0f766e"),
}

// resolveTheme 按外观设置算出这一帧要用的主题。
//
// 基底是 Lobe UI 的设计 token（随浅/深色切换），再覆盖用户的外观设置；
// base 只用来判断系统模式下的深浅色。
func resolveTheme(base *ui.Theme, p app.ThemePrefs, desk ui.Preferences) resolvedTheme {
	prefs, _ := p.Normalize()
	dark := base.Dark
	switch prefs.Mode {
	case app.ThemeModeLight:
		dark = false
	case app.ThemeModeDark:
		dark = true
	}
	t := lobeUITheme(dark)
	applyThemePalette(&t, schemePalette(prefs, dark))
	if prefs.FontSize > 0 {
		t.FontSize = float32(prefs.FontSize)
	} else {
		scale := desk.TextScale
		if scale <= 0 {
			scale = 1
		}
		t.FontSize *= scale
	}
	if color, ok := themeAccent(prefs.Accent, schemeAccent(prefs, dark), &t, desk); ok {
		applyThemeAccent(&t, color)
	}
	t.Radius = float32(prefs.Radius)
	switch prefs.Density {
	case app.ThemeDensityCompact:
		t.Spacing = 3
	case app.ThemeDensityRoomy:
		t.Spacing = 5
	default:
		t.Spacing = 4
	}
	return resolvedTheme{Theme: &t}
}

// lobeUITheme 把 Lobe UI 的 token 映射成 mygo 的 ui.Theme。
func lobeUITheme(dark bool) ui.Theme {
	var tokens *lobe.Tokens
	if dark {
		tokens = lobe.Dark()
	} else {
		tokens = lobe.Light()
	}
	return *tokens.Theme()
}

// themeAccent 返回要用的强调色：用户显式预设/自定义 hex 优先；没有时用
// 配色方案建议色，其次桌面强调色；都没有则返回 false（保留主题自带的强调色）。
func themeAccent(name, scheme string, t *ui.Theme, desk ui.Preferences) (s.Color, bool) {
	if c, ok := themeAccentPresets[name]; ok {
		return c, true
	}
	if strings.HasPrefix(name, "#") {
		return s.Hex(name), true
	}
	if scheme != "" {
		return s.Hex(scheme), true
	}
	if desk.Accent.A != 0 {
		return desk.Accent, true
	}
	return s.Color{}, false
}

// applyThemeAccent 写入强调色并派生 hover/pressed/对比文字/焦点与选区。
func applyThemeAccent(t *ui.Theme, accent s.Color) {
	hover, pressed, text := themeAccentPalette(accent, t.Dark)
	t.Accent, t.AccentHover, t.AccentPressed, t.AccentText = accent, hover, pressed, text
	t.Focus = accent.Alpha(0.55)
	t.Selection = accent.Alpha(0.25)
}

// themeAccentPalette 派生强调色的 hover/pressed 与对比文字色。
func themeAccentPalette(accent s.Color, dark bool) (hover, pressed, text s.Color) {
	black, white := s.RGB(0, 0, 0), s.RGB(255, 255, 255)
	if dark {
		hover = accent.MixOklab(white, 0.18)
		pressed = accent.MixOklab(black, 0.22)
	} else {
		hover = accent.MixOklab(black, 0.14)
		pressed = accent.MixOklab(black, 0.24)
	}
	// 取黑/白中对比度更高的一方；固定亮度阈值会把天蓝、薄荷这类
	// 中亮强调色配成低对比的白字。
	l := themeLuminance(accent)
	if (l+0.05)/0.05 > 1.05/(l+0.05) {
		text = s.Hex("#111827")
	} else {
		text = s.Hex("#ffffff")
	}
	return hover, pressed, text
}

// themeLuminance 返回 sRGB 相对亮度（0–1，WCAG 定义）。
func themeLuminance(c s.Color) float32 {
	lin := func(v uint8) float32 {
		x := float32(v) / 255
		if x <= 0.03928 {
			return x / 12.92
		}
		return float32(math.Pow(float64((x+0.055)/1.055), 2.4))
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}

// themeOf 读取窗口主题但不建立依赖：1.0 视图只建一次，主题变化由
// themeVersion 显式驱动重建，避免 Dynamic 因 SetTheme 自我唤醒。
func themeOf(c *ui.Context) *ui.Theme {
	return ui.Untrack(func() *ui.Theme { return c.Theme() })
}
