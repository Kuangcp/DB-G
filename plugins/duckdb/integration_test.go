package main

import (
	"context"
	"os"
	"strings"
	"testing"

	"db-g/engine"
	"db-g/internal/integration"
	"db-g/plugin/protocol"
)

func openTestSession(t *testing.T) *duckSession {
	t.Helper()
	s, err := openDuckSession(protocol.Profile{DSN: ":memory:"})
	if err != nil {
		if libraryLoadFailed(err) {
			integration.SkipOrFailf(t, "DuckDB shared library unavailable: %v", err)
		}
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func mustRun(t *testing.T, s *duckSession, sql string) *protocol.QueryResult {
	t.Helper()
	res, err := s.run(context.Background(), sql, 500, 8<<20, 5000)
	if err != nil {
		t.Fatalf("run %q: %v", sql, err)
	}
	return res
}

func TestDuckDBIntegration(t *testing.T) {
	s := openTestSession(t)
	ctx := context.Background()
	for _, stmt := range []string{
		`CREATE TABLE main.parent (id BIGINT PRIMARY KEY, name VARCHAR NOT NULL)`,
		`CREATE TABLE main.child (id BIGINT PRIMARY KEY, parent_id BIGINT, note VARCHAR)`,
		`INSERT INTO main.parent VALUES (1, 'one'), (2, 'two')`,
		`INSERT INTO main.child VALUES (10, 1, 'a'), (11, 2, 'b')`,
		`CREATE VIEW main.parent_view AS SELECT * FROM main.parent`,
		`CREATE INDEX idx_parent_name ON main.parent(name)`,
		`CREATE SEQUENCE main.seq START 5`,
	} {
		mustRun(t, s, stmt)
	}

	ins := mustRun(t, s, `INSERT INTO main.parent VALUES (3, 'three')`)
	if ins.IsQuery || ins.Affected != 1 {
		t.Fatalf("insert = %+v", ins)
	}
	res := mustRun(t, s, `SELECT id, name FROM main.parent ORDER BY id`)
	if !res.IsQuery || len(res.Rows) != 3 {
		t.Fatalf("select = %+v", res)
	}
	row, err := protocol.DecodeRow(res.Rows[0])
	if err != nil || row[0] != int64(1) || row[1] != "one" {
		t.Fatalf("row = %#v, %v", row, err)
	}

	page, err := s.run(ctx, `SELECT id FROM main.parent ORDER BY id`, 1, 8<<20, 5000)
	if err != nil {
		t.Fatal(err)
	}
	if !page.HasMore || len(page.Rows) != 1 {
		t.Fatalf("page = %+v", page)
	}

	schemas, err := s.schemas(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(schemas, "main") || !contains(schemas, "information_schema") || !contains(schemas, "pg_catalog") {
		t.Fatalf("schemas = %v", schemas)
	}
	sysViews, err := s.objectsPage(ctx, "information_schema", engine.ObjectView, 0, 5)
	if err != nil || len(sysViews) == 0 {
		t.Fatalf("system views = %+v, %v", sysViews, err)
	}
	sysCounts, err := s.objectCounts(ctx, "information_schema")
	if err != nil || sysCounts["view"] == 0 {
		t.Fatalf("system counts = %v, %v", sysCounts, err)
	}
	sysCols, err := s.columns(ctx, "information_schema", "tables")
	if err != nil || len(sysCols) == 0 {
		t.Fatalf("system columns = %+v, %v", sysCols, err)
	}
	sysDDL, err := s.ddl(ctx, "information_schema", protocol.Object{Kind: "view", Name: "tables"})
	if err != nil || !strings.Contains(sysDDL, "CREATE") {
		t.Fatalf("system ddl = %q, %v", sysDDL, err)
	}
	if err := s.UseSchema(ctx, "information_schema"); err != nil {
		t.Fatal(err)
	}
	if active, err := s.ActiveSchema(ctx); err != nil || active != "information_schema" {
		t.Fatalf("system active = %q, %v", active, err)
	}
	if err := s.UseSchema(ctx, "main"); err != nil {
		t.Fatal(err)
	}
	if active, err := s.ActiveSchema(ctx); err != nil || active != "main" {
		t.Fatalf("active = %q, %v", active, err)
	}

	objs, err := s.objectsPage(ctx, "main", engine.ObjectTable, 0, 10)
	if err != nil || len(objs) != 2 {
		t.Fatalf("objects = %+v, %v", objs, err)
	}
	counts, err := s.objectCounts(ctx, "main")
	if err != nil || counts["table"] < 2 || counts["view"] != 1 || counts["index"] != 1 || counts["sequence"] != 1 {
		t.Fatalf("counts = %v, %v", counts, err)
	}
	cols, err := s.columns(ctx, "main", "parent")
	if err != nil || len(cols) != 2 || !cols[0].PrimaryKey {
		t.Fatalf("columns = %+v, %v", cols, err)
	}
	if !cols[0].PrimaryKey {
		t.Fatalf("primary key missing: %+v", cols)
	}
	idxs, err := s.indexes(ctx, "main", "parent")
	if err != nil || len(idxs) != 1 || len(idxs[0].Columns) != 1 || idxs[0].Columns[0] != "name" {
		t.Fatalf("indexes = %+v, %v", idxs, err)
	}
	ddl, err := s.ddl(ctx, "main", protocol.Object{Kind: "table", Name: "parent"})
	if err != nil || !strings.Contains(ddl, "CREATE TABLE") {
		t.Fatalf("ddl = %q, %v", ddl, err)
	}
	stats, err := s.stats(ctx, "main", engine.ObjectTable, "parent")
	if err != nil || stats.Rows == nil || stats.Columns == nil {
		t.Fatalf("stats = %+v, %v", stats, err)
	}
	mustRun(t, s, `SELECT nextval('main.seq')`)
	seqs, err := s.sequenceValues(ctx, "main")
	if err != nil || len(seqs) != 1 || seqs[0].Last != 5 || !strings.Contains(seqs[0].RestoreSQL, "RESTART WITH 6") {
		t.Fatalf("sequences = %+v, %v", seqs, err)
	}

	// DuckDB 的 FK 元数据由 duckdb_constraints 提供；只有 REFERENCES 声明时才有。
	mustRun(t, s, `CREATE TABLE main.fk_child (id BIGINT PRIMARY KEY, parent_id BIGINT REFERENCES main.parent(id))`)
	fks, err := s.foreignKeys(ctx, "main", "fk_child")
	if err != nil || len(fks) != 1 || fks[0].RefTable != "parent" || fks[0].RefColumn != "id" {
		t.Fatalf("fks = %+v, %v", fks, err)
	}

	plan, err := s.explain(ctx, `SELECT * FROM main.parent`, true, 5000)
	if err != nil || !plan.IsQuery || len(plan.Rows) == 0 {
		t.Fatalf("explain = %+v, %v", plan, err)
	}

	var colsSeen []string
	var streamRows int
	err = s.Stream(ctx, `SELECT id FROM main.parent ORDER BY id`,
		func(cols []string) error {
			colsSeen = cols
			return nil
		},
		func(row []any) error {
			streamRows++
			return nil
		})
	if err != nil || streamRows != 3 || len(colsSeen) != 1 {
		t.Fatalf("stream rows=%d cols=%v err=%v", streamRows, colsSeen, err)
	}
}

func TestBuildDSN(t *testing.T) {
	dsn, err := buildDSN("/tmp/a.duckdb", "threads=4&access_mode=READ_ONLY")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(dsn, "/tmp/a.duckdb?") ||
		!strings.Contains(dsn, "threads=4") ||
		!strings.Contains(dsn, "access_mode=READ_ONLY") ||
		!strings.Contains(dsn, "autoinstall_known_extensions=false") {
		t.Fatalf("dsn = %q", dsn)
	}
	if _, err := buildDSN("a?b", ""); err == nil {
		t.Fatal("path with ? must fail")
	}
}

func TestParseIndexColumns(t *testing.T) {
	cases := map[string]string{
		`CREATE INDEX i ON t (a, "b c")`: "a,b c",
		`CREATE INDEX i ON t (lower(a))`: "",
		`CREATE INDEX i ON t (a, b)`:     "a,b",
	}
	for sqlText, want := range cases {
		got := strings.Join(parseIndexColumns(sqlText), ",")
		if got != want {
			t.Fatalf("parseIndexColumns(%q) = %q, want %q", sqlText, got, want)
		}
	}
}

func TestDuckDBFileAndVersion(t *testing.T) {
	path := t.TempDir() + "/test.duckdb"
	s, err := openDuckSession(protocol.Profile{DSN: path})
	if err != nil {
		if libraryLoadFailed(err) {
			integration.SkipOrFailf(t, "DuckDB shared library unavailable: %v", err)
		}
		t.Fatal(err)
	}
	defer s.Close()
	info, err := s.ServerInfo(context.Background())
	if err != nil || info.Database != "test.duckdb" || info.Version == "" {
		t.Fatalf("info = %+v, %v", info, err)
	}
}

func contains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

func TestDuckDBEmptyFileInitializes(t *testing.T) {
	path := t.TempDir() + "/empty.duckdb"
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if fi, err := os.Stat(path); err != nil || fi.Size() != 0 {
		t.Fatalf("empty fixture: %v, %v", fi, err)
	}
	s, err := openDuckSession(protocol.Profile{DSN: path})
	if err != nil {
		if libraryLoadFailed(err) {
			integration.SkipOrFailf(t, "DuckDB shared library unavailable: %v", err)
		}
		t.Fatal(err)
	}
	_ = s.Close()
	s, err = openDuckSession(protocol.Profile{DSN: path})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.run(context.Background(), "CREATE TABLE main.empty_ok (id INTEGER)", 500, 8<<20, 5000); err != nil {
		t.Fatal(err)
	}
}
