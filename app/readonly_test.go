package app

import "testing"

func TestReadOnlyIssue(t *testing.T) {
	tests := []struct {
		name string
		sql  string
		ok   bool
	}{
		{"select", "SELECT 1", true},
		{"string keyword", "SELECT 'delete from users'", true},
		{"comment keyword", "SELECT 1 -- delete from users", true},
		{"cte", "WITH x AS (SELECT 1) SELECT * FROM x", true},
		{"explain", "EXPLAIN SELECT 1", true},
		{"show", "SHOW TABLES", true},
		{"show create", "SHOW CREATE TABLE users", true},
		{"comment column", "SELECT comment FROM posts", true},
		{"analyze column", "SELECT analyze FROM posts", true},
		{"lock column", "SELECT lock FROM posts", true},
		{"settings column", "SELECT settings FROM posts", true},
		{"replace function", "SELECT REPLACE(name, 'a', 'b') FROM users", true},
		{"insert function", "SELECT INSERT(name, 1, 2, 'x') FROM users", true},
		{"load file", "SELECT load_file('/etc/passwd')", false},
		{"pg read file", "SELECT pg_read_file('/etc/passwd')", false},
		{"explain analyze", "EXPLAIN ANALYZE SELECT 1", true},
		{"multi", "SELECT 1; DELETE FROM t", false},
		{"cte delete", "WITH x AS (SELECT 1) DELETE FROM t", false},
		{"update", "UPDATE t SET a = 1", false},
		{"into outfile", "SELECT * INTO OUTFILE '/tmp/x' FROM t", false},
		{"pragma", "PRAGMA query_only = OFF", false},
		{"locking read", "SELECT * FROM t FOR SHARE", false},
		{"clickhouse settings", "SELECT 1 SETTINGS readonly = 0", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ReadOnlyIssue(tt.sql)
			if tt.ok && got != "" {
				t.Fatalf("ReadOnlyIssue(%q) = %q, want ok", tt.sql, got)
			}
			if !tt.ok && got == "" {
				t.Fatalf("ReadOnlyIssue(%q) = ok, want rejection", tt.sql)
			}
		})
	}
}

func TestEngineProfileReadOnly(t *testing.T) {
	p := ConnProfile{Name: "n", Kind: "postgres", Host: "db", Port: 5432, Password: "secret"}
	ep := EngineProfile(p, true)
	if !ep.ReadOnly || ep.Password != "secret" || ep.Host != "db" || ep.Port != 5432 {
		t.Fatalf("profile = %+v", ep)
	}
	if EngineProfile(p, false).ReadOnly {
		t.Fatal("readOnly must be opt-in")
	}
}

func TestSupportsReadOnly(t *testing.T) {
	if !SupportsReadOnly(ConnProfile{Kind: "sqlite", Path: "/tmp/a.db"}) {
		t.Fatal("file sqlite must support read-only sessions")
	}
	if SupportsReadOnly(ConnProfile{Kind: "sqlite", Path: ":memory:"}) {
		t.Fatal("in-memory sqlite cannot share an independent read-only session")
	}
	if SupportsReadOnly(ConnProfile{Kind: "rqlite"}) {
		t.Fatal("rqlite has no session-level read-only yet")
	}
}
