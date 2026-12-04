package app

import (
	"path/filepath"
	"testing"
)

func TestHealthPrefsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "health.json")
	prefs := HealthPrefs{ProbeOnStartup: true, ProbeCount: 99}
	if err := SaveHealthPrefs(path, prefs); err != nil {
		t.Fatal(err)
	}
	got, warn := LoadHealthPrefs(path)
	if warn != "" {
		t.Fatal(warn)
	}
	if !got.ProbeOnStartup || got.ProbeCount != MaxHealthProbeCount {
		t.Fatalf("prefs = %+v", got)
	}
}
