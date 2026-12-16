package app

import (
	"path/filepath"

	"db-g/locales"
)

// ConsolePrefs 是控制台编辑体验设置。
type ConsolePrefs struct {
	// SaveDelaySeconds 是停止输入后自动保存正文的延迟（秒）。
	SaveDelaySeconds int `json:"saveDelaySeconds"`
	// TabPosition 是控制台标签的位置：TabPositionTop（默认）/Left/Right。
	TabPosition string `json:"tabPosition"`
	// TabGroup 是控制台标签的分组方式：TabGroupNone（默认）/Connection/Kind。
	TabGroup string `json:"tabGroup"`
	// TabCollapsedGroups 是左右布局里已折叠的分组键。
	TabCollapsedGroups []string `json:"tabCollapsedGroups,omitempty"`
	// TabPanelCollapsed 是左右布局时标签面板是否折叠成图标条。
	TabPanelCollapsed bool `json:"tabPanelCollapsed"`
	// TabPanelWidth 是左右布局时标签面板的宽度（DIP，分隔线可拖）。
	TabPanelWidth float32 `json:"tabPanelWidth"`
	// CmdHistoryOpen 是命令控制台右侧历史面板的开关。
	CmdHistoryOpen bool `json:"cmdHistoryOpen"`
	// CmdHistoryWidth 是命令历史面板的宽度（DIP，分隔线可拖）。
	CmdHistoryWidth float32 `json:"cmdHistoryWidth"`
	// ResourcePaneWidth 是资源标签里左树面板的宽度（DIP，分隔线可拖）。
	ResourcePaneWidth float32 `json:"resourcePaneWidth"`
}

// 控制台标签的位置。
const (
	TabPositionTop   = "top"
	TabPositionLeft  = "left"
	TabPositionRight = "right"
)

// 控制台标签的分组方式。
const (
	TabGroupNone       = "none"
	TabGroupConnection = "connection"
	TabGroupKind       = "kind"
)

const (
	DefaultConsoleSaveDelaySeconds = 5
	MinConsoleSaveDelaySeconds     = 1
	MaxConsoleSaveDelaySeconds     = 60

	DefaultTabPanelWidth float32 = 200
	MinTabPanelWidth     float32 = 40
	MaxTabPanelWidth     float32 = 600

	DefaultCmdHistoryWidth float32 = 320
	MinCmdHistoryWidth     float32 = 240
	MaxCmdHistoryWidth     float32 = 520

	DefaultResourcePaneWidth float32 = 260
	MinResourcePaneWidth     float32 = 160
	MaxResourcePaneWidth     float32 = 720
)

// DefaultConsolePrefs 返回默认控制台设置：自动保存延迟 5 秒、标签在上方、面板 200 宽。
func DefaultConsolePrefs() ConsolePrefs {
	return ConsolePrefs{
		SaveDelaySeconds:  DefaultConsoleSaveDelaySeconds,
		TabPosition:       TabPositionTop,
		TabGroup:          TabGroupNone,
		TabPanelWidth:     DefaultTabPanelWidth,
		CmdHistoryWidth:   DefaultCmdHistoryWidth,
		ResourcePaneWidth: DefaultResourcePaneWidth,
	}
}

// NormalizeConsolePrefs 把缺省/越界的保存延迟回退到默认值或允许范围，
// 未知的标签位置回退到上方。
func NormalizeConsolePrefs(p ConsolePrefs) ConsolePrefs {
	if p.SaveDelaySeconds == 0 {
		p.SaveDelaySeconds = DefaultConsoleSaveDelaySeconds
	}
	if p.SaveDelaySeconds < MinConsoleSaveDelaySeconds {
		p.SaveDelaySeconds = MinConsoleSaveDelaySeconds
	}
	if p.SaveDelaySeconds > MaxConsoleSaveDelaySeconds {
		p.SaveDelaySeconds = MaxConsoleSaveDelaySeconds
	}
	switch p.TabPosition {
	case TabPositionLeft, TabPositionRight:
	default:
		p.TabPosition = TabPositionTop
	}
	switch p.TabGroup {
	case TabGroupConnection, TabGroupKind:
	default:
		p.TabGroup = TabGroupNone
	}
	if p.TabPanelWidth == 0 {
		p.TabPanelWidth = DefaultTabPanelWidth
	}
	if p.TabPanelWidth < MinTabPanelWidth {
		p.TabPanelWidth = MinTabPanelWidth
	}
	if p.TabPanelWidth > MaxTabPanelWidth {
		p.TabPanelWidth = MaxTabPanelWidth
	}
	if p.CmdHistoryWidth == 0 {
		p.CmdHistoryWidth = DefaultCmdHistoryWidth
	}
	if p.CmdHistoryWidth < MinCmdHistoryWidth {
		p.CmdHistoryWidth = MinCmdHistoryWidth
	}
	if p.CmdHistoryWidth > MaxCmdHistoryWidth {
		p.CmdHistoryWidth = MaxCmdHistoryWidth
	}
	if p.ResourcePaneWidth == 0 {
		p.ResourcePaneWidth = DefaultResourcePaneWidth
	}
	if p.ResourcePaneWidth < MinResourcePaneWidth {
		p.ResourcePaneWidth = MinResourcePaneWidth
	}
	if p.ResourcePaneWidth > MaxResourcePaneWidth {
		p.ResourcePaneWidth = MaxResourcePaneWidth
	}
	return p
}

// DefaultConsolePrefsPath 返回控制台设置路径（与连接库同目录）。
func DefaultConsolePrefsPath() string {
	return filepath.Join(AppConfigDir(), "console.json")
}

// LoadConsolePrefs 读控制台设置；文件不存在或损坏时用默认值。
func LoadConsolePrefs(path string) (ConsolePrefs, string) {
	prefs := DefaultConsolePrefs()
	found, err := loadJSONFile(path, &prefs)
	if err != nil {
		if !found {
			return DefaultConsolePrefs(), locales.AppConsolePrefsReadFailed(err.Error())
		}
		return DefaultConsolePrefs(), locales.AppConsolePrefsCorrupt(err.Error())
	}
	if !found {
		return DefaultConsolePrefs(), ""
	}
	return NormalizeConsolePrefs(prefs), ""
}

// SaveConsolePrefs 写回控制台设置（0600，先写临时文件再改名）。
func SaveConsolePrefs(path string, prefs ConsolePrefs) error {
	return saveJSONFile(path, NormalizeConsolePrefs(prefs), 0o755)
}
