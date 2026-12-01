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
	for _, kind := range []engine.ObjectKind{engine.ObjectFunction, engine.ObjectProcedure} {
		def, ok := objectKindDefOf(kind)
		if !ok || def.label() == "" || def.icon == nil {
			t.Fatalf("routine kind def missing: kind=%v ok=%v def=%+v", kind, ok, def)
		}
	}
}
