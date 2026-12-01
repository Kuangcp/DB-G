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
	if err != nil || !strings.Contains(tableQ, "SELECT table_name, '', ''") {
		t.Fatalf("table query must return name, owner, signature: %q err=%v", tableQ, err)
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
