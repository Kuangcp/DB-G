package app

import (
	"path/filepath"

	"db-g/locales"
)

// LogPrefs 是日志偏好（logging.json）。
type LogPrefs struct {
	// Debug 打开后记录 DEBUG 级别日志；默认关闭。
	Debug bool `json:"debug"`
}

// DefaultLogPrefsPath 返回日志偏好路径（与连接库同目录）。
func DefaultLogPrefsPath() string {
	return filepath.Join(AppConfigDir(), "logging.json")
}

// LoadLogPrefs 读日志偏好；文件不存在或损坏时用默认值。
func LoadLogPrefs(path string) (LogPrefs, string) {
	var prefs LogPrefs
	found, err := loadJSONFile(path, &prefs)
	if err != nil {
		if !found {
			return LogPrefs{}, locales.AppLogPrefsReadFailed(err.Error())
		}
		return LogPrefs{}, locales.AppLogPrefsCorrupt(err.Error())
	}
	if !found {
		return LogPrefs{}, ""
	}
	return prefs, ""
}

// SaveLogPrefs 写回日志偏好（0600，先写临时文件再改名）。
func SaveLogPrefs(path string, prefs LogPrefs) error {
	return saveJSONFile(path, prefs, 0o755)
}
