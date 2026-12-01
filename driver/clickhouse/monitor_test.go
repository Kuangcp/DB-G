package clickhouse

import (
	"strings"
	"testing"

	"db-g/engine"
)

func TestCHMonitorMetadata(t *testing.T) {
	m, ok := engine.Meta("clickhouse")
	if !ok || !m.Monitor {
		t.Fatalf("clickhouse Monitor flag: %+v", m)
	}
	var _ engine.Monitorer = (*session)(nil)
	var _ engine.QueryKiller = (*session)(nil)
}

func TestCHKillID(t *testing.T) {
	if id, err := chKillID("dbg-abc_123"); err != nil || id != "dbg-abc_123" {
		t.Fatalf("valid: %q %v", id, err)
	}
	for _, bad := range []string{"", "a b", "x'y", "长", strings.Repeat("a", 129)} {
		if _, err := chKillID(bad); err == nil {
			t.Fatalf("chKillID(%q) must fail", bad)
		}
	}
}

func TestCHConnectionsAndCPU(t *testing.T) {
	c := chConnections(map[string]float64{
		"TCPConnection": 4, "HTTPConnection": 2, "MySQLConnection": 1,
		"PostgreSQLConnection": 0, "InterserverConnection": 1, "Query": 3,
	})
	if c == nil || c.Total != 8 || c.Active != 3 {
		t.Fatalf("connections = %+v", c)
	}
	cpu := chCPU(map[string]float64{"OSUserTimeNormalized": 12, "OSSystemTimeNormalized": 8})
	if cpu == nil || cpu.Percent != 20 {
		t.Fatalf("cpu = %+v", cpu)
	}
	load := chCPU(map[string]float64{"LoadAverage1": 1.5})
	if load == nil || !load.HasLoad || load.Load1 != 1.5 || load.Percent != 0 {
		t.Fatalf("load = %+v", load)
	}
	if chConnections(map[string]float64{}) != nil || chCPU(map[string]float64{}) != nil {
		t.Fatal("empty metrics must return nil")
	}
}
