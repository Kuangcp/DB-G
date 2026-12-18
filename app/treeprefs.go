package app

import (
	"path/filepath"

	"db-g/locales"
)

// TreePrefs 是左侧对象树的展示设置。
type TreePrefs struct {
	// HideEmpty 为真时，隐藏计数为 0 的对象分组（如 表 (0)、触发器 (0)）。
	HideEmpty bool `json:"hideEmpty"`
}

// DefaultTreePrefs 返回默认对象树设置：显示空分组。
func DefaultTreePrefs() TreePrefs {
	return TreePrefs{}
}

// NormalizeTreePrefs 目前无需修正字段，保留入口以保持各偏好文件接口一致。
func NormalizeTreePrefs(p TreePrefs) TreePrefs {
	return p
}

// DefaultTreePrefsPath 返回对象树设置路径（与连接库同目录）。
func DefaultTreePrefsPath() string {
	return filepath.Join(AppConfigDir(), "tree.json")
}

// LoadTreePrefs 读对象树设置；文件不存在或损坏时用默认值。
func LoadTreePrefs(path string) (TreePrefs, string) {
	prefs := DefaultTreePrefs()
	found, err := loadJSONFile(path, &prefs)
	if err != nil {
		if !found {
			return DefaultTreePrefs(), locales.AppTreeReadFailed(err.Error())
		}
		return DefaultTreePrefs(), locales.AppTreeCorrupt(err.Error())
	}
	if !found {
		return DefaultTreePrefs(), ""
	}
	return NormalizeTreePrefs(prefs), ""
}

// SaveTreePrefs 写回对象树设置（0600，先写临时文件再改名）。
func SaveTreePrefs(path string, prefs TreePrefs) error {
	return saveJSONFile(path, NormalizeTreePrefs(prefs), 0o755)
}
