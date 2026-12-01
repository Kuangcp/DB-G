package rqlite

import (
	"testing"
	"time"

	"db-g/engine"
)

func TestRqliteMonitorMetadata(t *testing.T) {
	m, ok := engine.Meta("rqlite")
	if !ok || !m.Monitor {
		t.Fatalf("rqlite Monitor flag: %+v", m)
	}
	var _ engine.Monitorer = (*session)(nil)
	if _, ok := any((*session)(nil)).(engine.QueryKiller); ok {
		t.Fatal("rqlite must not implement QueryKiller")
	}
}

func TestParseRqliteStatus(t *testing.T) {
	raw := []byte(`{
	  "build":{"version":"8.34.0","branch":"master","commit":"abc"},
	  "node":{"start_time":"2026-12-01T10:00:00Z","uptime":"2h"},
	  "runtime":{"num_goroutine":17,"version":"go1.27"}
	}`)
	snap, err := parseRqliteStatus(raw)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Version != "8.34.0" || snap.Uptime == nil || *snap.Uptime != 2*time.Hour {
		t.Fatalf("version/uptime: %+v", snap)
	}
	if snap.Connections != nil || len(snap.Queries) != 0 {
		t.Fatalf("degraded snapshot must not pretend: %+v", snap)
	}
	if len(snap.Extra) == 0 || len(snap.Raw) == 0 {
		t.Fatalf("extras/raw missing: %+v", snap)
	}
}

func TestRqliteMonitorSnapshot(t *testing.T) {
	srv := fakeNode(t, nil)
	s := openFake(t, srv)
	snap, err := s.(engine.Monitorer).MonitorSnapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if snap.Version != "10.8.1" {
		t.Fatalf("version = %q", snap.Version)
	}
	if snap.Connections != nil || len(snap.Queries) != 0 {
		t.Fatalf("rqlite must stay degraded: %+v", snap)
	}
}
