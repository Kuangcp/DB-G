package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"db-g/ai"
	_ "db-g/driver/sqlite"
	"db-g/engine"
)

func TestReadOnlyToolboxListsAndQueries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tool.db")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	sess, err := engine.Open(engine.Profile{Kind: "sqlite", Name: "tool", DSN: path})
	if err != nil {
		t.Fatal(err)
	}
	if err := sess.Open(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	if _, err := sess.RunStatement(context.Background(), "CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT)"); err != nil {
		t.Fatal(err)
	}
	if _, err := sess.RunStatement(context.Background(), "INSERT INTO users (id, name) VALUES (1, 'alice')"); err != nil {
		t.Fatal(err)
	}

	tools := NewReadOnlyToolbox(sess, "tool")
	if len(tools.Specs()) != 4 {
		t.Fatalf("specs: %+v", tools.Specs())
	}

	tables, err := tools.Execute(context.Background(), aiCall("list_tables", `{}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(tables, `"users"`) {
		t.Fatalf("tables: %s", tables)
	}

	desc, err := tools.Execute(context.Background(), aiCall("describe_table", `{"table":"users"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(desc, `"primaryKey":["id"]`) {
		t.Fatalf("describe: %s", desc)
	}

	rows, err := tools.Execute(context.Background(), aiCall("run_query", `{"sql":"SELECT id, name FROM users"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rows, `"alice"`) || !strings.Contains(rows, `"rowCount":1`) {
		t.Fatalf("rows: %s", rows)
	}

	if _, err := tools.Execute(context.Background(), aiCall("run_query", `{"sql":"DELETE FROM users"}`)); err == nil {
		t.Fatal("write must be rejected")
	}
	if _, err := tools.Execute(context.Background(), aiCall("run_query", `{"sql":"SELECT 1; SELECT 2"}`)); err == nil {
		t.Fatal("multi statement must be rejected")
	}

	plan, err := tools.Execute(context.Background(), aiCall("explain_query", `{"sql":"SELECT * FROM users"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.ToUpper(plan), "SCAN") && !strings.Contains(strings.ToUpper(plan), "SEARCH") {
		t.Fatalf("plan: %s", plan)
	}
}

func aiCall(name, args string) ai.ToolCall {
	return ai.ToolCall{Name: name, Arguments: args}
}
