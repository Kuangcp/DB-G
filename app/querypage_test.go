package app

import "testing"

func TestQueryPageSQL(t *testing.T) {
	if body, ok := PageBody("  SELECT 1;  "); !ok || body != "SELECT 1" {
		t.Fatalf("body = %q %v", body, ok)
	}
	if _, ok := PageBody("UPDATE t SET x=1"); ok {
		t.Fatal("non-select must not page")
	}
	sql, ok := PageSQL("SELECT 1", 10, 5)
	if !ok || sql != "SELECT * FROM (SELECT 1) AS dbg LIMIT 5 OFFSET 10" {
		t.Fatalf("page sql = %q %v", sql, ok)
	}
	cnt, ok := PageCountSQL("sqlite", "SELECT 1;")
	if !ok || cnt != "SELECT COUNT(*) FROM (SELECT 1) AS dbg_count" {
		t.Fatalf("count = %q %v", cnt, ok)
	}
}

func TestQueryPageSQLServerOracle(t *testing.T) {
	got, ok := PageSQLFor("sqlserver", "SELECT 1", 10, 5)
	if !ok || got != "SELECT * FROM (SELECT 1) AS dbg ORDER BY (SELECT NULL) OFFSET 10 ROWS FETCH NEXT 5 ROWS ONLY" {
		t.Fatalf("sqlserver page = %q ok=%v", got, ok)
	}
	got, ok = PageSQLFor("oracle", "SELECT 1", 10, 5)
	if !ok || got != "SELECT * FROM (SELECT 1) dbg OFFSET 10 ROWS FETCH NEXT 5 ROWS ONLY" {
		t.Fatalf("oracle page = %q ok=%v", got, ok)
	}
	cnt, ok := PageCountSQL("oracle", "SELECT 1")
	if !ok || cnt != "SELECT COUNT(*) FROM (SELECT 1) dbg_count" {
		t.Fatalf("oracle count = %q ok=%v", cnt, ok)
	}
	if Placeholder("sqlserver", 2) != "@p2" || Placeholder("oracle", 2) != ":2" ||
		Placeholder("postgres", 2) != "$2" || Placeholder("sqlite", 2) != "?" {
		t.Fatal("placeholder dialect mismatch")
	}
}
