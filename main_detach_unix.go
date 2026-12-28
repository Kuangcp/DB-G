//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

// detachCommand 让子进程进入新会话（setsid），脱离当前控制终端。
func detachCommand(exe string, args []string) *exec.Cmd {
	cmd := exec.Command(exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd
}
