package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"db-g/app"
	"db-g/sql"
)

// seedPerfStore 造 10 个连接、20 个控制台、200 条历史，返回 store 路径。
func seedPerfStore(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "connections.json")
	store := app.LoadStore(path)
	dbPath := filepath.Join(dir, "perf.db")
	f, err := os.Create(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	for i := range 10 {
		connID := fmt.Sprintf("perf-%02d", i)
		if err := store.Add(app.ConnProfile{ID: connID, Name: connID, Kind: "sqlite", Path: dbPath}); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			rec, err := store.CreateConsole(connID, "")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(rec.FilePath), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(rec.FilePath, []byte(sql.BuildSQL(50)), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	h := app.OpenHistory(filepath.Join(dir, "history"))
	for i := range 200 {
		if err := h.Add(app.HistoryEntry{ConnID: "perf-00", SQL: fmt.Sprintf("select %d", i), OK: true}); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func TestStartupEmptyStorePerf(t *testing.T) {
	skipPerf(t)
	path := filepath.Join(t.TempDir(), "connections.json")
	res := perfCase(t, "startup", "empty-store", 0, 20, func() {
		a := newRootWithStore(path)
		tt := newRootTester(t, a, 1400, 900)
		tt.Frame()
	})
	checkAllocs(t, "startup empty-store", res.Allocs, 20_000)
	perfNotes(t, "startup", "empty-store", "headless proxy: excludes window/GPU init; median of 20 fresh roots")
}

func TestStartupSeededStorePerf(t *testing.T) {
	skipPerf(t)
	path := seedPerfStore(t)
	res := perfCase(t, "startup", "seeded-store", 0, 20, func() {
		a := newRootWithStore(path)
		tt := newRootTester(t, a, 1400, 900)
		tt.Frame()
	})
	checkAllocs(t, "startup seeded-store", res.Allocs, 25_000)
	perfNotes(t, "startup", "seeded-store", "headless proxy: excludes window/GPU init; median of 20 fresh roots")
}
