package app

import "path/filepath"

// HealthPrefs 是启动健康检查的偏好设置。
type HealthPrefs struct {
	// ProbeOnStartup 为真时，启动后在后台探测最近使用的数据源（只做可达性检查）。
	ProbeOnStartup bool `json:"probeOnStartup"`
	// ProbeCount 是启动探测最多覆盖的数据源个数（按最近使用排序）。
	ProbeCount int `json:"probeCount"`
}

const (
	DefaultHealthProbeCount = 3
	MinHealthProbeCount     = 1
	MaxHealthProbeCount     = 10
)

// DefaultHealthPrefs 返回默认设置：启动探测默认关闭（启动不主动碰网络）。
func DefaultHealthPrefs() HealthPrefs {
	return HealthPrefs{ProbeOnStartup: false, ProbeCount: DefaultHealthProbeCount}
}

// NormalizeHealthPrefs 把越界的探测个数夹到允许范围。
func NormalizeHealthPrefs(p HealthPrefs) HealthPrefs {
	if p.ProbeCount == 0 {
		p.ProbeCount = DefaultHealthProbeCount
	}
	if p.ProbeCount < MinHealthProbeCount {
		p.ProbeCount = MinHealthProbeCount
	}
	if p.ProbeCount > MaxHealthProbeCount {
		p.ProbeCount = MaxHealthProbeCount
	}
	return p
}

// DefaultHealthPrefsPath 返回健康检查设置路径（与连接库同目录）。
func DefaultHealthPrefsPath() string {
	return filepath.Join(AppConfigDir(), "health.json")
}

// LoadHealthPrefs 读取设置；文件缺失时返回默认值，损坏时返回默认值并给出警告。
func LoadHealthPrefs(path string) (HealthPrefs, string) {
	prefs := DefaultHealthPrefs()
	found, err := loadJSONFile(path, &prefs)
	if err != nil {
		return DefaultHealthPrefs(), "health prefs: " + err.Error()
	}
	if !found {
		return DefaultHealthPrefs(), ""
	}
	return NormalizeHealthPrefs(prefs), ""
}

// SaveHealthPrefs 写回设置（0600）。
func SaveHealthPrefs(path string, prefs HealthPrefs) error {
	return saveJSONFile(path, NormalizeHealthPrefs(prefs), 0o755)
}
