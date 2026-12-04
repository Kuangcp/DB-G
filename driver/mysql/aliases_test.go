package mysql

import (
	"testing"

	"db-g/engine"
)

func TestAliasDriverMeta(t *testing.T) {
	cases := []struct {
		kind, label string
		order, port int
	}{
		{"mysql", "MySQL", 20, 3306},
		{"mariadb", "MariaDB", 21, 3306},
		{"tidb", "TiDB", 22, 4000},
	}
	for _, c := range cases {
		meta, ok := engine.Meta(c.kind)
		if !ok {
			t.Fatalf("%s not registered", c.kind)
		}
		if meta.Label != c.label || meta.Order != c.order || meta.DefaultPort != c.port {
			t.Errorf("%s meta = %+v", c.kind, meta)
		}
		if meta.QuoteIdent == nil || meta.QuoteIdent("t") != "`t`" {
			t.Errorf("%s must quote with backticks", c.kind)
		}
	}
	if meta, _ := engine.Meta("tidb"); len(meta.ObjectTypes) != 3 {
		t.Fatalf("TiDB object types = %+v, want table/view/index only", meta.ObjectTypes)
	}
	if meta, _ := engine.Meta("mariadb"); len(meta.ObjectTypes) != len(mysqlObjectTypes) {
		t.Fatalf("MariaDB object types = %+v", meta.ObjectTypes)
	}
}

func TestOpenSessionKeepsKind(t *testing.T) {
	for _, kind := range []string{"mysql", "mariadb", "tidb"} {
		s, err := openSession(engine.Profile{Kind: kind, Name: "n", Host: "db.example", Port: 3306})
		if err != nil {
			t.Fatal(err)
		}
		if got := s.(*session).kind; got != kind {
			t.Fatalf("session kind = %q, want %q", got, kind)
		}
	}
}

func TestMySQLExplainSQL(t *testing.T) {
	cases := []struct {
		kind, query string
		analyze     bool
		want        string
	}{
		{"mysql", "SELECT 1", false, "EXPLAIN FORMAT=JSON SELECT 1"},
		{"mysql", "SELECT 1", true, "EXPLAIN ANALYZE SELECT 1"},
		{"mariadb", "SELECT 1", false, "EXPLAIN FORMAT=JSON SELECT 1"},
		{"mariadb", "SELECT 1", true, "ANALYZE FORMAT=JSON SELECT 1"},
		{"tidb", "SELECT 1", false, "EXPLAIN SELECT 1"},
		{"tidb", "SELECT 1", true, "EXPLAIN ANALYZE SELECT 1"},
	}
	for _, c := range cases {
		got := mysqlExplainSQL(c.kind, c.query, engine.ExplainOptions{Analyze: c.analyze})
		if got != c.want {
			t.Errorf("%s analyze=%v = %q, want %q", c.kind, c.analyze, got, c.want)
		}
	}
}
