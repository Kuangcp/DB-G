package postgres

import (
	"context"
	"net/url"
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
	s, err := openSession(engine.Profile{Kind: "postgres", Host: "db.example", Port: 5433, User: "u", Password: "p", Database: "app"})
	if err != nil {
		t.Fatal(err)
	}
	sess := s.(*session)
	if sess.dsn != "postgres://u:p@db.example:5433/app?application_name=db-g&sslmode=disable" {
		t.Fatalf("dsn: %q", sess.dsn)
	}
	if !s.Caps().Has(engine.CapEditableResult) || !s.Caps().Has(engine.CapColumns) {
		t.Fatalf("caps: %v", s.Caps())
	}
	if _, ok := s.(engine.Transactional); !ok {
		t.Fatal("postgres must support transactions")
	}
	if _, err := s.(engine.Transactional).Begin(context.Background()); err == nil {
		t.Fatal("Begin without an open session must fail")
	}
}

func TestPostgresIntegration(t *testing.T) {
	host := os.Getenv("DB_G_PG_HOST")
	if host == "" {
		integration.SkipOrFail(t, "DB_G_PG_HOST 未设置")
	}
	port := 5432
	if v := os.Getenv("DB_G_PG_PORT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			port = n
		}
	}
	s, err := engine.Open(engine.Profile{Kind: "postgres", Host: host, Port: port,
		User: os.Getenv("DB_G_PG_USER"), Password: os.Getenv("DB_G_PG_PASSWORD"), Database: os.Getenv("DB_G_PG_DATABASE")})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := s.Open(ctx); err != nil {
		integration.SkipOrFailf(t, "postgres 不可用: %v", err)
	}
	defer s.Close()
	if _, err := s.RunStatement(ctx, `CREATE TABLE IF NOT EXISTS pg_smoke (id INT PRIMARY KEY, name TEXT)`); err != nil {
		t.Fatalf("CreateTable: %v", err)
	}
	if _, err := s.RunStatement(ctx, `TRUNCATE pg_smoke`); err != nil {
		t.Fatalf("Truncate: %v", err)
	}
	if _, err := s.RunStatement(ctx, `INSERT INTO pg_smoke (id, name) VALUES (1, 'a')`); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	if _, err := s.RunStatement(ctx, `COMMENT ON TABLE pg_smoke IS 'smoke table'`); err != nil {
		t.Fatalf("Comment: %v", err)
	}
	objs, err := s.(engine.SchemaObjectLister).ObjectsIn(ctx, "public", engine.ObjectTable)
	if err != nil {
		t.Fatalf("ObjectsIn: %v", err)
	}
	foundComment := false
	for _, o := range objs {
		if o.Name == "pg_smoke" && o.Comment == "smoke table" {
			foundComment = true
		}
	}
	if !foundComment {
		t.Fatalf("table comment not loaded: %+v", objs)
	}
	if _, err := s.RunStatement(ctx, `CREATE INDEX IF NOT EXISTS pg_smoke_name_idx ON pg_smoke (name)`); err != nil {
		t.Fatalf("CreateIndex: %v", err)
	}
	indexes, err := s.(engine.SchemaObjectLister).ObjectsIn(ctx, "public", engine.ObjectIndex)
	if err != nil {
		t.Fatalf("indexes: %v", err)
	}
	foundIndex := false
	for _, o := range indexes {
		if o.Name == "pg_smoke_name_idx" {
			foundIndex = o.Owner == "pg_smoke"
		}
	}
	if !foundIndex {
		t.Fatalf("index owner not loaded: %+v", indexes)
	}
	indexDDL, err := s.(engine.SchemaObjectDDLer).ObjectDDLIn(ctx, "public", engine.DBObject{Kind: engine.ObjectIndex, Name: "pg_smoke_name_idx"})
	if err != nil {
		t.Fatalf("index DDL: %v", err)
	}
	if !strings.Contains(indexDDL, "CREATE INDEX") || !strings.Contains(indexDDL, "pg_smoke_name_idx") {
		t.Fatalf("index DDL = %q", indexDDL)
	}
	// 视图上的 INSTEAD OF 触发器：对象树按视图展开时靠 Owner 关联。
	for _, q := range []string{
		`CREATE OR REPLACE VIEW pg_smoke_view AS SELECT id, name FROM pg_smoke`,
		`CREATE OR REPLACE FUNCTION pg_smoke_view_trg() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NEW; END $$`,
		`DROP TRIGGER IF EXISTS pg_smoke_view_ins ON pg_smoke_view`,
		`CREATE TRIGGER pg_smoke_view_ins INSTEAD OF INSERT ON pg_smoke_view FOR EACH ROW EXECUTE FUNCTION pg_smoke_view_trg()`,
	} {
		if _, err := s.RunStatement(ctx, q); err != nil {
			t.Fatalf("view trigger setup: %v", err)
		}
	}
	triggers, err := s.(engine.SchemaObjectLister).ObjectsIn(ctx, "public", engine.ObjectTrigger)
	if err != nil {
		t.Fatalf("triggers: %v", err)
	}
	foundViewTrigger := false
	for _, o := range triggers {
		if o.Name == "pg_smoke_view_ins" && o.Owner == "pg_smoke_view" {
			foundViewTrigger = true
		}
	}
	if !foundViewTrigger {
		t.Fatalf("view trigger owner not loaded: %+v", triggers)
	}
	cols, err := s.(engine.SchemaColumnLister).ColumnsIn(ctx, "", "pg_smoke")
	if err != nil {
		t.Fatal(err)
	}
	foundPK := false
	for _, c := range cols {
		if c.Name == "id" && c.PrimaryKey {
			foundPK = true
		}
	}
	if !foundPK {
		t.Fatalf("pk not detected: %+v", cols)
	}

	// information_schema.columns.is_nullable 是 'YES'/'NO' 文本，驱动不会替我们转 bool；
	// 这里必须能取到 DDL，且 NOT NULL 不能丢也不能多。
	ddl, err := s.(engine.SchemaObjectDDLer).ObjectDDLIn(ctx, "public", engine.DBObject{Kind: engine.ObjectTable, Name: "pg_smoke"})
	if err != nil {
		t.Fatalf("ObjectDDLIn: %v", err)
	}
	idLine, nameLine := "", ""
	for _, line := range strings.Split(ddl, "\n") {
		switch {
		case strings.HasPrefix(strings.TrimSpace(line), `"id" `):
			idLine = line
		case strings.HasPrefix(strings.TrimSpace(line), `"name" `):
			nameLine = line
		}
	}
	if !strings.Contains(idLine, "NOT NULL") {
		t.Fatalf("id must be NOT NULL: %q\n%s", idLine, ddl)
	}
	if strings.Contains(nameLine, "NOT NULL") {
		t.Fatalf("name must stay nullable: %q\n%s", nameLine, ddl)
	}

	// 序列与物化视图：对象枚举、DDL 重建、物化视图的列与索引。
	if _, err := s.RunStatement(ctx, `CREATE SEQUENCE IF NOT EXISTS pg_smoke_seq START WITH 100 INCREMENT BY 5 CYCLE`); err != nil {
		t.Fatalf("CreateSequence: %v", err)
	}
	seqDDL, err := s.(engine.SchemaObjectDDLer).ObjectDDLIn(ctx, "public", engine.DBObject{Kind: engine.ObjectSequence, Name: "pg_smoke_seq"})
	if err != nil {
		t.Fatalf("sequence DDL: %v", err)
	}
	for _, want := range []string{"CREATE SEQUENCE", "START WITH 100", "INCREMENT BY 5", "CYCLE"} {
		if !strings.Contains(seqDDL, want) {
			t.Fatalf("sequence DDL missing %q: %s", want, seqDDL)
		}
	}
	if _, err := s.RunStatement(ctx, `CREATE MATERIALIZED VIEW IF NOT EXISTS pg_smoke_mv AS SELECT id, name FROM pg_smoke`); err != nil {
		t.Fatalf("CreateMatview: %v", err)
	}
	mvDDL, err := s.(engine.SchemaObjectDDLer).ObjectDDLIn(ctx, "public", engine.DBObject{Kind: engine.ObjectMaterializedView, Name: "pg_smoke_mv"})
	if err != nil {
		t.Fatalf("matview DDL: %v", err)
	}
	if !strings.Contains(mvDDL, `CREATE MATERIALIZED VIEW "public"."pg_smoke_mv" AS`) || !strings.Contains(mvDDL, "FROM pg_smoke") {
		t.Fatalf("matview DDL = %q", mvDDL)
	}
	mvCols, err := s.(engine.SchemaColumnLister).ColumnsIn(ctx, "public", "pg_smoke_mv")
	if err != nil || len(mvCols) != 2 || mvCols[0].Name != "id" || mvCols[1].Name != "name" {
		t.Fatalf("matview columns = %+v err=%v", mvCols, err)
	}
	if _, err := s.RunStatement(ctx, `CREATE UNIQUE INDEX IF NOT EXISTS pg_smoke_mv_id_idx ON pg_smoke_mv (id)`); err != nil {
		t.Fatalf("CreateMatviewIndex: %v", err)
	}
	mvIdx, err := s.(engine.SchemaIndexLister).IndexesIn(ctx, "public", "pg_smoke_mv")
	if err != nil || len(mvIdx) != 1 || mvIdx[0].Name != "pg_smoke_mv_id_idx" || !mvIdx[0].Unique {
		t.Fatalf("matview indexes = %+v err=%v", mvIdx, err)
	}
}

func monitorPGProfile(t *testing.T) engine.Profile {
	t.Helper()
	host := os.Getenv("DB_G_PG_HOST")
	if host == "" {
		integration.SkipOrFail(t, "DB_G_PG_HOST 未设置")
	}
	port := 5432
	if v := os.Getenv("DB_G_PG_PORT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			port = n
		}
	}
	return engine.Profile{Kind: "postgres", Host: host, Port: port,
		User: os.Getenv("DB_G_PG_USER"), Password: os.Getenv("DB_G_PG_PASSWORD"),
		Database: os.Getenv("DB_G_PG_DATABASE")}
}

func TestMonitorIntegration(t *testing.T) {
	p := monitorPGProfile(t)
	mon, err := engine.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := mon.Open(t.Context()); err != nil {
		integration.SkipOrFailf(t, "postgres 不可用: %v", err)
	}
	defer mon.Close()
	snap, err := mon.(engine.Monitorer).MonitorSnapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if snap.Connections == nil || snap.Connections.Max <= 0 {
		t.Fatalf("connections = %+v", snap.Connections)
	}

	// 第二个普通会话跑长查询；监控会话必须能看见并取消它。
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
		_, err := victim.RunStatement(t.Context(), "SELECT pg_sleep(30)")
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
			if strings.Contains(q.SQL, "pg_sleep") {
				target = q
			}
		}
		if target.ID != "" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if target.ID == "" {
		t.Fatal("pg_sleep query not visible in snapshot")
	}
	if err := mon.(engine.QueryKiller).KillQuery(t.Context(), target.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil && !strings.Contains(err.Error(), "cancel") {
			t.Fatalf("victim ended with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("victim did not stop after KillQuery")
	}
}

func TestOpenSessionMergesParams(t *testing.T) {
	s, err := openSession(engine.Profile{
		Kind: "postgres", Host: "db.example", Port: 5433, User: "u", Database: "app",
		Params: "sslmode=require&application_name=db-g",
	})
	if err != nil {
		t.Fatal(err)
	}
	dsn := s.(*session).dsn
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if got := u.Query().Get("sslmode"); got != "require" {
		t.Fatalf("用户的参数要覆盖默认的 sslmode=disable，got %q (%q)", got, dsn)
	}
	if got := u.Query().Get("application_name"); got != "db-g" {
		t.Fatalf("application_name: %q (%q)", got, dsn)
	}
}

func TestOpenSessionBadParams(t *testing.T) {
	if _, err := openSession(engine.Profile{Kind: "postgres", Host: "h", Port: 1, Params: "nope"}); err == nil {
		t.Fatal("bad params must fail")
	}
}

// TestPageDoesNotDrain 回归：读满一页后必须取消查询再 Close，否则 pgx 的
// ResultReader.Close 会把剩余结果一直读到 CommandComplete。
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

func TestReadOnlySessionFlag(t *testing.T) {
	s, err := openSession(engine.Profile{Kind: "postgres", Host: "h", Port: 5432, User: "u", Database: "app", ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if !s.(*session).readOnly {
		t.Fatal("readOnly flag must reach the session")
	}
}
