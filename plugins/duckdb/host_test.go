package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"db-g/ai/plan"
	"db-g/engine"
	"db-g/plugin"
)

// TestHostToDuckDBPlugin 走完整链路：宿主启动真实插件进程、JSONL 握手、DuckDB
// 会话、目录/计划/流式包装器。没有共享库时跳过（openTestSession 负责判断）。
func TestHostToDuckDBPlugin(t *testing.T) {
	check := openTestSession(t)
	_ = check.Close()

	root := t.TempDir()
	version := pluginVersion
	dir := filepath.Join(root, "io.db-g.duckdb", version)
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	exe := "db-g-plugin-duckdb"
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	build := exec.Command("go", "build", "-o", filepath.Join(dir, "bin", exe), ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build plugin: %v\n%s", err, out)
	}
	manifest := plugin.Manifest{
		ManifestVersion: plugin.ManifestVersion,
		ID:              "io.db-g.duckdb",
		Name:            "DuckDB",
		Version:         version,
		Protocol:        1,
		Engines:         plugin.Engines{DBG: ">=1.0.0"},
		Entrypoint:      "bin/" + exe,
		Kinds: []plugin.KindSpec{{
			Kind: "duckdb", Label: "DuckDB", Order: 12, Quote: "double",
			LocalFile: true, AllowMissingFile: true, DSNOptions: true, NoDatabase: true,
			ObjectTypes: []string{"table", "view", "index", "sequence"},
			Caps: []string{
				"objects", "columns", "indexes", "fetch-more", "object-ddl",
				"object-stats", "foreign-keys", "explain", "explain-analyze",
				"server-info", "stream", "editable-result",
			},
			Profile: "relational-explain-stream-tx", Dump: true,
		}},
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}

	m := plugin.NewManager(plugin.Options{
		CoreVersion:  "1.0.0",
		StartTimeout: 5 * time.Second,
		IdleTimeout:  time.Minute,
		Logf: func(level, msg string, kv ...any) {
			t.Logf("%s %s %v", level, msg, kv)
		},
	})
	t.Cleanup(m.Close)
	if err := m.Load(root); err != nil {
		t.Fatal(err)
	}
	if err := m.RegisterAll(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.RemoveExternal("duckdb") })

	sess, err := engine.Open(engine.Profile{Kind: "duckdb", Name: "duckdb-test", DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := sess.Open(ctx); err != nil {
		t.Fatal(err)
	}
	defer sess.Close()

	for _, stmt := range []string{
		`CREATE TABLE main.users (id BIGINT PRIMARY KEY, name VARCHAR)`,
		`INSERT INTO main.users VALUES (1, 'alice'), (2, 'bob')`,
		`CREATE VIEW main.users_view AS SELECT * FROM main.users`,
		`CREATE INDEX idx_users_name ON main.users(name)`,
		`CREATE SEQUENCE main.users_seq START 10`,
	} {
		if _, err := sess.RunStatement(ctx, stmt); err != nil {
			t.Fatalf("run %q: %v", stmt, err)
		}
	}
	if !sess.Caps().Has(engine.CapEditableResult) {
		t.Fatal("editable-result capability missing")
	}
	txer, ok := sess.(engine.Transactional)
	if !ok {
		t.Fatal("Transactional missing")
	}
	tx, err := txer.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	n, err := tx.Exec(ctx, `UPDATE main.users SET name = ? WHERE id = ?`, "alice-updated", 1)
	if err != nil || n != 1 {
		t.Fatalf("update affected=%d err=%v", n, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	tx, err = txer.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO main.users VALUES (?, ?)`, 3, "carol"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	after, err := sess.RunStatement(ctx, `SELECT id, name FROM main.users ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Rows) != 2 || after.Rows[0][1] != "alice-updated" {
		t.Fatalf("after tx rows = %+v", after.Rows)
	}

	res, err := sess.RunStatement(engine.WithPageSize(ctx, 1), `SELECT id, name FROM main.users ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsQuery || !res.HasMore || len(res.Rows) != 1 || res.Rows[0][1] != "alice-updated" {
		t.Fatalf("query = %+v", res)
	}

	lister, ok := sess.(engine.SchemaLister)
	if !ok {
		t.Fatal("SchemaLister missing")
	}
	schemas, err := lister.Schemas(ctx)
	if err != nil || !contains(schemas, "main") {
		t.Fatalf("schemas = %v, %v", schemas, err)
	}
	objects, ok := sess.(engine.PagedObjectLister)
	if !ok {
		t.Fatal("PagedObjectLister missing")
	}
	page, err := objects.ObjectsPage(ctx, "main", engine.ObjectTable, 0, 10)
	if err != nil || len(page) != 1 || page[0].Name != "users" {
		t.Fatalf("objects = %+v, %v", page, err)
	}
	columns, ok := sess.(engine.SchemaColumnLister)
	if !ok {
		t.Fatal("SchemaColumnLister missing")
	}
	cols, err := columns.ColumnsIn(ctx, "main", "users")
	if err != nil || len(cols) != 2 || !cols[0].PrimaryKey {
		t.Fatalf("columns = %+v, %v", cols, err)
	}
	indexes, ok := sess.(engine.SchemaIndexLister)
	if !ok {
		t.Fatal("SchemaIndexLister missing")
	}
	idxs, err := indexes.IndexesIn(ctx, "main", "users")
	if err != nil || len(idxs) != 1 || idxs[0].Columns[0] != "name" {
		t.Fatalf("indexes = %+v, %v", idxs, err)
	}
	ddl, ok := sess.(engine.SchemaObjectDDLer)
	if !ok {
		t.Fatal("SchemaObjectDDLer missing")
	}
	text, err := ddl.ObjectDDLIn(ctx, "main", engine.DBObject{Kind: engine.ObjectTable, Name: "users"})
	if err != nil || !strings.Contains(text, "CREATE TABLE") {
		t.Fatalf("ddl = %q, %v", text, err)
	}
	stats, ok := sess.(engine.SchemaObjectStatter)
	if !ok {
		t.Fatal("SchemaObjectStatter missing")
	}
	st, err := stats.ObjectStatsIn(ctx, "main", engine.ObjectTable, "users")
	if err != nil || st.Rows == nil || st.Columns == nil {
		t.Fatalf("stats = %+v, %v", st, err)
	}
	explainer, ok := sess.(engine.PlanExplainer)
	if !ok {
		t.Fatal("PlanExplainer missing")
	}
	execPlan, err := explainer.Explain(ctx, `SELECT * FROM main.users`, engine.ExplainOptions{Analyze: true})
	if err != nil || !execPlan.IsQuery || len(execPlan.Rows) == 0 {
		t.Fatalf("plan = %+v, %v", execPlan, err)
	}
	if nodes, perr := plan.Parse("duckdb", execPlan.Columns, execPlan.Rows); perr != nil || len(nodes) == 0 {
		t.Fatalf("parse plan: %+v, %v (%+v)", nodes, perr, execPlan.Columns)
	}
	streamer, ok := sess.(engine.RowStreamer)
	if !ok {
		t.Fatal("RowStreamer missing")
	}
	var rows int
	err = streamer.Stream(ctx, `SELECT id FROM main.users ORDER BY id`, nil, func(row []any) error {
		rows++
		return nil
	})
	if err != nil || rows != 2 {
		t.Fatalf("stream rows=%d err=%v", rows, err)
	}
}
