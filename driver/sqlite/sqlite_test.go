package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"db-g/engine"
)

func newMemSession(t *testing.T) engine.Session {
	t.Helper()
	s, err := engine.Open(engine.Profile{Kind: "sqlite", Name: "test", DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Open(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestRoundtrip(t *testing.T) {
	ctx := context.Background()
	s := newMemSession(t)

	res, err := s.RunStatement(ctx, "CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT)")
	if err != nil {
		t.Fatal(err)
	}
	if res.IsQuery || res.Affected != 0 {
		t.Fatalf("ddl result: %+v", res)
	}

	insert, err := s.RunStatement(ctx, "INSERT INTO users (name) VALUES ('alice'), ('bob'), ('carol')")
	if err != nil {
		t.Fatal(err)
	}
	if insert.Affected != 3 {
		t.Fatalf("affected = %d, want 3", insert.Affected)
	}

	q, err := s.RunStatement(ctx, "SELECT id, name FROM users ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	if !q.IsQuery || q.Truncated {
		t.Fatalf("flags: %+v", q)
	}
	if len(q.Columns) != 2 || q.Columns[0] != "id" || q.Columns[1] != "name" {
		t.Fatalf("columns: %v", q.Columns)
	}
	if len(q.Rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(q.Rows))
	}
	if q.Rows[1][0].(int64) != 2 || q.Rows[1][1].(string) != "bob" {
		t.Fatalf("row 1: %#v", q.Rows[1])
	}
	if q.Rows[2][1] != "carol" {
		t.Fatalf("row 2: %#v", q.Rows[2])
	}
}

func TestRowLimitAndTruncation(t *testing.T) {
	ctx := context.Background()
	s := newMemSession(t)
	if _, err := s.RunStatement(ctx, "CREATE TABLE big (i INTEGER)"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 601; i++ {
		if _, err := s.RunStatement(ctx, "INSERT INTO big (i) VALUES (1)"); err != nil {
			t.Fatal(err)
		}
	}
	q, err := s.RunStatement(ctx, "SELECT i FROM big")
	if err != nil {
		t.Fatal(err)
	}
	if len(q.Rows) != 500 {
		t.Fatalf("rows = %d, want 500", len(q.Rows))
	}
	if !q.HasMore || q.Truncated {
		t.Fatalf("601 rows: HasMore=%v Truncated=%v, want more and not truncated", q.HasMore, q.Truncated)
	}
	// 分页大小由 context 传入，驱动不再硬编码。
	ctx2 := engine.WithPageSize(context.Background(), 120)
	q, err = s.RunStatement(ctx2, "SELECT i FROM big")
	if err != nil {
		t.Fatal(err)
	}
	if len(q.Rows) != 120 || !q.HasMore {
		t.Fatalf("page size: rows=%d HasMore=%v", len(q.Rows), q.HasMore)
	}
}

func TestErrorStatement(t *testing.T) {
	s := newMemSession(t)
	if _, err := s.RunStatement(context.Background(), "SELECT * FROM missing"); err == nil {
		t.Fatal("missing table must error")
	}
}

func TestNotOpen(t *testing.T) {
	s, err := engine.Open(engine.Profile{Kind: "sqlite", DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RunStatement(context.Background(), "SELECT 1"); err == nil {
		t.Fatal("want session closed")
	} else if ue, ok := engine.AsUserError(err); !ok || ue.Code != engine.ErrSessionClosed {
		t.Fatalf("want ErrSessionClosed, got %v", err)
	}
}

func TestOpenMissingFile(t *testing.T) {
	s, err := engine.Open(engine.Profile{Kind: "sqlite", DSN: filepath.Join(t.TempDir(), "no", "x.db")})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Open(context.Background()); err == nil {
		t.Fatal("missing file must fail Open")
	}
}

func TestCancelBeforeRun(t *testing.T) {
	s := newMemSession(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.RunStatement(ctx, "SELECT 1"); err == nil {
		t.Fatal("canceled context must fail")
	}
}

func TestCancelRunning(t *testing.T) {
	s := newMemSession(t)
	if _, err := s.RunStatement(context.Background(), "CREATE TABLE n (i INTEGER)"); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	// 页大小必须远大于取消能赶上的行数：否则语句可能先读满一页（默认 500 行）
	// 正常返回，测试就变成了和调度器赌博。
	progressCtx := engine.WithProgress(context.Background(), func(p engine.QueryProgress) {
		if p.Rows > 0 {
			select {
			case <-started:
			default:
				close(started)
			}
		}
	})
	ctx, cancel := context.WithCancel(engine.WithPageSize(progressCtx, 1<<30))
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := s.RunStatement(ctx,
			"WITH RECURSIVE c(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM c WHERE i<2000000000) SELECT i FROM c")
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("statement never reported progress")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("canceled statement must return an error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("statement did not stop after cancel")
	}
}

func TestCancelWhileCutoff(t *testing.T) {
	// 读满一页时 break 不经过 rows.Next()；modernc 的 Rows 也可能已经把结果
	// 缓存好而不把取消写进 rows.Err()，所以取消必须在读循环里显式检查。
	s := newMemSession(t)
	var cancel context.CancelFunc
	base, cancel := context.WithCancel(context.Background())
	ctx := engine.WithProgress(base, func(p engine.QueryProgress) {
		if p.Rows > 0 {
			cancel()
		}
	})
	ctx = engine.WithPageSize(ctx, 10)
	_, err := s.RunStatement(ctx,
		"WITH RECURSIVE c(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM c WHERE i<2000000000) SELECT i FROM c")
	if err == nil {
		t.Fatal("canceled statement must return an error")
	}
}

func TestCellAndResultBudget(t *testing.T) {
	ctx := context.Background()
	budgetCtx := engine.WithResultBudget(ctx, 16)
	s := newMemSession(t)
	if _, err := s.RunStatement(ctx, "CREATE TABLE c (v TEXT)"); err != nil {
		t.Fatal(err)
	}
	huge := strings.Repeat("x", (1<<20)+100)
	if _, err := s.RunStatement(ctx, "INSERT INTO c (v) VALUES ('"+huge+"')"); err != nil {
		t.Fatal(err)
	}
	q, err := s.RunStatement(budgetCtx, "SELECT v FROM c")
	if err != nil {
		t.Fatal(err)
	}
	cell := q.Rows[0][0].(string)
	if len(cell) != 1<<20 {
		t.Fatalf("cell len = %d, want %d", len(cell), 1<<20)
	}
	if !q.Truncated {
		t.Fatal("oversize cell must mark Truncated")
	}

	mb := strings.Repeat("y", 1<<20)
	for i := 0; i < 17; i++ {
		if _, err := s.RunStatement(ctx, "INSERT INTO c (v) VALUES ('"+mb+"')"); err != nil {
			t.Fatal(err)
		}
	}
	q, err = s.RunStatement(budgetCtx, "SELECT v FROM c")
	if err != nil {
		t.Fatal(err)
	}
	if len(q.Rows) != 16 {
		t.Fatalf("rows = %d, want 16 (16×1MB values plus per-row overhead hit the 16MB budget)", len(q.Rows))
	}
	if !q.Truncated {
		t.Fatal("16MB budget must mark Truncated")
	}
}

// 全 NULL 列的值字节为 0；预算仍要按每格 any + 行头的固定开销停读，
// 否则宽表/大量 NULL 可以远超预算而完全不截断。
func TestResultBudgetCountsRowOverhead(t *testing.T) {
	s := newMemSession(t)
	ctx := engine.WithPageSize(context.Background(), 100_000)
	ctx = engine.WithResultBudget(ctx, 1)
	q, err := s.RunStatement(ctx,
		"WITH RECURSIVE c(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM c WHERE i<50000) SELECT NULL FROM c")
	if err != nil {
		t.Fatal(err)
	}
	want := (1 << 20) / engine.ResultRowCost(1)
	if !q.Truncated {
		t.Fatalf("1MB budget must truncate: rows=%d", len(q.Rows))
	}
	if len(q.Rows) < want-1 || len(q.Rows) > want+1 {
		t.Fatalf("rows = %d, want about %d (budget counts 40-byte row overhead)", len(q.Rows), want)
	}
}

func TestObjects(t *testing.T) {
	ctx := context.Background()
	s := newMemSession(t)
	lister, ok := s.(engine.SchemaObjectLister)
	if !ok {
		t.Fatal("sqlite session must implement engine.SchemaObjectLister")
	}
	if !s.Caps().Has(engine.CapObjects) {
		t.Fatal("sqlite Caps must include CapObjects")
	}
	stmts := []string{
		"CREATE TABLE a (id INTEGER)",
		"CREATE TABLE b (id INTEGER)",
		"CREATE VIEW v AS SELECT id FROM a",
		"CREATE INDEX ia ON a (id)",
		"CREATE TABLE seq (id INTEGER PRIMARY KEY AUTOINCREMENT)",
	}
	for _, q := range stmts {
		if _, err := s.RunStatement(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	tables, err := lister.ObjectsIn(ctx, "", engine.ObjectTable)
	if err != nil {
		t.Fatal(err)
	}
	if names := objectNames(tables); !equalStrings(names, []string{"a", "b", "seq"}) {
		t.Fatalf("tables = %v, want [a b seq]（sqlite_sequence 已被过滤）", names)
	}
	views, err := lister.ObjectsIn(ctx, "", engine.ObjectView)
	if err != nil {
		t.Fatal(err)
	}
	if names := objectNames(views); !equalStrings(names, []string{"v"}) {
		t.Fatalf("views = %v, want [v]", names)
	}
	indexes, err := lister.ObjectsIn(ctx, "", engine.ObjectIndex)
	if err != nil {
		t.Fatal(err)
	}
	if names := objectNames(indexes); !equalStrings(names, []string{"ia"}) {
		t.Fatalf("indexes = %v, want [ia]", names)
	}
}

func objectNames(objs []engine.DBObject) []string {
	out := make([]string, len(objs))
	for i, o := range objs {
		out[i] = o.Name
	}
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestColumns(t *testing.T) {
	ctx := context.Background()
	s := newMemSession(t)
	if _, err := s.RunStatement(ctx, `CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT NOT NULL, score REAL)`); err != nil {
		t.Fatal(err)
	}
	lister, ok := s.(engine.SchemaColumnLister)
	if !ok || !s.Caps().Has(engine.CapColumns) {
		t.Fatal("sqlite must list columns")
	}
	cols, err := lister.ColumnsIn(ctx, "", "users")
	if err != nil {
		t.Fatal(err)
	}
	if len(cols) != 3 {
		t.Fatalf("cols: %+v", cols)
	}
	if cols[0].Name != "id" || !cols[0].PrimaryKey || cols[0].Type == "" {
		t.Fatalf("pk column: %+v", cols[0])
	}
	if cols[1].Name != "name" || cols[1].Nullable {
		t.Fatalf("not-null column: %+v", cols[1])
	}
}

// 索引元数据：普通/唯一/主键/部分索引与排序方向。
func TestIndexes(t *testing.T) {
	ctx := context.Background()
	s := newMemSession(t)
	for _, q := range []string{
		`CREATE TABLE users (id TEXT PRIMARY KEY, name TEXT, age INTEGER)`,
		`CREATE UNIQUE INDEX idx_name ON users(name)`,
		`CREATE INDEX idx_age ON users(age DESC)`,
		`CREATE INDEX idx_partial ON users(name) WHERE age > 18`,
	} {
		if _, err := s.RunStatement(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	lister, ok := s.(engine.SchemaIndexLister)
	if !ok || !s.Caps().Has(engine.CapIndexes) {
		t.Fatal("sqlite must list indexes")
	}
	indexes, err := lister.IndexesIn(ctx, "", "users")
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]engine.Index{}
	for _, ix := range indexes {
		byName[ix.Name] = ix
	}
	if ix, ok := byName["idx_name"]; !ok || !ix.Unique || len(ix.Columns) != 1 || ix.Columns[0] != "name" {
		t.Fatalf("idx_name = %+v", ix)
	}
	if ix, ok := byName["idx_age"]; !ok || ix.Unique || len(ix.Columns) != 1 || ix.Columns[0] != "age DESC" {
		t.Fatalf("idx_age = %+v", ix)
	}
	if ix, ok := byName["idx_partial"]; !ok || ix.Predicate != "age > 18" {
		t.Fatalf("idx_partial = %+v", ix)
	}
	foundPK := false
	for _, ix := range indexes {
		if ix.Primary && ix.Unique && len(ix.Columns) == 1 && ix.Columns[0] == "id" {
			foundPK = true
		}
	}
	if !foundPK {
		t.Fatalf("primary index missing: %+v", indexes)
	}
}

func TestColumnsQuotesIdentifier(t *testing.T) {
	ctx := context.Background()
	s := newMemSession(t)
	if _, err := s.RunStatement(ctx, `CREATE TABLE "weird""name" (c TEXT)`); err != nil {
		t.Fatal(err)
	}
	cols, err := s.(engine.SchemaColumnLister).ColumnsIn(ctx, "", `weird"name`)
	if err != nil {
		t.Fatal(err)
	}
	if len(cols) != 1 || cols[0].Name != "c" {
		t.Fatalf("cols: %+v", cols)
	}
}

func TestColumnsUnknownTable(t *testing.T) {
	cols, err := newMemSession(t).(engine.SchemaColumnLister).ColumnsIn(context.Background(), "", "nope")
	if err != nil {
		t.Fatal("unknown table must not error:", err)
	}
	if len(cols) != 0 {
		t.Fatalf("cols: %+v", cols)
	}
}

func TestStreamRows(t *testing.T) {
	ctx := context.Background()
	s := newMemSession(t)
	if _, err := s.RunStatement(ctx, `CREATE TABLE t (id INTEGER, name TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RunStatement(ctx, `INSERT INTO t (id, name) VALUES (1,'a'),(2,'b'),(3,'c')`); err != nil {
		t.Fatal(err)
	}
	streamer, ok := s.(engine.RowStreamer)
	if !ok {
		t.Fatal("sqlite must stream rows")
	}
	var cols []string
	var rows [][]any
	err := streamer.Stream(ctx, "SELECT id, name FROM t ORDER BY id",
		func(c []string) error { cols = c; return nil },
		func(row []any) error {
			cp := append([]any(nil), row...)
			rows = append(rows, cp)
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	if len(cols) != 2 || cols[1] != "name" {
		t.Fatalf("cols: %v", cols)
	}
	if len(rows) != 3 || rows[2][1] != "c" {
		t.Fatalf("rows: %v", rows)
	}
	// 回调报错要中止并返回该错误
	sentinel := errors.New("stop")
	err = streamer.Stream(ctx, "SELECT id FROM t", nil, func([]any) error { return sentinel })
	if !errors.Is(err, sentinel) {
		t.Fatalf("callback error must propagate: %v", err)
	}
}

func TestObjectDDL(t *testing.T) {
	ctx := context.Background()
	s := newMemSession(t)
	if _, err := s.RunStatement(ctx, `CREATE TABLE ddl_t (id INTEGER PRIMARY KEY, name TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RunStatement(ctx, `CREATE VIEW ddl_v AS SELECT id FROM ddl_t`); err != nil {
		t.Fatal(err)
	}
	lister, ok := s.(engine.SchemaObjectDDLer)
	if !ok || !s.Caps().Has(engine.CapObjectDDL) {
		t.Fatal("sqlite must provide DDL")
	}
	ddl, err := lister.ObjectDDLIn(ctx, "", engine.DBObject{Kind: engine.ObjectTable, Name: "ddl_t"})
	if err != nil || !strings.HasPrefix(strings.ToUpper(ddl), "CREATE TABLE") {
		t.Fatalf("table ddl: %q err=%v", ddl, err)
	}
	ddl, err = lister.ObjectDDLIn(ctx, "", engine.DBObject{Kind: engine.ObjectView, Name: "ddl_v"})
	if err != nil || !strings.Contains(strings.ToUpper(ddl), "CREATE VIEW") {
		t.Fatalf("view ddl: %q err=%v", ddl, err)
	}
	// Ctrl+Q 不认识类型时按表来问，也要能落到视图上。
	ddl, err = lister.ObjectDDLIn(ctx, "", engine.DBObject{Kind: engine.ObjectTable, Name: "ddl_v"})
	if err != nil || !strings.Contains(strings.ToUpper(ddl), "CREATE VIEW") {
		t.Fatalf("view ddl via table kind: %q err=%v", ddl, err)
	}
	if _, err := lister.ObjectDDLIn(ctx, "", engine.DBObject{Kind: engine.ObjectTable, Name: "nope"}); err == nil {
		t.Fatal("missing object must error")
	}
}

func TestTransactionalCommitAndRollback(t *testing.T) {
	ctx := context.Background()
	s := newMemSession(t)
	if _, err := s.RunStatement(ctx, `CREATE TABLE tx_t (id INTEGER PRIMARY KEY, name TEXT)`); err != nil {
		t.Fatal(err)
	}
	tr, ok := s.(engine.Transactional)
	if !ok || !s.Caps().Has(engine.CapEditableResult) {
		t.Fatal("sqlite must support transactions")
	}
	// 提交可见
	tx, err := tr.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	n, err := tx.Exec(ctx, `INSERT INTO tx_t (id, name) VALUES (?, ?)`, 1, "a")
	if err != nil || n != 1 {
		t.Fatalf("exec: n=%d err=%v", n, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if r, err := s.RunStatement(ctx, `SELECT count(*) FROM tx_t`); err != nil || r.Rows[0][0] != int64(1) {
		t.Fatalf("committed row missing: %+v", r)
	}
	// 回滚不可见
	tx, err = tr.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO tx_t (id, name) VALUES (?, ?)`, 2, "b"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if r, err := s.RunStatement(ctx, `SELECT count(*) FROM tx_t`); err != nil || r.Rows[0][0] != int64(1) {
		t.Fatalf("rolled back row visible: %+v", r)
	}
	// 影响行数要如实返回
	tx, err = tr.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if n, err := tx.Exec(ctx, `UPDATE tx_t SET name = ? WHERE id = ?`, "z", 999); err != nil || n != 0 {
		t.Fatalf("no-match update: n=%d err=%v", n, err)
	}
}

func TestObjectCountsAndPages(t *testing.T) {
	ctx := context.Background()
	s := newMemSession(t)
	for _, q := range []string{
		"CREATE TABLE a (id INTEGER)",
		"CREATE TABLE b (id INTEGER)",
		"CREATE TABLE c (id INTEGER)",
		"CREATE VIEW v AS SELECT 1 AS id",
		"CREATE INDEX idx_a ON a(id)",
	} {
		if _, err := s.RunStatement(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	counter, ok := s.(engine.ObjectCounter)
	if !ok {
		t.Fatal("sqlite must implement ObjectCounter")
	}
	counts, err := counter.ObjectCounts(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if counts[engine.ObjectTable] != 3 || counts[engine.ObjectView] != 1 || counts[engine.ObjectIndex] != 1 {
		t.Fatalf("counts: %+v", counts)
	}
	pager, ok := s.(engine.PagedObjectLister)
	if !ok {
		t.Fatal("sqlite must implement PagedObjectLister")
	}
	page, err := pager.ObjectsPage(ctx, "", engine.ObjectTable, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 1 || page[0].Name != "b" {
		t.Fatalf("page: %+v", page)
	}
}

func TestServerInfo(t *testing.T) {
	ctx := context.Background()
	s, err := engine.Open(engine.Profile{Kind: "sqlite", Name: "info", DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Open(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	info, err := s.(engine.ServerInfoer).ServerInfo(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if info.Database != ":memory:" {
		t.Fatalf("database = %q", info.Database)
	}
	if !strings.HasPrefix(info.Version, "3.") {
		t.Fatalf("version = %q", info.Version)
	}
}

func TestQueryReportsProgress(t *testing.T) {
	s := newMemSession(t)
	var last engine.QueryProgress
	calls := 0
	ctx := engine.WithProgress(context.Background(), func(p engine.QueryProgress) {
		last, calls = p, calls+1
	})
	res, err := s.RunStatement(ctx,
		`WITH RECURSIVE x(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM x WHERE n < 200)
		 SELECT n, printf('%050d', n) FROM x`)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 200 {
		t.Fatalf("rows: %d", len(res.Rows))
	}
	if calls == 0 || last.Rows == 0 || last.Bytes == 0 {
		t.Fatalf("progress not reported: calls=%d last=%+v", calls, last)
	}
}

func TestQueryReportsTimings(t *testing.T) {
	s := newMemSession(t)
	ctx := context.Background()
	if _, err := s.RunStatement(ctx, "CREATE TABLE t (id INTEGER)"); err != nil {
		t.Fatal(err)
	}
	res, err := s.RunStatement(ctx, "SELECT 1")
	if err != nil {
		t.Fatal(err)
	}
	if res.ExecDuration <= 0 {
		t.Fatalf("exec duration: %v", res.ExecDuration)
	}
	if res.FetchDuration < 0 {
		t.Fatalf("fetch duration: %v", res.FetchDuration)
	}
	ddl, err := s.RunStatement(ctx, "CREATE TABLE t2 (id INTEGER)")
	if err != nil || ddl.ExecDuration <= 0 {
		t.Fatalf("ddl timing: %+v %v", ddl, err)
	}
}

func TestQueryColumnTypes(t *testing.T) {
	ctx := context.Background()
	s := newMemSession(t)
	if _, err := s.RunStatement(ctx, `CREATE TABLE times (d DATE, dt DATETIME, tm TIME)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RunStatement(ctx, `INSERT INTO times VALUES ('2030-11-11', '2030-11-11 18:28:47.123', '18:28:47.123')`); err != nil {
		t.Fatal(err)
	}
	res, err := s.RunStatement(ctx, `SELECT d, dt, tm FROM times`)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.ColumnTypes) != 3 {
		t.Fatalf("column types = %+v", res.ColumnTypes)
	}
	for i, want := range []string{"DATE", "DATETIME", "TIME"} {
		if !strings.EqualFold(strings.TrimSpace(res.ColumnTypes[i]), want) {
			t.Fatalf("column %d type = %q, want %q", i, res.ColumnTypes[i], want)
		}
	}
}

func TestTriggerObjectsAndDDL(t *testing.T) {
	ctx := context.Background()
	s := newMemSession(t)
	if _, err := s.RunStatement(ctx, `CREATE TABLE trig_t (id INTEGER PRIMARY KEY, n INTEGER)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RunStatement(ctx, `CREATE TRIGGER trig_t_ai AFTER INSERT ON trig_t BEGIN UPDATE trig_t SET n = new.n + 1 WHERE id = new.id; END`); err != nil {
		t.Fatal(err)
	}
	counts, err := s.(engine.ObjectCounter).ObjectCounts(ctx, "")
	if err != nil || counts[engine.ObjectTrigger] != 1 {
		t.Fatalf("trigger counts = %+v err=%v", counts, err)
	}
	objs, err := s.(engine.SchemaObjectLister).ObjectsIn(ctx, "", engine.ObjectTrigger)
	if err != nil || len(objs) != 1 || objs[0].Name != "trig_t_ai" {
		t.Fatalf("triggers = %+v err=%v", objs, err)
	}
	ddl, err := s.(engine.SchemaObjectDDLer).ObjectDDLIn(ctx, "", engine.DBObject{Kind: engine.ObjectTrigger, Name: "trig_t_ai"})
	if err != nil || !strings.Contains(strings.ToUpper(ddl), "CREATE TRIGGER") {
		t.Fatalf("trigger ddl = %q err=%v", ddl, err)
	}
}

func TestReadOnlySessionRejectsWrites(t *testing.T) {
	ctx := context.Background()
	s, err := engine.Open(engine.Profile{Kind: "sqlite", Name: "ro", DSN: ":memory:", ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Open(ctx); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.RunStatement(ctx, "CREATE TABLE t (id INTEGER)"); err == nil {
		t.Fatal("CREATE must fail in a read-only session")
	}
	res, err := s.RunStatement(ctx, "SELECT 42 AS answer")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 1 || res.Rows[0][0] != int64(42) {
		t.Fatalf("rows = %#v", res.Rows)
	}
}
