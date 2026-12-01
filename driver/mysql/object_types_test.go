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
