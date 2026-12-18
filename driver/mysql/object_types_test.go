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

func TestBuiltinSchemasAndSystemViews(t *testing.T) {
	if strings.Contains(mysqlSchemasQuery, "NOT IN") {
		t.Fatalf("schema query must not hide built-in schemas: %q", mysqlSchemasQuery)
	}
	q, err := mysqlObjectQuery(engine.ObjectView)
	if err != nil || !strings.Contains(q, "'SYSTEM VIEW'") {
		t.Fatalf("view query must include information_schema SYSTEM VIEW rows: %q err=%v", q, err)
	}
}

func TestIndexQueryKeepsOwnerTable(t *testing.T) {
	q, err := mysqlObjectQuery(engine.ObjectIndex)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(q, "TABLE_NAME") || !strings.Contains(q, "GROUP BY TABLE_NAME, INDEX_NAME") {
		t.Fatalf("index query must keep the owner table: %q", q)
	}
	// 索引名只在表内唯一：没有所属表时宁可不给 DDL，也不能拼出别的表的索引。
	err = func() error {
		_, err := (&session{}).indexDDLLocked(t.Context(), "report", "PRIMARY", "")
		return err
	}()
	if ue, ok := engine.AsUserError(err); !ok || ue.Code != engine.ErrDDLUnsupported {
		t.Fatalf("empty owner must be unsupported, got %v", err)
	}
}
