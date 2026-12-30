package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"db-g/locales"
)

// ThemePalette 是一套自定义配色的颜色覆盖；空字段表示沿用 Lobe 主题
// 或由基础色推导（SurfaceHover/SurfacePressed/BorderStrong/Scrollbar）。
type ThemePalette struct {
	Background     string `json:"background,omitempty"`
	Surface        string `json:"surface,omitempty"`
	SurfaceHover   string `json:"surfaceHover,omitempty"`
	SurfacePressed string `json:"surfacePressed,omitempty"`
	Border         string `json:"border,omitempty"`
	BorderStrong   string `json:"borderStrong,omitempty"`
	Text           string `json:"text,omitempty"`
	TextMuted      string `json:"textMuted,omitempty"`
	Danger         string `json:"danger,omitempty"`
	Warning        string `json:"warning,omitempty"`
	Success        string `json:"success,omitempty"`
}

// ThemePrefs 是外观设置：模式、配色方案、强调色、间距密度、圆角与界面字号。
// 零值 / 缺省字段按默认值处理（跟随系统、默认配色、主题自带强调色、标准密度）。
type ThemePrefs struct {
	Mode     string `json:"mode"`
	Scheme   string `json:"scheme,omitempty"`
	Accent   string `json:"accent"`
	Density  string `json:"density"`
	Radius   int    `json:"radius"`
	FontSize int    `json:"fontSize"`
	// CustomLight/CustomDark 只在 Scheme == "custom" 时生效；均为空时沿用默认配色。
	CustomLight ThemePalette `json:"customLight,omitempty"`
	CustomDark  ThemePalette `json:"customDark,omitempty"`
	// Renderer 选择 mygo 的渲染器：auto（自动）、gpu 或 software；重启后生效。
	// auto 在 Linux 旧 NVIDIA 驱动上会退回 CPU 光栅化，避免 Vulkan 尝试留下
	// 上百 MB 常驻内存后才回退。
	Renderer string `json:"renderer,omitempty"`
	// SoftwareRender 是 Renderer 之前的 GPU 开关，只用于读旧 theme.json；
	// 新代码一律用 Renderer。
	SoftwareRender bool `json:"softwareRender,omitempty"`
	// VulkanPresent 选择 Linux Vulkan 渲染器的呈现方式：自动（NVIDIA 驱动上
	// 等待 GPU）、syncFile（同步文件，最快）或 fence（每帧等 GPU 画完）；重启后生效。
	VulkanPresent string `json:"vulkanPresent,omitempty"`
	// DisableA11Y 在 Linux 上启动时设置 GTK_A11Y=none，关闭 GTK 无障碍桥以
	// 降低界面重绘/滚动时的辅助技术树更新开销；重启后生效。
	DisableA11Y bool `json:"disableA11y,omitempty"`
}

// 外观设置的可选范围与默认值。
const (
	ThemeModeSystem = "system"
	ThemeModeLight  = "light"
	ThemeModeDark   = "dark"

	ThemeSchemeDefault  = "default"
	ThemeSchemeOcean    = "ocean"
	ThemeSchemeForest   = "forest"
	ThemeSchemeWarm     = "warm"
	ThemeSchemeSlate    = "slate"
	ThemeSchemeMidnight = "midnight"
	ThemeSchemeLavender = "lavender"
	ThemeSchemeSakura   = "sakura"
	ThemeSchemeMint     = "mint"
	ThemeSchemeContrast = "contrast"
	ThemeSchemeCustom   = "custom"

	ThemeDensityCompact = "compact"
	ThemeDensityNormal  = "normal"
	ThemeDensityRoomy   = "roomy"

	DefaultThemeRadius   = 6
	MinThemeRadius       = 0
	MaxThemeRadius       = 12
	MinThemeFontSize     = 12
	MaxThemeFontSize     = 18
	DefaultThemeFontSize = 0 // 0 = 跟随主题（含桌面 TextScale）

	// Vulkan 呈现方式：自动 = 按驱动选择；syncFile = 不等 GPU；fence = 每帧等 GPU 画完。
	VulkanPresentAuto     = ""
	VulkanPresentSyncFile = "syncFile"
	VulkanPresentFence    = "fence"

	// 渲染方式：auto 按平台/驱动决定，gpu 强制 GPU，software 强制 CPU 光栅化。
	RendererAuto     = "auto"
	RendererGPU      = "gpu"
	RendererSoftware = "software"

	themeFileVersion = 2
	themeFileApp     = "db-g"
)

// DefaultThemePrefs 返回默认外观：跟随系统、默认配色、主题强调色、标准密度、默认圆角。
func DefaultThemePrefs() ThemePrefs {
	return ThemePrefs{Mode: ThemeModeSystem, Scheme: ThemeSchemeDefault, Density: ThemeDensityNormal, Radius: DefaultThemeRadius, Renderer: RendererAuto}
}

// DefaultThemePrefsPath 返回外观设置路径（与连接库同目录）。
func DefaultThemePrefsPath() string {
	return filepath.Join(AppConfigDir(), "theme.json")
}

// ThemePrefsPath 返回给定配置根目录下的外观设置路径。
func ThemePrefsPath(configDir string) string {
	return filepath.Join(configDir, ConfigDirName(), "theme.json")
}

var accentHexPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// accentPresets 是内置强调色名；"default"/空串表示主题或桌面的强调色。
var accentPresets = map[string]bool{
	"": true, "default": true, "blue": true, "indigo": true,
	"violet": true, "rose": true, "pink": true, "orange": true,
	"amber": true, "green": true, "teal": true,
}

// themeSchemes 是内置配色方案；custom 使用 ThemePrefs.CustomLight/CustomDark。
var themeSchemes = map[string]bool{
	ThemeSchemeDefault: true, ThemeSchemeOcean: true,
	ThemeSchemeForest: true, ThemeSchemeWarm: true,
	ThemeSchemeSlate: true, ThemeSchemeMidnight: true,
	ThemeSchemeLavender: true, ThemeSchemeSakura: true,
	ThemeSchemeMint: true, ThemeSchemeContrast: true,
	ThemeSchemeCustom: true,
}

// ValidThemePaletteColor 报告调色板颜色是否合法；空串表示沿用主题默认。
func ValidThemePaletteColor(s string) bool {
	s = strings.TrimSpace(s)
	return s == "" || accentHexPattern.MatchString(strings.ToLower(s))
}

// NormalizeThemePalette 修剪颜色并校验；非法项清空（沿用主题默认）。
func NormalizeThemePalette(p ThemePalette, label string) (ThemePalette, []string) {
	var warn []string
	norm := func(v, field string) string {
		v = strings.ToLower(strings.TrimSpace(v))
		if v == "" {
			return ""
		}
		if !accentHexPattern.MatchString(v) {
			warn = append(warn, locales.AppThemeFieldInvalid(label, field, v))
			return ""
		}
		return v
	}
	return ThemePalette{
		Background:     norm(p.Background, locales.AppPaletteBackground()),
		Surface:        norm(p.Surface, locales.AppPaletteSurface()),
		SurfaceHover:   norm(p.SurfaceHover, locales.AppPaletteSurfaceHover()),
		SurfacePressed: norm(p.SurfacePressed, locales.AppPaletteSurfacePressed()),
		Border:         norm(p.Border, locales.AppPaletteBorder()),
		BorderStrong:   norm(p.BorderStrong, locales.AppPaletteBorderStrong()),
		Text:           norm(p.Text, locales.AppPaletteText()),
		TextMuted:      norm(p.TextMuted, locales.AppPaletteMutedText()),
		Danger:         norm(p.Danger, locales.AppPaletteDanger()),
		Warning:        norm(p.Warning, locales.AppPaletteWarning()),
		Success:        norm(p.Success, locales.AppPaletteSuccess()),
	}, warn
}

// Normalize 把缺省/非法字段回退为默认值，并返回被忽略项的说明。
// 返回的 prefs 一定是可直接持久化的规范值。
func (p ThemePrefs) Normalize() (ThemePrefs, []string) {
	out := DefaultThemePrefs()
	var warn []string
	switch strings.ToLower(strings.TrimSpace(p.Mode)) {
	case "", ThemeModeSystem:
		out.Mode = ThemeModeSystem
	case ThemeModeLight:
		out.Mode = ThemeModeLight
	case ThemeModeDark:
		out.Mode = ThemeModeDark
	default:
		warn = append(warn, locales.AppThemeUnknownMode(p.Mode))
	}
	accent := strings.ToLower(strings.TrimSpace(p.Accent))
	if !accentPresets[accent] && !accentHexPattern.MatchString(accent) {
		warn = append(warn, locales.AppThemeBadAccent(p.Accent))
		accent = ""
	}
	if accent == "default" {
		accent = ""
	}
	out.Accent = accent
	scheme := strings.ToLower(strings.TrimSpace(p.Scheme))
	if scheme == "" {
		scheme = ThemeSchemeDefault
	}
	if !themeSchemes[scheme] {
		warn = append(warn, locales.AppThemeUnknownScheme(p.Scheme))
		scheme = ThemeSchemeDefault
	}
	out.Scheme = scheme
	var pw []string
	out.CustomLight, pw = NormalizeThemePalette(p.CustomLight, locales.AppThemeLightPalette())
	warn = append(warn, pw...)
	out.CustomDark, pw = NormalizeThemePalette(p.CustomDark, locales.AppThemeDarkPalette())
	warn = append(warn, pw...)
	switch strings.ToLower(strings.TrimSpace(p.Density)) {
	case "", ThemeDensityNormal:
		out.Density = ThemeDensityNormal
	case ThemeDensityCompact:
		out.Density = ThemeDensityCompact
	case ThemeDensityRoomy:
		out.Density = ThemeDensityRoomy
	default:
		warn = append(warn, locales.AppThemeUnknownDensity(p.Density))
	}
	if p.Radius < MinThemeRadius || p.Radius > MaxThemeRadius {
		warn = append(warn, locales.AppThemeRadiusRange(p.Radius, MinThemeRadius, MaxThemeRadius))
		out.Radius = DefaultThemeRadius
	} else {
		out.Radius = p.Radius
	}
	if p.FontSize != 0 && (p.FontSize < MinThemeFontSize || p.FontSize > MaxThemeFontSize) {
		warn = append(warn, locales.AppThemeFontRange(p.FontSize, MinThemeFontSize, MaxThemeFontSize))
		out.FontSize = DefaultThemeFontSize
	} else {
		out.FontSize = p.FontSize
	}
	renderer := strings.ToLower(strings.TrimSpace(p.Renderer))
	if renderer == "" {
		// 旧 theme.json 只有 softwareRender=true 会被写出来；false 与缺省无法区分，
		// 按 auto 处理，让自动降级也能照顾到升级用户。
		if p.SoftwareRender {
			renderer = RendererSoftware
		} else {
			renderer = RendererAuto
		}
	}
	switch renderer {
	case RendererAuto, RendererGPU, RendererSoftware:
		out.Renderer = renderer
	default:
		warn = append(warn, locales.AppThemeUnknownRenderer(p.Renderer))
		out.Renderer = RendererAuto
	}
	out.SoftwareRender = out.Renderer == RendererSoftware
	switch strings.ToLower(strings.TrimSpace(p.VulkanPresent)) {
	case "", "auto":
		out.VulkanPresent = VulkanPresentAuto
	case "syncfile", "sync":
		out.VulkanPresent = VulkanPresentSyncFile
	case "fence", "wait", "off":
		out.VulkanPresent = VulkanPresentFence
	default:
		warn = append(warn, locales.AppThemeUnknownVulkanPresent(p.VulkanPresent))
		out.VulkanPresent = VulkanPresentAuto
	}
	out.DisableA11Y = p.DisableA11Y
	return out, warn
}

// LoadThemePrefs 读外观设置；文件不存在用默认值，损坏时用默认值 + 警告。
func LoadThemePrefs(path string) (ThemePrefs, string) {
	p := DefaultThemePrefs()
	found, err := loadJSONFile(path, &p)
	if err != nil {
		if !found {
			return DefaultThemePrefs(), locales.AppThemeReadFailed(err.Error())
		}
		return DefaultThemePrefs(), locales.AppThemeCorrupt(err.Error())
	}
	if !found {
		return DefaultThemePrefs(), ""
	}
	prefs, warn := p.Normalize()
	if len(warn) > 0 {
		return prefs, locales.AppThemeCorrected(strings.Join(warn, "；"))
	}
	return prefs, ""
}

// themeFile 是 theme.json 与导出文件的共同结构。
type themeFile struct {
	App     string `json:"app,omitempty"`
	Version int    `json:"version,omitempty"`
	ThemePrefs
}

// SaveThemePrefs 写回外观设置（0600，先写临时文件再改名）。
func SaveThemePrefs(path string, p ThemePrefs) error {
	prefs, _ := p.Normalize()
	return writeThemeFile(path, themeFile{ThemePrefs: prefs})
}

// ExportThemePrefs 导出可分享的主题文件（带 app/version 标记）。
func ExportThemePrefs(path string, p ThemePrefs) error {
	prefs, _ := p.Normalize()
	return writeThemeFile(path, themeFile{App: themeFileApp, Version: themeFileVersion, ThemePrefs: prefs})
}

func writeThemeFile(path string, f themeFile) error {
	return saveJSONFile(path, f, 0o755)
}

// ImportThemePrefs 读取主题文件并校验：app 必须是 db-g（缺省容忍），
// version 不能高于本版本；非法字段回退默认并返回说明。
func ImportThemePrefs(path string) (ThemePrefs, []string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return ThemePrefs{}, nil, err
	}
	f := themeFile{ThemePrefs: DefaultThemePrefs()}
	if err := json.Unmarshal(data, &f); err != nil {
		return ThemePrefs{}, nil, errors.New(locales.AppThemeInvalidJSON(err.Error()))
	}
	if f.App != "" && f.App != themeFileApp {
		return ThemePrefs{}, nil, errors.New(locales.AppThemeWrongApp(f.App))
	}
	if f.Version > themeFileVersion {
		return ThemePrefs{}, nil, errors.New(locales.AppThemeVersionTooNew(f.Version, themeFileVersion))
	}
	prefs, warn := f.ThemePrefs.Normalize()
	return prefs, warn, nil
}
