package postgres

import (
	"testing"
	"time"

	"db-g/engine"
)

func TestPGMonitorMetadata(t *testing.T) {
	m, ok := engine.Meta("postgres")
	if !ok || !m.Monitor {
		t.Fatalf("postgres Monitor flag: %+v", m)
	}
	var _ engine.Monitorer = (*session)(nil)
	var _ engine.QueryKiller = (*session)(nil)
}

func TestPGQueryIDRoundTrip(t *testing.T) {
	start := time.Unix(1_700_000_000, 123456000).UTC()
	id := encodePGQueryID(8421, start)
	pid, got, err := decodePGQueryID(id)
	if err != nil || pid != 8421 || !got.Equal(start) {
		t.Fatalf("decode(%q) = %d, %v, %v", id, pid, got, err)
	}
}

func TestDecodePGQueryIDRejectsGarbage(t *testing.T) {
	for _, id := range []string{"", "abc@1", "12@x", "-1@1", "0@1", "12@0"} {
		if _, _, err := decodePGQueryID(id); err == nil {
			t.Fatalf("decode(%q) must fail", id)
		}
	}
}

func TestPGQueryStatElapsedAndKillable(t *testing.T) {
	start := time.Now().Add(-3 * time.Second)
	q := pgQueryStat(42, "app", "orders", "10.0.0.2", "active", "Client:ClientRead", start, 3*time.Second, "select 1", true, true)
	if q.PID != "42" || !q.Own || !q.Killable || !q.Running || q.Wait != "Client:ClientRead" ||
		q.Elapsed != 3*time.Second || q.ID == "" {
		t.Fatalf("stat = %+v", q)
	}
}

func TestPGQueryStatIdleNotRunning(t *testing.T) {
	q := pgQueryStat(7, "app", "orders", "local", "idle", "", time.Now(), time.Minute, "select 1", false, false)
	if q.Running || q.Killable || q.ID != "" {
		t.Fatalf("idle row = %+v", q)
	}
}
