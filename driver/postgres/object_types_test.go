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
	if err != nil || !strings.Contains(tableQ, "SELECT table_name, ''") {
		t.Fatalf("table query must return name, owner: %q err=%v", tableQ, err)
	}
}
