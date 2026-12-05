package app_test

import (
	"context"
	"testing"

	"db-g/app"
	"db-g/engine"

	_ "db-g/driver/sqlite"
)

func openEditSession(t *testing.T) engine.Session {
	t.Helper()
	s, err := engine.Open(engine.Profile{Kind: "sqlite", Name: "t", DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Open(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func tableColumns(t *testing.T, s engine.Session, table string) []app.ColumnInfo {
	t.Helper()
	lister := s.(engine.SchemaColumnLister)
	cols, err := lister.ColumnsIn(context.Background(), "", table)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]app.ColumnInfo, len(cols))
	for i, c := range cols {
		out[i] = app.ColumnInfo{Name: c.Name, Type: c.Type, PrimaryKey: c.PrimaryKey}
	}
	return out
}

func rowsOf(t *testing.T, s engine.Session, sql string) [][]any {
	t.Helper()
	r, err := s.RunStatement(context.Background(), sql)
	if err != nil {
		t.Fatal(err)
	}
	return r.Rows
}

func TestCommitEditsAgainstSQLite(t *testing.T) {
	ctx := context.Background()
	s := openEditSession(t)
	if _, err := s.RunStatement(ctx, `CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT, score REAL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RunStatement(ctx, `INSERT INTO users (id, name, score) VALUES (1,'alice',1.5),(2,'bob',NULL)`); err != nil {
		t.Fatal(err)
	}
	plan, err := app.BuildEditPlan("sqlite", "users", []string{"id", "name", "score"}, tableColumns(t, s, "users"))
	if err != nil {
		t.Fatal(err)
	}
	rows := rowsOf(t, s, `SELECT id, name, score FROM users ORDER BY id`)

	e := app.NewEditSet()
	e.SetCell(0, 1, "alice2") // 改值
	e.SetCell(1, 2, 9.9)      // NULL → 值
	ins := e.AddInsert()
	e.Inserts[ins][0] = int64(3)
	e.Inserts[ins][1] = "carol"
	e.MarkDeleted(1) // bob 行：先改 score 再删，改格应以删为准

	ops, err := e.BuildOps(plan, rows)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.(engine.Transactional).Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.ApplyOps(ctx, tx, ops); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	got := rowsOf(t, s, `SELECT id, name, score FROM users ORDER BY id`)
	if len(got) != 2 {
		t.Fatalf("rows: %v", got)
	}
	if got[0][1] != "alice2" || got[1][1] != "carol" {
		t.Fatalf("values: %v", got)
	}
}

func TestApplyOpsRollsBackOnConstraint(t *testing.T) {
	ctx := context.Background()
	s := openEditSession(t)
	if _, err := s.RunStatement(ctx, `CREATE TABLE u (id INTEGER PRIMARY KEY, name TEXT UNIQUE)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RunStatement(ctx, `INSERT INTO u (id, name) VALUES (1,'a'),(2,'b')`); err != nil {
		t.Fatal(err)
	}
	plan, err := app.BuildEditPlan("sqlite", "u", []string{"id", "name"}, tableColumns(t, s, "u"))
	if err != nil {
		t.Fatal(err)
	}
	rows := rowsOf(t, s, `SELECT id, name FROM u ORDER BY id`)
	e := app.NewEditSet()
	e.SetCell(0, 1, "b") // 与第 2 行冲突 → UNIQUE 失败
	ops, err := e.BuildOps(plan, rows)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.(engine.Transactional).Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.ApplyOps(ctx, tx, ops); err == nil {
		t.Fatal("conflicting update must fail")
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	got := rowsOf(t, s, `SELECT id, name FROM u ORDER BY id`)
	if got[0][1] != "a" || got[1][1] != "b" {
		t.Fatalf("rollback failed: %v", got)
	}
}

// 结果区编辑写回时按列声明类型绑定参数：TEXT 列里的输入 "123" 必须是字符串，
// 不能变成数字（否则 SQL/驱动会按数字比较或报类型错误）。
func TestCommitCoercesValuesByColumnType(t *testing.T) {
	ctx := context.Background()
	s := openEditSession(t)
	if _, err := s.RunStatement(ctx, `CREATE TABLE foo (id INTEGER NOT NULL PRIMARY KEY, name TEXT,
		qty INTEGER, price REAL, active BOOLEAN, created DATETIME)`); err != nil {
		t.Fatal(err)
	}
	plan, err := app.BuildEditPlan("sqlite", "foo",
		[]string{"id", "name", "qty", "price", "active", "created"}, tableColumns(t, s, "foo"))
	if err != nil {
		t.Fatal(err)
	}
	rows := rowsOf(t, s, `SELECT id, name, qty, price, active, created FROM foo`)

	e := app.NewEditSet()
	ins := e.AddInsert()
	e.Inserts[ins][0] = int64(1)
	e.Inserts[ins][1] = "123" // TEXT：保持字符串
	e.Inserts[ins][2] = "42"  // INTEGER：数字
	e.Inserts[ins][3] = "1.5" // REAL：浮点
	e.Inserts[ins][4] = "true"
	e.Inserts[ins][5] = "2026-12-04 12:02:34"

	ops, err := e.BuildOps(plan, rows)
	if err != nil {
		t.Fatal(err)
	}
	if len(ops) != 1 {
		t.Fatalf("ops = %+v", ops)
	}
	want := []any{int64(1), "123", int64(42), 1.5, true, "2026-12-04 12:02:34"}
	for i, w := range want {
		if ops[0].Args[i] != w {
			t.Fatalf("arg %d = %#v (%T), want %#v (%T)", i, ops[0].Args[i], ops[0].Args[i], w, w)
		}
	}

	tx, err := s.(engine.Transactional).Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.ApplyOps(ctx, tx, ops); err != nil {
		_ = tx.Rollback()
		t.Fatalf("apply: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	got := rowsOf(t, s, `SELECT id, name, qty, price, active, created FROM foo`)
	if len(got) != 1 {
		t.Fatalf("rows = %+v", got)
	}
	row := got[0]
	var name string
	switch v := row[1].(type) {
	case string:
		name = v
	case []byte:
		name = string(v)
	default:
		t.Fatalf("name type = %T", row[1])
	}
	if name != "123" {
		t.Fatalf("name = %q", name)
	}
	if row[2] != int64(42) {
		t.Fatalf("qty = %#v (%T)", row[2], row[2])
	}
}

// UPDATE 也按列类型转换；NULL 写进 NOT NULL 列在预览阶段就报错。
func TestUpdateCoercesAndRejectsNotNull(t *testing.T) {
	ctx := context.Background()
	s := openEditSession(t)
	if _, err := s.RunStatement(ctx, `CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT NOT NULL, n INTEGER)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RunStatement(ctx, `INSERT INTO t VALUES (1, 'a', 1)`); err != nil {
		t.Fatal(err)
	}
	plan, err := app.BuildEditPlan("sqlite", "t", []string{"id", "name", "n"}, tableColumns(t, s, "t"))
	if err != nil {
		t.Fatal(err)
	}
	rows := rowsOf(t, s, `SELECT id, name, n FROM t`)

	e := app.NewEditSet()
	e.SetCell(0, 2, "77")
	ops, err := e.BuildOps(plan, rows)
	if err != nil {
		t.Fatal(err)
	}
	if ops[0].Args[0] != int64(77) {
		t.Fatalf("update arg = %#v (%T)", ops[0].Args[0], ops[0].Args[0])
	}

	e2 := app.NewEditSet()
	e2.SetCell(0, 1, nil)
	if _, err := e2.BuildOps(plan, rows); err == nil {
		t.Fatal("NULL into NOT NULL column must be rejected up front")
	}
}
