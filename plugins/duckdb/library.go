package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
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

// libraryLoadFailed 判断错误是否来自“共享库缺失或版本不兼容”。普通运行下这类
// 错误应当跳过依赖真实 DuckDB 的测试；DBG_REQUIRE_INTEGRATION=1 时仍由调用方失败。
func libraryLoadFailed(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	for _, marker := range []string{
		"failed to load DuckDB library",
		"cannot open shared object file",
		"shared library is incompatible",
	} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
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
