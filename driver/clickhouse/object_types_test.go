package clickhouse

import (
	"testing"

	"db-g/engine"
)

func TestMetaHasNoTriggerObjects(t *testing.T) {
	meta, ok := engine.Meta("clickhouse")
	if !ok {
		t.Fatal("clickhouse meta missing")
	}
	for _, typ := range meta.ObjectTypes {
		if typ.Kind == engine.ObjectTrigger {
			t.Fatalf("clickhouse has no trigger objects: %+v", meta.ObjectTypes)
		}
	}
}
