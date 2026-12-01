package mysql

import (
	"strings"
	"testing"

	"db-g/engine"
)

func TestMetaSupportsTriggers(t *testing.T) {
	meta, ok := engine.Meta("mysql")
	if !ok {
		t.Fatal("mysql meta missing")
	}
	found := false
	for _, typ := range meta.ObjectTypes {
		if typ.Kind == engine.ObjectTrigger {
			found = typ.DDL
		}
	}
	if !found {
		t.Fatalf("mysql must enumerate triggers with DDL: %+v", meta.ObjectTypes)
	}
	q, err := mysqlObjectQuery(engine.ObjectTrigger)
	if err != nil || !strings.Contains(q, "information_schema.TRIGGERS") || !strings.Contains(q, "TRIGGER_NAME") {
		t.Fatalf("trigger query = %q err=%v", q, err)
	}
}

func TestMetaSupportsEvents(t *testing.T) {
	meta, ok := engine.Meta("mysql")
	if !ok {
		t.Fatal("mysql meta missing")
	}
	found := false
	for _, typ := range meta.ObjectTypes {
		if typ.Kind == engine.ObjectEvent {
			found = typ.DDL
		}
	}
	if !found {
		t.Fatalf("mysql must enumerate events with DDL: %+v", meta.ObjectTypes)
	}
	q, err := mysqlObjectQuery(engine.ObjectEvent)
	if err != nil || !strings.Contains(q, "information_schema.EVENTS") || !strings.Contains(q, "EVENT_NAME") {
		t.Fatalf("event query = %q err=%v", q, err)
	}
}

func TestMetaSupportsRoutines(t *testing.T) {
	meta, ok := engine.Meta("mysql")
	if !ok {
		t.Fatal("mysql meta missing")
	}
	ddl := map[engine.ObjectKind]bool{}
	for _, typ := range meta.ObjectTypes {
		ddl[typ.Kind] = typ.DDL
	}
	if !ddl[engine.ObjectFunction] || !ddl[engine.ObjectProcedure] {
		t.Fatalf("mysql routines need DDL: %+v", meta.ObjectTypes)
	}
	fn, err := mysqlObjectQuery(engine.ObjectFunction)
	if err != nil || !strings.Contains(fn, "information_schema.ROUTINES") || !strings.Contains(fn, "ROUTINE_TYPE = 'FUNCTION'") {
		t.Fatalf("function query = %q err=%v", fn, err)
	}
	proc, err := mysqlObjectQuery(engine.ObjectProcedure)
	if err != nil || !strings.Contains(proc, "ROUTINE_TYPE = 'PROCEDURE'") {
		t.Fatalf("procedure query = %q err=%v", proc, err)
	}
}
