package main

import (
	"os"
	"strings"
)

// detachedEnv 标记由后台重启出来的 GUI 子进程，避免再次脱离。
const detachedEnv = "DB_G_DETACHED"

// detachLaunch 用新会话启动一个不带控制终端的自身副本；当前进程随即返回，
// 子进程不再随当前终端关闭而退出。
func detachLaunch(args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := detachCommand(exe, args)
	env := make([]string, 0, len(os.Environ())+1)
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, detachedEnv+"=") {
			continue
		}
		env = append(env, kv)
	}
	cmd.Env = append(env, detachedEnv+"=1")
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
