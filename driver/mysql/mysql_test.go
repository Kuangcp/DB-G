package mysql

import (
	"context"
	"database/sql"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"db-g/driver/internal/pagetest"
	"db-g/engine"
	"db-g/internal/integration"

	"github.com/go-sql-driver/mysql"
)

func TestOpenSessionBuildsConfig(t *testing.T) {
	s, err := openSession(engine.Profile{
		Kind: "mysql", Name: "n",
		Host: "db.example", Port: 3307, User: "root", Password: "p@ss/w", Database: "app",
	})
	if err != nil {
		t.Fatal(err)
	}
	sess := s.(*session)
	if sess.cfg.User != "root" || sess.cfg.Passwd != "p@ss/w" {
		t.Fatalf("creds: %+v", sess.cfg)
	}
	if sess.cfg.Addr != "db.example:3307" || sess.cfg.Net != "tcp" {
		t.Fatalf("addr: %q net: %q", sess.cfg.Addr, sess.cfg.Net)
	}
	if sess.cfg.DBName != "app" || !sess.cfg.MultiStatements || !sess.cfg.ParseTime {
		t.Fatalf("dbname=%q multi=%v parseTime=%v", sess.cfg.DBName, sess.cfg.MultiStatements, sess.cfg.ParseTime)
	}
	if sess.cfg.Params["charset"] != "utf8mb4" {
		t.Fatalf("params: %+v", sess.cfg.Params)
	}
	dsn := sess.cfg.FormatDSN()
	if dsn == "" {
		t.Fatal("FormatDSN empty")
	}
}

func TestIsQueryLikeMySQL(t *testing.T) {
	yes := []string{"SELECT 1", " with x", "\nEXPLAIN t", "show tables", "DESCRIBE t", "desc t", "VALUES (1)"}
	no := []string{"INSERT INTO t VALUES (1)", "update t set a=1", "delete from t", "CREATE TABLE a(b int)"}
	for _, q := range yes {
		if !isQueryLike(q) {
			t.Errorf("expected query-like: %q", q)
		}
	}
	for _, q := range no {
		if isQueryLike(q) {
			t.Errorf("expected exec-like: %q", q)
		}
	}
}

func TestObjectsErrors(t *testing.T) {
	s := &session{cfg: newTestConfig()}
	if _, err := s.ObjectsIn(context.Background(), "", engine.ObjectTable); err == nil {
		t.Fatal("want session not open")
	} else if ue, ok := engine.AsUserError(err); !ok || ue.Code != engine.ErrSessionClosed {
		t.Fatalf("want ErrSessionClosed, got %v", err)
	}
	db, err := sql.Open("mysql", "root@tcp(127.0.0.1:1)/")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s2 := &session{cfg: newTestConfig(), db: db}
	if _, err := s2.ObjectsIn(context.Background(), "", engine.ObjectTable); err == nil {
		t.Fatal("want no database selected")
	} else if ue, ok := engine.AsUserError(err); !ok || ue.Code != engine.ErrNoDatabaseSelected {
		t.Fatalf("want ErrNoDatabaseSelected, got %v", err)
	}
	s2.cfg.DBName = "app"
	if _, err := s2.ObjectsIn(context.Background(), "", engine.ObjectKind(99)); err == nil {
		t.Fatal("unknown kind must error")
	}
}

func TestMySQLIntegration(t *testing.T) {
	host := os.Getenv("DB_G_MYSQL_HOST")
	if host == "" {
		integration.SkipOrFail(t, "DB_G_MYSQL_HOST 未设置")
	}
	port := 3306
	if v := os.Getenv("DB_G_MYSQL_PORT"); v != "" {
		p, err := strconv.Atoi(v)
		if err != nil {
			t.Fatal(err)
		}
		port = p
	}
	s, err := openSession(engine.Profile{
		Kind: "mysql", Name: "it",
		Host: host, Port: port,
		User: os.Getenv("DB_G_MYSQL_USER"), Password: os.Getenv("DB_G_MYSQL_PASSWORD"),
		Database: os.Getenv("DB_G_MYSQL_DATABASE"),
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := s.Open(ctx); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	res, err := s.RunStatement(ctx, "SELECT 1 AS a")
	if err != nil {
		t.Fatal(err)
	}
	if res == nil || !res.IsQuery || len(res.Rows) != 1 {
		t.Fatalf("SELECT 1: %+v", res)
	}
	lister, ok := s.(engine.SchemaObjectLister)
	if !ok {
		t.Fatal("mysql session must implement engine.SchemaObjectLister")
	}
	if _, err := lister.ObjectsIn(ctx, "", engine.ObjectTable); err != nil {
		t.Fatalf("Objects: %v", err)
	}
}

func monitorMySQLProfile(t *testing.T) engine.Profile {
	t.Helper()
	host := os.Getenv("DB_G_MYSQL_HOST")
	if host == "" {
		integration.SkipOrFail(t, "DB_G_MYSQL_HOST 未设置")
	}
	port := 3306
	if v := os.Getenv("DB_G_MYSQL_PORT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			port = n
		}
	}
	return engine.Profile{Kind: "mysql", Name: "monitor-it",
		Host: host, Port: port,
		User: os.Getenv("DB_G_MYSQL_USER"), Password: os.Getenv("DB_G_MYSQL_PASSWORD"),
		Database: os.Getenv("DB_G_MYSQL_DATABASE")}
}

func TestMonitorIntegration(t *testing.T) {
	p := monitorMySQLProfile(t)
	mon, err := engine.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := mon.Open(t.Context()); err != nil {
		integration.SkipOrFailf(t, "mysql 不可用: %v", err)
	}
	defer mon.Close()
	snap, err := mon.(engine.Monitorer).MonitorSnapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if snap.Connections == nil || snap.Connections.Max <= 0 {
		t.Fatalf("connections = %+v", snap.Connections)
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
		_, err := victim.RunStatement(t.Context(), "SELECT SLEEP(30)")
		done <- err
	}()

	var target engine.QueryStat
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		snap, err = mon.(engine.Monitorer).MonitorSnapshot(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range snap.Queries {
			if strings.Contains(q.SQL, "SLEEP(30)") {
				target = q
			}
		}
		if target.ID != "" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if target.ID == "" {
		t.Fatal("SLEEP(30) query not visible in snapshot")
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

func newTestConfig() *mysql.Config {
	return mysql.NewConfig()
}

func TestColumnsRequiresOpenSession(t *testing.T) {
	s, err := openSession(engine.Profile{Kind: "mysql", Host: "h", Port: 3306, User: "u"})
	if err != nil {
		t.Fatal(err)
	}
	// 未 Open（或未选库）都必须报错，而不是返回空列表假装成功。
	if _, err := s.(engine.SchemaColumnLister).ColumnsIn(context.Background(), "", "users"); err == nil {
		t.Fatal("listing columns without an open session must fail")
	}
}

func TestBeginRequiresOpenSession(t *testing.T) {
	s, err := openSession(engine.Profile{Kind: "mysql", Host: "h", Port: 3306, User: "u"})
	if err != nil {
		t.Fatal(err)
	}
	tr, ok := s.(engine.Transactional)
	if !ok || !s.Caps().Has(engine.CapEditableResult) {
		t.Fatal("mysql must declare editable results")
	}
	if _, err := tr.Begin(context.Background()); err == nil {
		t.Fatal("Begin without an open session must fail")
	}
}

func TestOpenSessionMergesParams(t *testing.T) {
	s, err := openSession(engine.Profile{
		Kind: "mysql", Host: "db.example", Port: 3306, User: "root", Database: "app",
		Params: "tls=true&parseTime=false&charset=latin1",
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := s.(*session).cfg
	if cfg.Params["tls"] != "true" {
		t.Fatalf("tls: %v", cfg.Params)
	}
	if cfg.Params["charset"] != "latin1" {
		t.Fatalf("用户参数要覆盖默认 charset，got %v", cfg.Params)
	}
	dsn := cfg.FormatDSN()
	if !strings.Contains(dsn, "tls=true") || !strings.Contains(dsn, "charset=latin1") {
		t.Fatalf("dsn: %q", dsn)
	}
}

func TestOpenSessionBadParams(t *testing.T) {
	if _, err := openSession(engine.Profile{Kind: "mysql", Host: "h", Port: 3306, Params: "nope"}); err == nil {
		t.Fatal("bad params must fail")
	}
}

// TestQueryPageDoesNotDrain 回归：读满一页后必须取消查询再 Close。
// go-sql-driver 的 Rows.Close 会 skipRows 把剩余结果包全读完，大表下表现为
// 「执行 2ms、读取 3ms，总耗时 3s」，UI 进度停在页内的某个 64 的倍数。
func TestQueryPageDoesNotDrain(t *testing.T) {
	db, probe := pagetest.Open(5000)
	t.Cleanup(func() { _ = db.Close() })
	s := &session{db: db}
	ctx := engine.WithPageSize(context.Background(), 10)
	res, err := s.query(ctx, "SELECT id FROM t")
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

// TestQueryFullResultNotCanceled：结果不足一页时正常读完，不走取消路径。
func TestQueryFullResultNotCanceled(t *testing.T) {
	db, probe := pagetest.Open(5)
	t.Cleanup(func() { _ = db.Close() })
	s := &session{db: db}
	ctx := engine.WithPageSize(context.Background(), 10)
	res, err := s.query(ctx, "SELECT id FROM t")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 5 || res.HasMore {
		t.Fatalf("rows=%d hasMore=%v", len(res.Rows), res.HasMore)
	}
	if probe.CloseCanceled() {
		t.Fatal("结果已读完，不应该取消查询")
	}
}

func TestReadOnlySessionFlag(t *testing.T) {
	s, err := openSession(engine.Profile{Kind: "mysql", Host: "h", Port: 3306, User: "u", ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if !s.(*session).readOnly {
		t.Fatal("readOnly flag must reach the session")
	}
}
