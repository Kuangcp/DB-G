package app

import (
	"path/filepath"
	"testing"
)

func TestConsolePrefsDefaultAndNormalize(t *testing.T) {
	if got := DefaultConsolePrefs().SaveDelaySeconds; got != 5 {
		t.Fatalf("default delay = %d, want 5", got)
	}
	if got := DefaultConsolePrefs().TabPosition; got != TabPositionTop {
		t.Fatalf("default tab position = %q, want %q", got, TabPositionTop)
	}
	if got := DefaultConsolePrefs().TabGroup; got != TabGroupNone {
		t.Fatalf("default tab group = %q, want %q", got, TabGroupNone)
	}
	for _, in := range []string{"", "none", "CONNECTION", "table"} {
		if got := NormalizeConsolePrefs(ConsolePrefs{TabGroup: in}).TabGroup; got != TabGroupNone {
			t.Fatalf("Normalize tab group %q = %q, want none", in, got)
		}
	}
	for _, in := range []string{TabGroupConnection, TabGroupKind} {
		if got := NormalizeConsolePrefs(ConsolePrefs{TabGroup: in}).TabGroup; got != in {
			t.Fatalf("Normalize tab group %q = %q", in, got)
		}
	}
	cases := map[int]int{
		0:   DefaultConsoleSaveDelaySeconds,
		-1:  MinConsoleSaveDelaySeconds,
		1:   1,
		12:  12,
		999: MaxConsoleSaveDelaySeconds,
	}
	for in, want := range cases {
		if got := NormalizeConsolePrefs(ConsolePrefs{SaveDelaySeconds: in}).SaveDelaySeconds; got != want {
			t.Fatalf("Normalize(%d) = %d, want %d", in, got, want)
		}
	}
	for _, in := range []string{"", "bottom", "LEFT"} {
		if got := NormalizeConsolePrefs(ConsolePrefs{TabPosition: in}).TabPosition; got != TabPositionTop {
			t.Fatalf("Normalize tab position %q = %q, want top", in, got)
		}
	}
	for _, in := range []string{TabPositionLeft, TabPositionRight} {
		if got := NormalizeConsolePrefs(ConsolePrefs{TabPosition: in}).TabPosition; got != in {
			t.Fatalf("Normalize tab position %q = %q", in, got)
		}
	}
	for in, want := range map[float32]float32{
		0:                      DefaultTabPanelWidth,
		-10:                    MinTabPanelWidth,
		MinTabPanelWidth - 1:   MinTabPanelWidth,
		DefaultTabPanelWidth:   DefaultTabPanelWidth,
		MaxTabPanelWidth + 100: MaxTabPanelWidth,
	} {
		if got := NormalizeConsolePrefs(ConsolePrefs{TabPanelWidth: in}).TabPanelWidth; got != want {
			t.Fatalf("Normalize panel width %v = %v, want %v", in, got, want)
		}
	}
	for in, want := range map[float32]float32{
		0:                        DefaultCmdHistoryWidth,
		-10:                      MinCmdHistoryWidth,
		MinCmdHistoryWidth - 1:   MinCmdHistoryWidth,
		DefaultCmdHistoryWidth:   DefaultCmdHistoryWidth,
		MaxCmdHistoryWidth + 100: MaxCmdHistoryWidth,
	} {
		if got := NormalizeConsolePrefs(ConsolePrefs{CmdHistoryWidth: in}).CmdHistoryWidth; got != want {
			t.Fatalf("Normalize history width %v = %v, want %v", in, got, want)
		}
	}
	for in, want := range map[float32]float32{
		0:                          DefaultResourcePaneWidth,
		-10:                        MinResourcePaneWidth,
		MinResourcePaneWidth - 1:   MinResourcePaneWidth,
		DefaultResourcePaneWidth:   DefaultResourcePaneWidth,
		MaxResourcePaneWidth + 100: MaxResourcePaneWidth,
	} {
		if got := NormalizeConsolePrefs(ConsolePrefs{ResourcePaneWidth: in}).ResourcePaneWidth; got != want {
			t.Fatalf("Normalize resource pane width %v = %v, want %v", in, got, want)
		}
	}
}

func TestConsolePrefsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "console.json")
	prefs, warn := LoadConsolePrefs(path)
	if warn != "" || prefs.SaveDelaySeconds != 5 || prefs.TabPosition != TabPositionTop ||
		prefs.TabGroup != TabGroupNone {
		t.Fatalf("missing file: %+v warn=%q", prefs, warn)
	}
	if err := SaveConsolePrefs(path, ConsolePrefs{
		SaveDelaySeconds: 12, TabPosition: TabPositionLeft, TabGroup: TabGroupKind, TabPanelCollapsed: true,
		TabCollapsedGroups: []string{"kind:sqlite"}, CmdHistoryOpen: true, CmdHistoryWidth: 400,
		ResourcePaneWidth: 360,
	}); err != nil {
		t.Fatal(err)
	}
	prefs, warn = LoadConsolePrefs(path)
	if warn != "" || prefs.SaveDelaySeconds != 12 || prefs.TabPosition != TabPositionLeft ||
		prefs.TabGroup != TabGroupKind ||
		!prefs.TabPanelCollapsed || !prefs.CmdHistoryOpen || prefs.CmdHistoryWidth != 400 ||
		prefs.ResourcePaneWidth != 360 {
		t.Fatalf("load: %+v warn=%q", prefs, warn)
	}
	if len(prefs.TabCollapsedGroups) != 1 || prefs.TabCollapsedGroups[0] != "kind:sqlite" {
		t.Fatalf("collapsed groups = %v", prefs.TabCollapsedGroups)
	}
}
