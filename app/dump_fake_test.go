package app_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"db-g/app"
	"db-g/engine"
)

// 测试注册假驱动：app 测试包不链接真实 MySQL/PostgreSQL 驱动，避免
// ProbeConn 依赖它们默认端口的行为被测试顺序影响。
func init() {
	engine.Register("postgres", engine.DriverMeta{
		Dump: true,
		ObjectTypes: []engine.ObjectType{
			{Kind: engine.ObjectSequence, DDL: true},
			{Kind: engine.ObjectTable, DDL: true},
			{Kind: engine.ObjectIndex, DDL: true},
			{Kind: engine.ObjectTrigger, DDL: true},
		},
	}, func(engine.Profile) (engine.Session, error) { return nil, errors.New("test driver") })
	engine.Register("mysql", engine.DriverMeta{
		Dump: true, TableDDLIncludesIndexes: true,
		ObjectTypes: []engine.ObjectType{
			{Kind: engine.ObjectTable, DDL: true},
			{Kind: engine.ObjectIndex, DDL: true},
			{Kind: engine.ObjectTrigger, DDL: true},
		},
	}, func(engine.Profile) (engine.Session, error) { return nil, errors.New("test driver") })
}

type fakeDumpSession struct {
	objects map[engine.ObjectKind][]engine.DBObject
	ddl     map[string]string
	cols    []engine.Column
	rows    [][]any
	seq     []engine.SequenceValue
}

func (f *fakeDumpSession) Open(context.Context) error { return nil }
func (f *fakeDumpSession) Close() error               { return nil }
func (f *fakeDumpSession) Caps() engine.Capabilities  { return engine.CapObjects | engine.CapObjectDDL }
func (f *fakeDumpSession) RunStatement(context.Context, string) (*engine.QueryResult, error) {
	return &engine.QueryResult{}, nil
}
func (f *fakeDumpSession) ObjectsIn(_ context.Context, _ string, kind engine.ObjectKind) ([]engine.DBObject, error) {
	return f.objects[kind], nil
}
func (f *fakeDumpSession) ColumnsIn(context.Context, string, string) ([]engine.Column, error) {
	return f.cols, nil
}
func (f *fakeDumpSession) ObjectDDLIn(_ context.Context, _ string, obj engine.DBObject) (string, error) {
	return f.ddl[obj.Kind.String()+"|"+obj.Name], nil
}
func (f *fakeDumpSession) Stream(_ context.Context, _ string, onCols func([]string) error, onRow func([]any) error) error {
	names := make([]string, len(f.cols))
	for i, c := range f.cols {
		names[i] = c.Name
	}
	if onCols != nil {
		if err := onCols(names); err != nil {
			return err
		}
	}
	for _, row := range f.rows {
		if err := onRow(row); err != nil {
			return err
		}
	}
	return nil
}
func (f *fakeDumpSession) ForeignKeys(context.Context, string, string) ([]engine.ForeignKey, error) {
	return nil, nil
}
func (f *fakeDumpSession) SequenceValues(context.Context, string) ([]engine.SequenceValue, error) {
	return f.seq, nil
}
func (f *fakeDumpSession) RestoreSequenceSQL(v engine.SequenceValue) string {
	return v.RestoreSQL
}

func TestDumpPostgresOrderingAndSequenceValue(t *testing.T) {
	f := &fakeDumpSession{
		objects: map[engine.ObjectKind][]engine.DBObject{
			engine.ObjectSequence: {{Kind: engine.ObjectSequence, Name: "seq"}},
			engine.ObjectTable:    {{Kind: engine.ObjectTable, Name: "users"}},
			engine.ObjectIndex:    {{Kind: engine.ObjectIndex, Name: "idx", Owner: "users"}},
			engine.ObjectTrigger:  {{Kind: engine.ObjectTrigger, Name: "trg", Owner: "users"}},
		},
		ddl: map[string]string{
			"sequence|seq": `CREATE SEQUENCE "public"."seq";`,
			"table|users":  `CREATE TABLE "public"."users" ("id" integer);`,
			"index|idx":    `CREATE INDEX "idx" ON "public"."users" ("id");`,
			"trigger|trg":  `CREATE TRIGGER "trg" AFTER INSERT ON "public"."users" FOR EACH ROW EXECUTE FUNCTION f();`,
		},
		cols: []engine.Column{{Name: "id", Type: "integer"}},
		rows: [][]any{{int64(1)}},
		seq:  []engine.SequenceValue{{Schema: "public", Name: "seq", Last: 42, Called: true}},
	}
	var buf bytes.Buffer
	if _, err := app.DumpDB(context.Background(), &buf, f, app.DumpOptions{
		Kind: "postgres", Schemas: []string{"public"}, Mode: app.DumpBoth,
	}, nil); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, `SELECT pg_catalog.setval('"public"."seq"', 42, true);`) {
		t.Fatalf("missing setval:\n%s", out)
	}
	if strings.Index(out, `CREATE TABLE "public"."users"`) > strings.Index(out, `INSERT INTO "public"."users"`) {
		t.Fatalf("table DDL after data:\n%s", out)
	}
	if !strings.Contains(out, `CREATE INDEX "idx"`) {
		t.Fatalf("missing index:\n%s", out)
	}
}

func TestDumpMySQLDelimiterAndIndexSkip(t *testing.T) {
	f := &fakeDumpSession{
		objects: map[engine.ObjectKind][]engine.DBObject{
			engine.ObjectTable:   {{Kind: engine.ObjectTable, Name: "users"}},
			engine.ObjectIndex:   {{Kind: engine.ObjectIndex, Name: "idx", Owner: "users"}},
			engine.ObjectTrigger: {{Kind: engine.ObjectTrigger, Name: "trg", Owner: "users"}},
		},
		ddl: map[string]string{
			"table|users": "CREATE TABLE `users` (`id` int, KEY `idx` (`id`));",
			"index|idx":   "CREATE INDEX `idx` ON `users` (`id`);",
			"trigger|trg": "CREATE TRIGGER `trg` AFTER INSERT ON `users` FOR EACH ROW BEGIN INSERT INTO `audit` VALUES (NEW.id); END",
		},
		cols: []engine.Column{{Name: "id", Type: "int"}},
		rows: [][]any{{int64(1)}},
	}
	var buf bytes.Buffer
	if _, err := app.DumpDB(context.Background(), &buf, f, app.DumpOptions{
		Kind: "mysql", Schemas: []string{"db"}, Mode: app.DumpBoth,
	}, nil); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if strings.Contains(out, "CREATE INDEX") {
		t.Fatalf("MySQL table DDL already has indexes:\n%s", out)
	}
	if !strings.Contains(out, "DELIMITER $$") || !strings.Contains(out, "END$$") {
		t.Fatalf("trigger not wrapped with DELIMITER:\n%s", out)
	}
	if strings.Index(out, "INSERT INTO `db`.`users`") > strings.Index(out, "DELIMITER $$") {
		t.Fatalf("trigger before data:\n%s", out)
	}
}

func TestDumpSequenceRestorer(t *testing.T) {
	if err := engine.RegisterExternal("duckdb", engine.DriverMeta{
		Dump: true,
		ObjectTypes: []engine.ObjectType{
			{Kind: engine.ObjectSequence, DDL: true},
			{Kind: engine.ObjectTable, DDL: true},
		},
	}, func(engine.Profile) (engine.Session, error) { return nil, nil }); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.RemoveExternal("duckdb") })
	f := &fakeDumpSession{
		objects: map[engine.ObjectKind][]engine.DBObject{
			engine.ObjectSequence: {{Kind: engine.ObjectSequence, Name: "seq"}},
			engine.ObjectTable:    {{Kind: engine.ObjectTable, Name: "users"}},
		},
		ddl: map[string]string{
			"sequence|seq": `CREATE SEQUENCE "main"."seq" START 5;`,
			"table|users":  `CREATE TABLE "main"."users" ("id" BIGINT);`,
		},
		cols: []engine.Column{{Name: "id", Type: "BIGINT"}},
		rows: [][]any{{int64(5)}},
		seq: []engine.SequenceValue{{
			Schema: "main", Name: "seq", Last: 5, Called: true,
			RestoreSQL: `ALTER SEQUENCE "main"."seq" RESTART WITH 6`,
		}},
	}
	var buf bytes.Buffer
	if _, err := app.DumpDB(context.Background(), &buf, f, app.DumpOptions{
		Kind: "duckdb", Schemas: []string{"main"}, Mode: app.DumpBoth,
	}, nil); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, `ALTER SEQUENCE "main"."seq" RESTART WITH 6;`) {
		t.Fatalf("missing sequence restart:\n%s", out)
	}
	if strings.Contains(out, "setval") {
		t.Fatalf("duckdb dump must not use setval:\n%s", out)
	}
}
