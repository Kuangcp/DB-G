package app

import (
	"path/filepath"
	"testing"
)

func TestTreePrefsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tree.json")
	if prefs, warn := LoadTreePrefs(path); warn != "" || prefs.HideEmpty {
		t.Fatalf("missing file: %+v warn=%q", prefs, warn)
	}
	if err := SaveTreePrefs(path, TreePrefs{HideEmpty: true}); err != nil {
		t.Fatal(err)
	}
	prefs, warn := LoadTreePrefs(path)
	if warn != "" || !prefs.HideEmpty {
		t.Fatalf("load: %+v warn=%q", prefs, warn)
	}
}
