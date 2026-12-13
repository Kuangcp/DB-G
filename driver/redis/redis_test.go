package redis

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"

	"db-g/engine"
	"db-g/internal/integration"
)

func testSession(t *testing.T) *session {
	t.Helper()
	mr := miniredis.RunT(t)
	port, err := strconv.Atoi(mr.Port())
	if err != nil {
		t.Fatal(err)
	}
	s, err := openSession(engine.Profile{
		Kind: "redis", Host: mr.Host(), Port: port,
	})
	if err != nil {
		t.Fatal(err)
	}
	rs := s.(*session)
	if err := rs.Open(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rs.Close() })
	return rs
}

func run(t *testing.T, s engine.Session, cmd string) *engine.QueryResult {
	t.Helper()
	res, err := s.RunStatement(context.Background(), cmd)
	if err != nil {
		t.Fatalf("%q: %v", cmd, err)
	}
	return res
}

func TestCommandResults(t *testing.T) {
	s := testSession(t)
	if res := run(t, s, "SET key value"); len(res.Rows) != 1 || res.Rows[0][0] != "OK" {
		t.Fatalf("SET result = %+v", res)
	}
	res := run(t, s, "GET key")
	if len(res.Rows) != 1 || res.Rows[0][0] != "value" {
		t.Fatalf("GET result = %+v", res)
	}
	res = run(t, s, "RPUSH list a b c")
	if res.Rows[0][0] != int64(3) {
		t.Fatalf("RPUSH = %+v", res)
	}
	res = run(t, s, "LRANGE list 0 -1")
	if len(res.Columns) != 1 || len(res.Rows) != 3 || res.Rows[2][0] != "c" {
		t.Fatalf("LRANGE = %+v", res)
	}
	run(t, s, "HSET hash f1 v1 f2 v2")
	res = run(t, s, "HGETALL hash")
	if len(res.Columns) != 2 || res.Columns[0] != "field" || res.Columns[1] != "value" || len(res.Rows) != 2 {
		t.Fatalf("HGETALL = %+v", res)
	}
	res = run(t, s, "GET missing")
	if len(res.Rows) != 1 || res.Rows[0][0] != nil {
		t.Fatalf("GET missing = %+v", res)
	}
	res = run(t, s, "SET quoted \"a b\"")
	if res.Rows[0][0] != "OK" {
		t.Fatalf("quoted SET = %+v", res)
	}
	if got := run(t, s, "GET quoted").Rows[0][0]; got != "a b" {
		t.Fatalf("quoted GET = %v", got)
	}
}

func TestParseCommandLine(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"SET a 1", []string{"SET", "a", "1"}},
		{`SET k "a b"`, []string{"SET", "k", "a b"}},
		{`SET k 'a "b"'`, []string{"SET", "k", `a "b"`}},
		{`SET k a\nb`, []string{"SET", "k", "a\nb"}},
		{`SET k a\x41b`, []string{"SET", "k", "aAb"}},
		{"SET k \\\n value", []string{"SET", "k", "value"}},
		{`SET k ""`, []string{"SET", "k", ""}},
	}
	for _, c := range cases {
		got, err := parseCommandLine(c.in)
		if err != nil {
			t.Fatalf("%q: %v", c.in, err)
		}
		if strings.Join(got, "\x00") != strings.Join(c.want, "\x00") {
			t.Fatalf("%q = %q, want %q", c.in, got, c.want)
		}
	}
	for _, bad := range []string{`SET k "unterminated`, `SET k \x`, `   `} {
		if _, err := parseCommandLine(bad); err == nil {
			t.Fatalf("%q should fail", bad)
		}
	}
}

func TestMultiExec(t *testing.T) {
	s := testSession(t)
	if res := run(t, s, "MULTI"); res.Rows[0][0] != "OK" {
		t.Fatalf("MULTI = %+v", res)
	}
	if res := run(t, s, "SET k 1"); res.Rows[0][0] != "QUEUED" {
		t.Fatalf("queued SET = %+v", res)
	}
	if res := run(t, s, "INCR k"); res.Rows[0][0] != "QUEUED" {
		t.Fatalf("queued INCR = %+v", res)
	}
	res := run(t, s, "EXEC")
	if len(res.Columns) != 3 || len(res.Rows) != 2 {
		t.Fatalf("EXEC = %+v", res)
	}
	if res.Rows[0][2] != "OK" || res.Rows[1][2] != int64(2) {
		t.Fatalf("EXEC rows = %+v", res.Rows)
	}
	if got := run(t, s, "GET k").Rows[0][0]; got != "2" {
		t.Fatalf("GET after EXEC = %v", got)
	}
}

func TestDBSwitch(t *testing.T) {
	s := testSession(t)
	run(t, s, "SET k zero")
	if err := s.UseSchema(context.Background(), "db3"); err != nil {
		t.Fatal(err)
	}
	if got := run(t, s, "GET k").Rows[0][0]; got != nil {
		t.Fatalf("db3 should be empty, got %v", got)
	}
	run(t, s, "SET k three")
	if err := s.UseSchema(context.Background(), "db0"); err != nil {
		t.Fatal(err)
	}
	if got := run(t, s, "GET k").Rows[0][0]; got != "zero" {
		t.Fatalf("db0 value = %v", got)
	}
}

func TestClusterOptions(t *testing.T) {
	s, err := openSession(engine.Profile{
		Kind: "redis", Host: "h1:7000,h2:7001", Protocol: "cluster",
	})
	if err != nil {
		t.Fatal(err)
	}
	rs := s.(*session)
	if len(rs.base.Addrs) != 2 || rs.base.Addrs[0] != "h1:7000" || rs.base.Addrs[1] != "h2:7001" {
		t.Fatalf("cluster addrs = %v", rs.base.Addrs)
	}
	if _, err := openSession(engine.Profile{Kind: "redis", Host: "h", Database: "2", Protocol: "cluster"}); err == nil {
		t.Fatal("cluster DB must be rejected")
	}
	if _, err := openSession(engine.Profile{Kind: "redis", Host: "h1,h2"}); err == nil {
		t.Fatal("standalone seed list must be rejected")
	}
	if _, err := openSession(engine.Profile{Kind: "redis", Host: "h", Protocol: "sentinel"}); err == nil {
		t.Fatal("sentinel without master must be rejected")
	}
}

// TestClusterIntegration 用真实测试集群验证 ClusterClient 的路由；没有设置
// DBG_REDIS_CLUSTER_ADDR 时跳过（CI 不需要 Redis）。
func TestClusterIntegration(t *testing.T) {
	addrs := os.Getenv("DBG_REDIS_CLUSTER_ADDR")
	if strings.TrimSpace(addrs) == "" {
		integration.SkipOrFail(t, "DBG_REDIS_CLUSTER_ADDR not set")
	}
	s, err := openSession(engine.Profile{
		Kind: "redis", Host: addrs, Protocol: "cluster",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Open(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	if _, err := s.RunStatement(ctx, `SET dbg:slice1 value`); err != nil {
		t.Fatal(err)
	}
	res, err := s.RunStatement(ctx, `GET dbg:slice1`)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 1 || res.Rows[0][0] != "value" {
		t.Fatalf("cluster GET = %+v", res)
	}
	if _, err := s.RunStatement(ctx, `DEL dbg:slice1`); err != nil {
		t.Fatal(err)
	}
}

func TestCommandRisk(t *testing.T) {
	s := testSession(t)
	for cmd, want := range map[string]string{
		"FLUSHALL":   "flush",
		"KEYS *":     "keys",
		"CONFIG SET": "config-write",
		"EVAL x 0":   "eval",
		"GET a":      "",
	} {
		risk := s.CheckCommand(context.Background(), cmd)
		got := ""
		if risk != nil {
			got = risk.Rule
		}
		if got != want {
			t.Fatalf("%q risk = %q, want %q", cmd, got, want)
		}
	}
}

func TestCommandCatalog(t *testing.T) {
	s := testSession(t)
	specs := s.Commands(context.Background())
	if len(specs) < 50 {
		t.Fatalf("catalog too small: %d", len(specs))
	}
	seen := map[string]bool{}
	for _, spec := range specs {
		if spec.Name == "" || spec.Name != strings.ToUpper(spec.Name) {
			t.Fatalf("bad command name %q", spec.Name)
		}
		if seen[spec.Name] {
			t.Fatalf("duplicate command %q", spec.Name)
		}
		seen[spec.Name] = true
	}
	if !seen["GET"] || !seen["SCAN"] || !seen["CONFIG"] {
		t.Fatalf("catalog missing core commands: %v", seen)
	}
}

func TestServerInfoAndSchemas(t *testing.T) {
	s := testSession(t)
	info, err := s.ServerInfo(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if info.Database != "db0" {
		t.Fatalf("database = %q", info.Database)
	}
	schemas, err := s.Schemas(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(schemas) != defaultDBs || schemas[0] != "db0" || schemas[15] != "db15" {
		t.Fatalf("schemas = %v", schemas)
	}
}

func TestCommandErrorPassThrough(t *testing.T) {
	s := testSession(t)
	_, err := s.RunStatement(context.Background(), "NOSUCHCOMMAND")
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "unknown command") {
		t.Fatalf("error = %v", err)
	}
}
