package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestMonitorMenuOpensTab(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	tt := ui.NewTester(rootView(a), 1200, 700)
	tt.Frame()
	if err := tt.RightClick("本地"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("监控"); err != nil {
		t.Fatal(err)
	}
	if a.tabs.ActiveMonitor != p.ID {
		t.Fatalf("monitor not opened: %+v", a.tabs.MonitorOrder)
	}
	tt.Frame()
	if !tt.HasText("监控") {
		t.Fatalf("monitor tab missing: %q", tt.Texts())
	}
}

func TestOpenMonitorTabOncePerConnection(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	a.openMonitorTab(p)
	a.openMonitorTab(p)
	if len(a.tabs.MonitorOrder) != 1 || a.tabs.ActiveMonitor != p.ID {
		t.Fatalf("order=%v active=%q", a.tabs.MonitorOrder, a.tabs.ActiveMonitor)
	}
	if a.activeTabKind() != tabMonitor {
		t.Fatalf("kind = %v", a.activeTabKind())
	}
}

func TestCloseActiveMonitorReturnsToConsole(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	rec, err := a.consoleMgr().Create(p.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate console failed")
	}
	a.openMonitorTab(p)
	a.closeMonitorTab(p.ID)
	if a.tabs.ActiveMonitor != "" || a.activeTabKind() != tabConsole {
		t.Fatalf("active monitor=%q kind=%v", a.tabs.ActiveMonitor, a.activeTabKind())
	}
}

func TestCleanupRemovedConnClosesMonitor(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	a.openMonitorTab(p)
	a.closeMonitorsOf(p.ID)
	if len(a.tabs.MonitorOrder) != 0 || a.tabs.ActiveMonitor != "" {
		t.Fatalf("monitor not closed: %+v", a.tabs)
	}
}

func TestActivateConsoleLeavesMonitor(t *testing.T) {
	a := newConsoleRoot(t)
	p := seedConsoleConn(t, a, "本地")
	rec, err := a.consoleMgr().Create(p.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	a.openMonitorTab(p)
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate console failed")
	}
	if a.tabs.ActiveMonitor != "" || a.activeTabKind() != tabConsole {
		t.Fatalf("monitor still active: %q kind=%v", a.tabs.ActiveMonitor, a.activeTabKind())
	}
}
