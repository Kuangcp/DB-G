package plan

import "testing"

func TestParseDuckDBLegacyBoxes(t *testing.T) {
	raw := `┌───────────────────────────┐
│         PROJECTION        │
│    ────────────────────   │
│             1             │
│                           │
│           ~1 row          │
└─────────────┬─────────────┘
┌─────────────┴─────────────┐
│         DUMMY_SCAN        │
└───────────────────────────┘`
	nodes, err := Parse("duckdb", []string{"explain_key", "explain_value"}, [][]any{
		{"logical_plan", "ignored"},
		{"physical_plan", raw},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 2 || nodes[0].Op != "PROJECTION" || nodes[1].Op != "DUMMY_SCAN" {
		t.Fatalf("nodes = %+v", nodes)
	}
	if nodes[0].Rows != 1 {
		t.Fatalf("rows = %v", nodes[0].Rows)
	}
}

func TestParseDuckDBModernBoxes(t *testing.T) {
	raw := `╭─ Projection ─────────────╮
│ Projections: name        │
│ ~1 row                   │
╰─────────────┬────────────╯
╭─ Hash Join ─┴────────────╮
│ Join Type: INNER         │
│ ~3 rows                  │
╰──────────────────────────╯`
	nodes, err := Parse("duckdb", []string{"physical_plan"}, [][]any{{raw}})
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 2 || nodes[0].Op != "Projection" || nodes[1].Op != "Hash Join" {
		t.Fatalf("nodes = %+v", nodes)
	}
	if nodes[1].Rows != 3 {
		t.Fatalf("rows = %v", nodes[1].Rows)
	}
}
