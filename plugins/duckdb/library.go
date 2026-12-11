package main

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
)

var libraryOnce sync.Once

// ensureLibrary 在第一次打开数据库前设置 DUCKDB_LIBRARY_PATH。
// 发布包把共享库放在插件根目录的 lib/ 下；用户显式设置的环境变量优先。
func ensureLibrary() {
	libraryOnce.Do(func() {
		if os.Getenv("DUCKDB_LIBRARY_PATH") != "" {
			return
		}
		name := libraryName()
		if name == "" {
			return
		}
		exe, err := os.Executable()
		if err != nil {
			return
		}
		dir := filepath.Dir(exe)
		candidates := []string{
			filepath.Join(dir, "..", "lib", name),
			filepath.Join(dir, "lib", name),
			filepath.Join(dir, name),
		}
		for _, path := range candidates {
			if fi, err := os.Stat(path); err == nil && fi.Mode().IsRegular() {
				_ = os.Setenv("DUCKDB_LIBRARY_PATH", path)
				return
			}
		}
	})
}

func libraryName() string {
	switch runtime.GOOS {
	case "linux":
		return "libduckdb.so"
	case "darwin":
		return "libduckdb.dylib"
	case "windows":
		return "duckdb.dll"
	}
	return ""
}
