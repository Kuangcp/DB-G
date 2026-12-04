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
	perfCaseUnit(t, "sql", "split", "op", len(doc), 20, func() { _ = app.SplitStatements(doc) })
	perfNotes(t, "sql", "split", fmt.Sprintf("docBytes=%d", len(doc)))
}

func TestSQLFormatPerf(t *testing.T) {
	perfGate(t)
	doc := sql.BuildSQL(100_000)
	perfCaseUnit(t, "sql", "format", "op", len(doc), 20, func() { _ = app.FormatSQL("", doc) })
	perfNotes(t, "sql", "format", fmt.Sprintf("docBytes=%d", len(doc)))
}

func TestSQLStatementScopePerf(t *testing.T) {
	perfGate(t)
	doc := sql.BuildSQL(100_000)
	off := len(doc) / 2
	perfCaseUnit(t, "sql", "statement-scope", "op", len(doc), 500, func() { _, _ = sql.StatementScope(doc, off) })
	perfNotes(t, "sql", "statement-scope", fmt.Sprintf("docBytes=%d offset=%d", len(doc), off))
}
