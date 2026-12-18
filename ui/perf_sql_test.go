package ui

import (
	"fmt"
	"testing"

	"db-g/app"
	"db-g/sql"
)

func TestSQLSplitPerf(t *testing.T) {
	perfGate(t)
	doc := sql.BuildSQL(100_000)
	res := perfCaseUnit(t, "sql", "split", "op", len(doc), 20, func() { _ = app.SplitStatements(doc) })
	checkAllocs(t, "sql split", res.Allocs, 2_000_000)
	perfNotes(t, "sql", "split", fmt.Sprintf("docBytes=%d", len(doc)))
}

func TestSQLFormatPerf(t *testing.T) {
	perfGate(t)
	doc := sql.BuildSQL(100_000)
	res := perfCaseUnit(t, "sql", "format", "op", len(doc), 20, func() { _ = app.FormatSQL("", doc) })
	checkAllocs(t, "sql format", res.Allocs, 1_400_000)
	perfNotes(t, "sql", "format", fmt.Sprintf("docBytes=%d", len(doc)))
}

func TestSQLStatementScopePerf(t *testing.T) {
	perfGate(t)
	doc := sql.BuildSQL(100_000)
	off := len(doc) / 2
	res := perfCaseUnit(t, "sql", "statement-scope", "op", len(doc), 500, func() { _, _ = sql.StatementScope(doc, off) })
	checkAllocs(t, "sql statement-scope", res.Allocs, 500)
	perfNotes(t, "sql", "statement-scope", fmt.Sprintf("docBytes=%d offset=%d", len(doc), off))
}
