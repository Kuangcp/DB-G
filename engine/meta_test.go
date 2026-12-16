package engine

import "testing"

func TestDriverMetaConsoleDefault(t *testing.T) {
	if got := (DriverMeta{}).Normalized().Console; got != SyntaxSQL {
		t.Fatalf("default console = %v, want SQL", got)
	}
	m := DriverMeta{Console: SyntaxCommands}.Normalized()
	if m.Console != SyntaxCommands {
		t.Fatalf("explicit console = %v", m.Console)
	}
	for _, syntax := range []ConsoleSyntax{SyntaxDocument, SyntaxRequests, SyntaxNone} {
		m := DriverMeta{Console: syntax}.Normalized()
		if m.Console != syntax {
			t.Fatalf("explicit console %v = %v", syntax, m.Console)
		}
	}
}

func TestDriverMetaDefaultObjectTypes(t *testing.T) {
	m := DriverMeta{}.Normalized()
	if len(m.ObjectTypes) != 3 || m.ObjectTypes[0].Kind != ObjectTable || !m.ObjectTypes[0].DDL ||
		m.ObjectTypes[1].Kind != ObjectView || m.ObjectTypes[2].Kind != ObjectIndex || m.ObjectTypes[2].DDL {
		t.Fatalf("default object types = %+v", m.ObjectTypes)
	}
}

func TestDriverMetaRegistry(t *testing.T) {
	f := func(Profile) (Session, error) { return stubSession{}, nil }
	Register("meta-z", DriverMeta{Order: 20, Label: "Zeta", DefaultPort: 1234, DefaultProtocol: "native", Protocols: []string{"native", "http"}, CountExpr: "count()", QuoteIdent: func(s string) string { return "`" + s + "`" }}, f)
	Register("meta-a", DriverMeta{Order: 10, Label: "Alpha", DefaultPort: 4321, QuoteIdent: func(s string) string { return `"` + s + `"` }}, f)

	m, ok := Meta("meta-z")
	if !ok || m.Label != "Zeta" || m.DefaultPort != 1234 || m.DefaultProtocol != "native" || m.CountExpr != "count()" {
		t.Fatalf("meta label=%q port=%d proto=%q count=%q ok=%v", m.Label, m.DefaultPort, m.DefaultProtocol, m.CountExpr, ok)
	}
	if m.QuoteIdent == nil || m.QuoteIdent("x") != "`x`" {
		t.Fatalf("quote func missing or wrong")
	}
	if _, ok := Meta("nope"); ok {
		t.Fatal("unknown meta must be false")
	}
	metas := DriverMetas()
	if len(metas) < 2 || metas[0].Order > metas[1].Order {
		t.Fatalf("metas not ordered: %+v", metas)
	}
}
