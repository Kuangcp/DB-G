package postgres

import (
	"testing"

	"db-g/engine"
)

func TestPGAliasDriverMeta(t *testing.T) {
	cases := []struct {
		kind, label string
		order       int
	}{
		{"postgres", "PostgreSQL", 30},
		{"timescaledb", "TimescaleDB", 31},
		{"neon", "Neon", 32},
		{"supabase", "Supabase", 33},
	}
	for _, c := range cases {
		meta, ok := engine.Meta(c.kind)
		if !ok {
			t.Fatalf("%s not registered", c.kind)
		}
		if meta.Label != c.label || meta.Order != c.order || meta.DefaultPort != 5432 {
			t.Errorf("%s meta = %+v", c.kind, meta)
		}
		if meta.QuoteIdent == nil || meta.QuoteIdent(`a"b`) != `"a""b"` {
			t.Errorf("%s must quote with double quotes", c.kind)
		}
		if len(meta.ObjectTypes) != len(pgObjectTypes) {
			t.Errorf("%s object types = %+v", c.kind, meta.ObjectTypes)
		}
	}
}

func TestPGAliasSessionSharesImplementation(t *testing.T) {
	for _, kind := range []string{"timescaledb", "neon", "supabase"} {
		s, err := openSession(engine.Profile{Kind: kind, Host: "db.example", Port: 5432, User: "u", Database: "app"})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := s.(engine.Transactional); !ok {
			t.Fatalf("%s must support transactions", kind)
		}
		if !s.Caps().Has(engine.CapExplainAnalyze) {
			t.Fatalf("%s must support EXPLAIN ANALYZE", kind)
		}
	}
}
