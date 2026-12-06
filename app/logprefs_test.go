package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLogPrefsLoadSaveRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logging.json")
	if prefs, warn := LoadLogPrefs(path); warn != "" || prefs.Debug {
		t.Fatalf("missing file: %+v, %q", prefs, warn)
	}
	if err := SaveLogPrefs(path, LogPrefs{Debug: true}); err != nil {
		t.Fatal(err)
	}
	prefs, warn := LoadLogPrefs(path)
	if warn != "" || !prefs.Debug {
		t.Fatalf("round trip: %+v, %q", prefs, warn)
	}
}

func TestLogPrefsCorruptFallsBackToDefault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logging.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	prefs, warn := LoadLogPrefs(path)
	if warn == "" || prefs.Debug {
		t.Fatalf("corrupt file: %+v, %q", prefs, warn)
	}
}

func TestLogPrefsPath(t *testing.T) {
	dir := t.TempDir()
	paths := ConfigPathsForStore(filepath.Join(dir, "connections.json"))
	if got, want := paths.Logs(), filepath.Join(dir, "logging.json"); got != want {
		t.Fatalf("logs path = %q, want %q", got, want)
	}
}
