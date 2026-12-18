package postgres

import (
	"strings"
	"testing"

	"db-g/engine"
)

func TestMetaSupportsTriggers(t *testing.T) {
	meta, ok := engine.Meta("postgres")
	if !ok {
		t.Fatal("postgres meta missing")
	}
	found := false
	for _, typ := range meta.ObjectTypes {
		if typ.Kind == engine.ObjectTrigger {
			found = typ.DDL
		}
	}
	if !found {
		t.Fatalf("postgres must enumerate triggers with DDL: %+v", meta.ObjectTypes)
	}
	q, err := pgObjectQuery(engine.ObjectTrigger)
	if err != nil || !strings.Contains(q, "pg_trigger") || !strings.Contains(q, "relname") {
		t.Fatalf("trigger query = %q err=%v", q, err)
	}
	tableQ, err := pgObjectQuery(engine.ObjectTable)
	if err != nil || !strings.Contains(tableQ, "FROM pg_class c") || !strings.Contains(tableQ, "relkind IN ('r', 'p')") {
		t.Fatalf("table query must read pg_class and return name, owner, signature: %q err=%v", tableQ, err)
	}
	if !strings.Contains(pgSchemasQuery, "'pg_catalog'") || !strings.Contains(pgSchemasQuery, "'information_schema'") {
		t.Fatalf("schema query must include built-in schemas: %q", pgSchemasQuery)
	}
}

func TestMetaSupportsSequencesAndMatviews(t *testing.T) {
	meta, ok := engine.Meta("postgres")
	if !ok {
		t.Fatal("postgres meta missing")
	}
	ddl := map[engine.ObjectKind]bool{}
	for _, typ := range meta.ObjectTypes {
		ddl[typ.Kind] = typ.DDL
	}
	if !ddl[engine.ObjectSequence] || !ddl[engine.ObjectMaterializedView] {
		t.Fatalf("postgres sequence/matview need DDL: %+v", meta.ObjectTypes)
	}
	seq, err := pgObjectQuery(engine.ObjectSequence)
	if err != nil || !strings.Contains(seq, "relkind = 'S'") {
		t.Fatalf("sequence query = %q err=%v", seq, err)
	}
	mv, err := pgObjectQuery(engine.ObjectMaterializedView)
	if err != nil || !strings.Contains(mv, "pg_matviews") {
		t.Fatalf("matview query = %q err=%v", mv, err)
	}
}

func TestSequenceAndMatviewDDLBuilders(t *testing.T) {
	seq := sequenceDDL("public", "order_id", "1", "1", "9223372036854775807", "1", true, `"public"."orders"."id"`)
	for _, want := range []string{
		`CREATE SEQUENCE "public"."order_id"`,
		" INCREMENT BY 1",
		" MINVALUE 1",
		" MAXVALUE 9223372036854775807",
		" START WITH 1",
		" CYCLE",
		` OWNED BY "public"."orders"."id"`,
		";",
	} {
		if !strings.Contains(seq, want) {
			t.Fatalf("sequence ddl missing %q:\n%s", want, seq)
		}
	}
	mv := materializedViewDDL("public", "daily_sales", "SELECT 1;")
	if !strings.Contains(mv, `CREATE MATERIALIZED VIEW "public"."daily_sales" AS`) || !strings.Contains(mv, "SELECT 1;") {
		t.Fatalf("matview ddl = %q", mv)
	}
}

func TestMetaSupportsRoutines(t *testing.T) {
	meta, ok := engine.Meta("postgres")
	if !ok {
		t.Fatal("postgres meta missing")
	}
	ddl := map[engine.ObjectKind]bool{}
	for _, typ := range meta.ObjectTypes {
		ddl[typ.Kind] = typ.DDL
	}
	if !ddl[engine.ObjectFunction] || !ddl[engine.ObjectProcedure] {
		t.Fatalf("postgres routines need DDL: %+v", meta.ObjectTypes)
	}
	fn, err := pgObjectQuery(engine.ObjectFunction)
	if err != nil || !strings.Contains(fn, "pg_proc") || !strings.Contains(fn, "prokind = 'f'") ||
		!strings.Contains(fn, "pg_get_function_identity_arguments") {
		t.Fatalf("function query = %q err=%v", fn, err)
	}
	proc, err := pgObjectQuery(engine.ObjectProcedure)
	if err != nil || !strings.Contains(proc, "prokind = 'p'") {
		t.Fatalf("procedure query = %q err=%v", proc, err)
	}
}
