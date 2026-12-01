package sqlite

import (
	"os"
	"path/filepath"
	"testing"

	"db-g/engine"
)

func TestSQLiteMonitorMetadata(t *testing.T) {
	m, ok := engine.Meta("sqlite")
	if !ok || !m.Monitor {
		t.Fatalf("sqlite Monitor flag: %+v", m)
	}
	var _ engine.Monitorer = (*session)(nil)
}

func TestSQLiteMonitorSnapshot(t *testing.T) {
	db := filepath.Join(t.TempDir(), "a.db")
	if err := os.WriteFile(db, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := engine.Open(engine.Profile{Kind: "sqlite", DSN: db})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Open(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.RunStatement(t.Context(), "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT)"); err != nil {
		t.Fatal(err)
	}

	snap, err := s.(engine.Monitorer).MonitorSnapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if snap.Connections != nil || len(snap.Queries) != 0 {
		t.Fatalf("unexpected server data: %+v", snap)
	}
	if snap.Version == "" {
		t.Fatalf("sqlite version missing: %+v", snap)
	}
	if len(snap.Extra) == 0 || len(snap.Raw) == 0 {
		t.Fatalf("extras/raw missing: %+v", snap)
	}
}
