package app

import (
	"path/filepath"
	"strings"
)

// PluginPrefs 是插件中心设置（plugins.json）。
type PluginPrefs struct {
	CatalogURL string `json:"catalogURL,omitempty"`
}

// DefaultPluginPrefs 返回默认插件设置；默认不预置目录 URL，用户可填写官方/自建目录。
func DefaultPluginPrefs() PluginPrefs { return PluginPrefs{} }

// DefaultPluginPrefsPath 返回插件中心设置路径。
func DefaultPluginPrefsPath() string {
	return filepath.Join(AppConfigDir(), "plugins.json")
}

// LoadPluginPrefs 读取插件设置；缺失或损坏时用默认值。
func LoadPluginPrefs(path string) (PluginPrefs, string) {
	prefs := DefaultPluginPrefs()
	found, err := loadJSONFile(path, &prefs)
	if err != nil {
		if !found {
			return prefs, err.Error()
		}
		return DefaultPluginPrefs(), err.Error()
	}
	if !found {
		return prefs, ""
	}
	prefs.CatalogURL = strings.TrimSpace(prefs.CatalogURL)
	return prefs, ""
}

// SavePluginPrefs 写回插件设置。
func SavePluginPrefs(path string, prefs PluginPrefs) error {
	prefs.CatalogURL = strings.TrimSpace(prefs.CatalogURL)
	return saveJSONFile(path, prefs, 0o600)
}
