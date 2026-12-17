package sql

import "testing"

// 纯 SQL 词法/作用域逻辑必须能在不依赖 mygo/ui 的叶包里使用。
func TestScopeAPIIsPure(t *testing.T) {
	text := "with c as (select * from base) select u.id from users u join orders o on o.uid = u.id"
	scope, _ := StatementScope(text, len(text))
	if scope == "" {
		t.Fatal("empty scope")
	}
	rels := Relations(scope)
	if len(rels) != 2 {
		t.Fatalf("relations = %+v, want users/orders", rels)
	}
	alias := AliasMap(rels)
	if alias["u"] != "users" || alias["o"] != "orders" {
		t.Fatalf("alias map = %+v", alias)
	}
	if !RelationPositionAt("select * from ", len("select * from ")) {
		t.Fatal("relation position expected after FROM")
	}
	if toks := Tokenize("select 1 -- c\nfrom t"); len(toks) != 3 {
		t.Fatalf("tokens = %+v", toks)
	}
	if !IsIdentStart('a') || !IsIdentPart('1') || FirstWord(" select 1") != "select" {
		t.Fatal("identifier helpers")
	}
}

func TestRelationsForSQLServerBracketsAndOracleQuotes(t *testing.T) {
	rels := RelationsFor("sqlserver", "SELECT * FROM [sales].[orders] o JOIN [dbo].[customers] c ON c.id = o.customer_id")
	if len(rels) != 2 || rels[0].Schema != "sales" || rels[0].Table != "orders" || rels[0].Alias != "o" ||
		rels[1].Schema != "dbo" || rels[1].Table != "customers" || rels[1].Alias != "c" {
		t.Fatalf("sqlserver rels = %+v", rels)
	}
	rels = RelationsFor("oracle", `SELECT * FROM "SCOTT"."EMP" e`)
	if len(rels) != 1 || rels[0].Schema != "SCOTT" || rels[0].Table != "EMP" || rels[0].Alias != "e" {
		t.Fatalf("oracle rels = %+v", rels)
	}
}
