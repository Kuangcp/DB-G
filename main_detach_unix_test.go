//go:build !windows

package main

import "testing"

func TestDetachCommandUsesNewSession(t *testing.T) {
	cmd := detachCommand("db-g", []string{"-o", "a.sql"})
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setsid {
		t.Fatal("detached GUI must start in its own session (setsid)")
	}
}
