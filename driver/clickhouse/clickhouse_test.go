package clickhouse

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"db-g/driver/internal/pagetest"
	"db-g/engine"
	"db-g/internal/integration"
)

func TestOpenSessionBuildsDSN(t *testing.T) {
	s, err := openSession(engine.Profile{Kind: "clickhouse", Host: "ck.example", Port: 9000, User: "u", Password: "p", Database: "db"})
	if err != nil {
		t.Fatal(err)
	}
	sess := s.(*session)
	if sess.dsn != "clickhouse://u:p@ck.example:9000/db" {
		t.Fatalf("dsn: %q", sess.dsn)
	}
	if s.Caps().Has(engine.CapEditableResult) {
		t.Fatal("clickhouse must be read-only for results")
	}
	if _, ok := s.(engine.Transactional); ok {
		t.Fatal("clickhouse must not declare transactions")
	}
}

func TestClickHouseIntegration(t *testing.T) {
	host := os.Getenv("DB_G_CK_HOST")
	if host == "" {
		integration.SkipOrFail(t, "DB_G_CK_HOST 未设置")
	}
	protocol := os.Getenv("DB_G_CK_PROTOCOL")
	port := 9000
	switch protocol {
	case "http":
		port = 8123
	case "https":
		port = 8443
	}
	if v := os.Getenv("DB_G_CK_PORT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			port = n
		}
	}
	s, err := engine.Open(engine.Profile{Kind: "clickhouse", Host: host, Port: port, Protocol: protocol,
		User: os.Getenv("DB_G_CK_USER"), Password: os.Getenv("DB_G_CK_PASSWORD"), Database: os.Getenv("DB_G_CK_DATABASE")})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if err := s.Open(ctx); err != nil {
		integration.SkipOrFailf(t, "clickhouse 不可用: %v", err)
	}
	defer s.Close()
	if _, err := s.RunStatement(ctx, `SELECT 1`); err != nil {
		integration.SkipOrFailf(t, "query failed: %v", err)
	}
}

func monitorCHProfile(t *testing.T) engine.Profile {
	t.Helper()
	host := os.Getenv("DB_G_CK_HOST")
	if host == "" {
		integration.SkipOrFail(t, "DB_G_CK_HOST 未设置")
	}
	protocol := os.Getenv("DB_G_CK_PROTOCOL")
	port := 9000
	switch protocol {
	case "http":
		port = 8123
	case "https":
		port = 8443
	}
	if v := os.Getenv("DB_G_CK_PORT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			port = n
		}
	}
	return engine.Profile{Kind: "clickhouse", Host: host, Port: port, Protocol: protocol,
		User: os.Getenv("DB_G_CK_USER"), Password: os.Getenv("DB_G_CK_PASSWORD"),
		Database: os.Getenv("DB_G_CK_DATABASE")}
}

func TestMonitorIntegration(t *testing.T) {
	p := monitorCHProfile(t)
	mon, err := engine.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := mon.Open(t.Context()); err != nil {
		integration.SkipOrFailf(t, "clickhouse 不可用: %v", err)
	}
	defer mon.Close()
	snap, err := mon.(engine.Monitorer).MonitorSnapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if snap.Connections == nil {
		t.Fatalf("connections missing: %+v", snap)
	}

	victim, err := engine.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := victim.Open(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer victim.Close()
	done := make(chan error, 1)
	go func() {
		_, err := victim.RunStatement(t.Context(), "SELECT sleep(3)")
		done <- err
	}()

	var target engine.QueryStat
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		snap, err = mon.(engine.Monitorer).MonitorSnapshot(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range snap.Queries {
			if strings.Contains(q.SQL, "sleep(3)") {
				target = q
			}
		}
		if target.ID != "" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if target.ID == "" {
		t.Fatal("sleep(3) query not visible in snapshot")
	}
	if err := mon.(engine.QueryKiller).KillQuery(t.Context(), target.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("victim did not stop after KillQuery")
	}
}

// TestPageDoesNotDrain 回归：读满一页后必须取消查询再 Close，否则
// clickhouse-go 的 Rows.Close 会把剩余 stream 读完。
func TestPageDoesNotDrain(t *testing.T) {
	db, probe := pagetest.Open(5000)
	t.Cleanup(func() { _ = db.Close() })
	s := &session{db: db}
	ctx := engine.WithPageSize(context.Background(), 10)
	res, err := s.RunStatement(ctx, "SELECT id FROM t")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 10 || !res.HasMore {
		t.Fatalf("rows=%d hasMore=%v", len(res.Rows), res.HasMore)
	}
	if !probe.CloseCanceled() {
		t.Fatal("Close 前没有取消 context：剩余结果会被读完")
	}
	if n := probe.Drained(); n != 0 {
		t.Fatalf("Close 排空了 %d 行，应当 0", n)
	}
}

func TestReadOnlyDSNAddsReadonlySetting(t *testing.T) {
	s, err := openSession(engine.Profile{Kind: "clickhouse", Host: "ck.example", Port: 9000, User: "u", Database: "db", ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	sess := s.(*session)
	if !strings.Contains(sess.dsn, "readonly=1") {
		t.Fatalf("dsn missing readonly=1: %q", sess.dsn)
	}
}
