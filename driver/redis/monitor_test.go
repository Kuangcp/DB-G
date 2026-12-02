package redis

import (
	"context"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"db-g/engine"
)

const sampleRedisInfo = "# Server\r\nredis_version:7.2.0\r\nredis_mode:standalone\r\nos:Linux\r\nuptime_in_seconds:3600\r\n" +
	"# Clients\r\nconnected_clients:3\r\nmaxclients:100\r\n" +
	"# Memory\r\nused_memory:2048\r\ntotal_system_memory:4096\r\n" +
	"# Stats\r\ntotal_commands_processed:100\r\nkeyspace_hits:8\r\nkeyspace_misses:2\r\ninstantaneous_ops_per_sec:5\r\nexpired_keys:1\r\n" +
	"# Keyspace\r\ndb2:keys=4,expires=1,avg_ttl=500\r\ndb0:keys=3,expires=0,avg_ttl=0\r\n"

func metricOf(t *testing.T, snap *engine.MonitorSnapshot, key string) engine.Metric {
	t.Helper()
	for _, m := range snap.Extra {
		if m.Key == key {
			return m
		}
	}
	t.Fatalf("metric %q missing: %+v", key, snap.Extra)
	return engine.Metric{}
}

func TestRedisMonitorFromInfo(t *testing.T) {
	snap := redisSnapshotFromInfo(sampleRedisInfo, time.Unix(100, 0))
	if snap.Version != "7.2.0" || snap.Uptime == nil || *snap.Uptime != time.Hour {
		t.Fatalf("server = %+v", snap)
	}
	if snap.Connections == nil || snap.Connections.Total != 3 || snap.Connections.Max != 100 {
		t.Fatalf("connections = %+v", snap.Connections)
	}
	if snap.Memory == nil || snap.Memory.Used != 2048 || snap.Memory.Total != 4096 {
		t.Fatalf("memory = %+v", snap.Memory)
	}
	if m := metricOf(t, snap, "queries"); m.Value != 100 || !m.Counter {
		t.Fatalf("queries = %+v", m)
	}
	if m := metricOf(t, snap, "cache_hit"); m.Value != 80 {
		t.Fatalf("cache hit = %+v", m)
	}
	if m := metricOf(t, snap, "keys_total"); m.Value != 7 {
		t.Fatalf("keys total = %+v", m)
	}

	detail := redisDetailFromInfo(sampleRedisInfo)
	if len(detail.Keyspaces) != 2 {
		t.Fatalf("keyspaces = %+v", detail.Keyspaces)
	}
	if detail.Keyspaces[0].Database != "db0" || detail.Keyspaces[1].Database != "db2" {
		t.Fatalf("keyspace order = %+v", detail.Keyspaces)
	}
	if detail.Keyspaces[1].Keys != 4 || detail.Keyspaces[1].Expires != 1 ||
		detail.Keyspaces[1].AvgTTL != 500*time.Millisecond {
		t.Fatalf("db2 = %+v", detail.Keyspaces[1])
	}
	if len(detail.Info) == 0 || detail.Info[0].Name != "Server" {
		t.Fatalf("sections = %+v", detail.Info)
	}
}

func TestRedisMonitorSnapshotLive(t *testing.T) {
	s := testSession(t)
	snap, err := s.MonitorSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snap == nil || snap.Connections == nil {
		t.Fatalf("snapshot = %+v", snap)
	}
	detail, err := s.MonitorDetail(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if detail == nil || len(detail.Info) == 0 {
		t.Fatalf("detail = %+v", detail)
	}
}

func TestRedisSlowlogEntries(t *testing.T) {
	at := time.Unix(1700000000, 0)
	out := slowlogFromEntries([]redis.SlowLog{{
		ID: 7, Time: at, Duration: 2 * time.Millisecond,
		Args: []string{"GET", "user:1"}, ClientAddr: "127.0.0.1:5555", ClientName: "app",
	}})
	if len(out) != 1 {
		t.Fatalf("out = %+v", out)
	}
	e := out[0]
	if e.ID != 7 || !e.At.Equal(at) || e.Duration != 2*time.Millisecond ||
		len(e.Args) != 2 || e.Client != "app (127.0.0.1:5555)" {
		t.Fatalf("entry = %+v", e)
	}
}
