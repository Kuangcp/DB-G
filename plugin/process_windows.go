//go:build windows

package plugin

import (
	"os/exec"
	"syscall"
)

// hidePluginWindow 避免 GUI 应用启动 sidecar 时闪出控制台窗口。
func hidePluginWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}
}
