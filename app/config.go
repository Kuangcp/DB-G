package app

import (
	"os"
	"path/filepath"
)

// 配置目录名：正式发布构建用 db-g，开发构建用 db-g.dev，避免 go run
// 动到用户真实的连接、控制台与历史。
const (
	releaseConfigDirName = "db-g"
	devConfigDirName     = "db-g.dev"
)

// ConfigDirName 返回当前构建使用的配置目录名。
func ConfigDirName() string {
	if ReleaseBuild() {
		return releaseConfigDirName
	}
	return devConfigDirName
}

// configDirOverride 是 --config-path 指定的数据根目录；空表示按构建类型走默认目录。
var configDirOverride string

// SetConfigDir 设置本进程的数据根目录（--config-path）；空串恢复默认。
func SetConfigDir(path string) error {
	if path == "" {
		configDirOverride = ""
		return nil
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	configDirOverride = abs
	return nil
}

// ConfigDirOverridden 报告本进程是否用 --config-path 指定了数据目录。
func ConfigDirOverridden() bool { return configDirOverride != "" }

// AppConfigDir 返回当前构建的配置目录（遵循 XDG_CONFIG_HOME）；
// 设置了 --config-path 时直接使用该目录。
func AppConfigDir() string {
	if configDirOverride != "" {
		return configDirOverride
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return ConfigDirName()
	}
	return filepath.Join(dir, ConfigDirName())
}
