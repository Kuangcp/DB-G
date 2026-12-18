package clickhouse

import (
	"strings"
	"testing"

	"db-g/engine"
)

func TestClickHouseSchemasIncludeSystem(t *testing.T) {
	if strings.Contains(clickhouseSchemasQuery, "NOT IN") {
		t.Fatalf("schema query must not hide system databases: %q", clickhouseSchemasQuery)
	}
	if !strings.Contains(clickhouseSchemasQuery, "'system'") || !strings.Contains(clickhouseSchemasQuery, "'INFORMATION_SCHEMA'") {
		t.Fatalf("schema query must order built-in databases after user ones: %q", clickhouseSchemasQuery)
	}
}

func TestMetaHasNoTriggerObjects(t *testing.T) {
	meta, ok := engine.Meta("clickhouse")
	if !ok {
		t.Fatal("clickhouse meta missing")
	}
	hasMV := false
	for _, typ := range meta.ObjectTypes {
		if typ.Kind == engine.ObjectTrigger {
			t.Fatalf("clickhouse has no trigger objects: %+v", meta.ObjectTypes)
		}
		if typ.Kind == engine.ObjectMaterializedView && typ.DDL {
			hasMV = true
		}
	}
	if !hasMV {
		t.Fatalf("clickhouse materialized views need DDL: %+v", meta.ObjectTypes)
	}
	hasDict := false
	for _, typ := range meta.ObjectTypes {
		if typ.Kind == engine.ObjectDictionary && typ.DDL {
			hasDict = true
		}
	}
	if !hasDict {
		t.Fatalf("clickhouse dictionaries need DDL: %+v", meta.ObjectTypes)
	}
	view, err := clickhouseObjectClause(engine.ObjectView)
	if err != nil || view != "engine = 'View'" {
		t.Fatalf("view clause = %q err=%v", view, err)
	}
	mv, err := clickhouseObjectClause(engine.ObjectMaterializedView)
	if err != nil || mv != "engine = 'MaterializedView'" {
		t.Fatalf("matview clause = %q err=%v", mv, err)
	}
}
