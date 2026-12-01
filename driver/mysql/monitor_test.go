package mysql

import (
	"strings"
	"testing"
	"time"

	"db-g/engine"
)

func TestMySQLMonitorMetadata(t *testing.T) {
	m, ok := engine.Meta("mysql")
	if !ok || !m.Monitor {
		t.Fatalf("mysql Monitor flag: %+v", m)
	}
	var _ engine.Monitorer = (*session)(nil)
	var _ engine.QueryKiller = (*session)(nil)
}

func TestMySQLConnectionAttributes(t *testing.T) {
	s, err := openSession(engine.Profile{Kind: "mysql", Host: "db.example", Port: 3306, User: "u"})
	if err != nil {
		t.Fatal(err)
	}
	if got := s.(*session).cfg.ConnectionAttributes; got != "program_name:db-g" {
		t.Fatalf("default connection attributes = %q", got)
	}

	s, err = openSession(engine.Profile{
		Kind: "mysql", Host: "db.example", Port: 3306, User: "u",
		Params: "connectionAttributes=foo:bar",
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := s.(*session).cfg
	if !strings.Contains(cfg.ConnectionAttributes, "foo:bar") ||
		!strings.Contains(cfg.ConnectionAttributes, "program_name:db-g") {
		t.Fatalf("merged connection attributes = %q", cfg.ConnectionAttributes)
	}
	if _, exists := cfg.Params["connectionAttributes"]; exists {
		t.Fatalf("connectionAttributes must move to Config field: %+v", cfg.Params)
	}
}

func TestParseMySQLStatus(t *testing.T) {
	conn, uptime := parseMySQLStatus(map[string]string{
		"Threads_connected": "12",
		"Threads_running":   "3",
		"Uptime":            "3600",
	})
	if conn.Total != 12 || conn.Active != 3 || conn.Max != 0 || uptime == nil || *uptime != time.Hour {
		t.Fatalf("conn=%+v uptime=%v", conn, uptime)
	}
}

func TestMySQLQueryStatOwnAndRunning(t *testing.T) {
	q := mysqlQueryStat(42, "app", "10.0.0.2:5000", "orders", "Query", "Sending data",
		"select 1", 3, false)
	if q.PID != "42" || !q.Running || q.Command != "Query" || q.Elapsed != 3*time.Second || q.Own || !q.Killable {
		t.Fatalf("stat = %+v", q)
	}
	sleep := mysqlQueryStat(43, "app", "local", "orders", "Sleep", "", "", 60, false)
	if sleep.Running || sleep.Killable {
		t.Fatalf("sleep row = %+v", sleep)
	}
}

func TestMySQLRowsExcludingOwn(t *testing.T) {
	rows := []engine.QueryStat{{PID: "1"}, {PID: "2"}, {PID: "3"}}
	got := mysqlRowsExcludingOwn(rows, 2)
	if len(got) != 2 || got[0].PID != "1" || got[1].PID != "3" {
		t.Fatalf("rows = %+v", got)
	}
}

func TestMySQLKillID(t *testing.T) {
	if id, err := mysqlKillID("8421"); err != nil || id != 8421 {
		t.Fatalf("valid id: %d %v", id, err)
	}
	for _, bad := range []string{"", "1; DROP TABLE x", "abc", "-1", "1.5", "0"} {
		if _, err := mysqlKillID(bad); err == nil {
			t.Fatalf("mysqlKillID(%q) must fail", bad)
		}
	}
}
