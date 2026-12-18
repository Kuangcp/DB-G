package app

import (
	"strings"
	"testing"
)

func TestCoerceDialectTypes(t *testing.T) {
	intCols := []ColumnInfo{
		{Name: "id", Type: "bigint", PrimaryKey: true},
		{Name: "name", Type: "nvarchar(50)"},
		{Name: "amount", Type: "decimal(10,2)"},
		{Name: "flag", Type: "bit"},
		{Name: "guid", Type: "uniqueidentifier"},
	}
	plan, err := BuildEditPlanInSchema("sqlserver", "sales", "orders", []string{"id", "name", "amount", "flag", "guid"}, intCols)
	if err != nil {
		t.Fatal(err)
	}
	es := NewEditSet()
	es.SetCell(0, 1, "bob")
	es.SetCell(0, 2, "12.5")
	es.SetCell(0, 3, "1")
	es.SetCell(0, 4, "6F9619FF-8B86-D011-B42D-00C04FC964FF")
	rows := [][]any{{int64(1), "alice", "10.00", int64(0), "6F9619FF-8B86-D011-B42D-00C04FC964FE"}}
	ops, err := es.BuildOps(plan, rows)
	if err != nil {
		t.Fatal(err)
	}
	if len(ops) != 4 {
		t.Fatalf("ops = %+v", ops)
	}
	if ops[0].SQL != "UPDATE [sales].[orders] SET [name] = @p1 WHERE [id] = @p2" || len(ops[0].Args) != 2 || ops[0].Args[0] != "bob" {
		t.Fatalf("name op = %+v", ops[0])
	}
	if v, ok := ops[1].Args[0].(float64); !ok || v != 12.5 {
		t.Fatalf("decimal arg = %#v", ops[1].Args[0])
	}
	if v, ok := ops[2].Args[0].(bool); !ok || !v {
		t.Fatalf("bit arg = %#v", ops[2].Args[0])
	}
	preview, err := es.Preview(plan, rows)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(preview[0], "UPDATE [sales].[orders] SET [name] = 'bob' WHERE [id] = 1") {
		t.Fatalf("preview = %q", preview[0])
	}
	if strings.Contains(preview[0], "@p") {
		t.Fatalf("preview must inline placeholders: %q", preview[0])
	}

	oracleCols := []ColumnInfo{
		{Name: "ID", Type: "number(10)", PrimaryKey: true},
		{Name: "NAME", Type: "varchar2(50)"},
		{Name: "AMOUNT", Type: "number(10,2)"},
		{Name: "RAWDATA", Type: "raw(16)"},
	}
	plan, err = BuildEditPlanInSchema("oracle", "SCOTT", "EMP", []string{"ID", "NAME", "AMOUNT", "RAWDATA"}, oracleCols)
	if err != nil {
		t.Fatal(err)
	}
	if got := InputValueFor("oracle", "number(10)", "42"); got != int64(42) {
		t.Fatalf("oracle integer input = %#v", got)
	}
	if got := InputValueFor("oracle", "number(10,2)", "4.25"); got != float64(4.25) {
		t.Fatalf("oracle decimal input = %#v", got)
	}
	if got := InputValueFor("oracle", "varchar2(50)", "123"); got != "123" {
		t.Fatalf("oracle text input = %#v", got)
	}
	es = NewEditSet()
	es.SetCell(0, 1, "bob")
	es.SetCell(0, 2, "4.25")
	es.SetInsertCell(es.AddInsert(), 0, int64(2))
	es.SetInsertCell(0, 1, "carol")
	es.MarkDeleted(1)
	rows = [][]any{
		{int64(1), "alice", "10.00", []byte{1, 2}},
		{int64(2), "dave", "20.00", []byte{3, 4}},
	}
	ops, err = es.BuildOps(plan, rows)
	if err != nil {
		t.Fatal(err)
	}
	if ops[0].SQL != `UPDATE "SCOTT"."EMP" SET "NAME" = :1 WHERE "ID" = :2` {
		t.Fatalf("oracle update = %q", ops[0].SQL)
	}
	if ops[1].SQL != `UPDATE "SCOTT"."EMP" SET "AMOUNT" = :1 WHERE "ID" = :2` {
		t.Fatalf("oracle amount update = %q", ops[1].SQL)
	}
	if ops[2].SQL != `INSERT INTO "SCOTT"."EMP" ("ID", "NAME") VALUES (:1, :2)` {
		t.Fatalf("oracle insert = %q", ops[2].SQL)
	}
	if ops[3].SQL != `DELETE FROM "SCOTT"."EMP" WHERE "ID" = :1` {
		t.Fatalf("oracle delete = %q", ops[3].SQL)
	}
	oraclePreview, err := es.Preview(plan, rows)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(oraclePreview[0], `"NAME" = 'bob'`) || strings.Contains(oraclePreview[0], ":1") {
		t.Fatalf("oracle preview = %q", oraclePreview[0])
	}
}

func TestRenderOrdinalPlaceholders(t *testing.T) {
	if got := renderOp(Op{SQL: "SELECT :1, :10", Args: []any{int64(1), int64(10)}, Kind: "oracle"}); got != "SELECT 1, 10" {
		t.Fatalf("oracle placeholders = %q", got)
	}
	if got := renderOp(Op{SQL: "SELECT @p1, @p10", Args: []any{int64(1), int64(10)}, Kind: "sqlserver"}); got != "SELECT 1, 10" {
		t.Fatalf("sqlserver placeholders = %q", got)
	}
	if got := QuoteValueForType("sqlserver", "varbinary(max)", []byte{0xab, 0xcd}); got != "0xabcd" {
		t.Fatalf("sqlserver binary literal = %q", got)
	}
	if got := QuoteValueForType("oracle", "raw(16)", []byte{0xab, 0xcd}); got != "HEXTORAW('abcd')" {
		t.Fatalf("oracle binary literal = %q", got)
	}
}
