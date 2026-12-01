package ui

import (
	"testing"

	"db-g/engine"
)

func TestObjectCallTemplate(t *testing.T) {
	fn := engine.DBObject{Kind: engine.ObjectFunction, Name: "calc", Schema: "public"}
	if got := objectCallTemplate("postgres", fn); got != `SELECT "public"."calc"();` {
		t.Fatalf("function template = %q", got)
	}
	proc := engine.DBObject{Kind: engine.ObjectProcedure, Name: "rebuild", Schema: "public"}
	if got := objectCallTemplate("postgres", proc); got != `CALL "public"."rebuild"();` {
		t.Fatalf("procedure template = %q", got)
	}
	mysqlProc := engine.DBObject{Kind: engine.ObjectProcedure, Name: "rebuild", Schema: "app"}
	if got := objectCallTemplate("mysql", mysqlProc); got != "CALL `app`.`rebuild`();" {
		t.Fatalf("mysql procedure template = %q", got)
	}
	if got := objectCallTemplate("postgres", engine.DBObject{Kind: engine.ObjectTrigger, Name: "t"}); got != "" {
		t.Fatalf("trigger must not get a call template: %q", got)
	}
}

func TestObjectDetailShowsSignature(t *testing.T) {
	if got := objectDetail(engine.DBObject{Signature: "integer, text"}); got != "(integer, text)" {
		t.Fatalf("signature detail = %q", got)
	}
	if got := objectDetail(engine.DBObject{Owner: "users"}); got != "users" {
		t.Fatalf("owner detail = %q", got)
	}
}

func TestObjectKindDefsIncludeRoutines(t *testing.T) {
	for _, kind := range []engine.ObjectKind{engine.ObjectFunction, engine.ObjectProcedure, engine.ObjectSequence, engine.ObjectMaterializedView, engine.ObjectEvent, engine.ObjectDictionary} {
		def, ok := objectKindDefOf(kind)
		if !ok || def.label() == "" || def.icon == nil {
			t.Fatalf("routine kind def missing: kind=%v ok=%v def=%+v", kind, ok, def)
		}
	}
}

func TestSequenceTemplatesAndMatviewRelation(t *testing.T) {
	seq := engine.DBObject{Kind: engine.ObjectSequence, Name: "Order_ID", Schema: "public"}
	if got, want := objectSequenceNextvalSQL("postgres", seq), `SELECT nextval('"public"."Order_ID"');`; got != want {
		t.Fatalf("nextval template = %q, want %q", got, want)
	}
	if got, want := objectSequenceValueSQL("postgres", seq), `SELECT last_value, is_called FROM "public"."Order_ID";`; got != want {
		t.Fatalf("sequence value sql = %q, want %q", got, want)
	}
	if !objectIsRelation(engine.ObjectMaterializedView) {
		t.Fatal("materialized view must open the data viewer")
	}
}
