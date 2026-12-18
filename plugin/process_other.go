//go:build !windows

package plugin

import "os/exec"

func hidePluginWindow(*exec.Cmd) {}
