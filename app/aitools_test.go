package app

import (
	"context"
	"encoding/json"
	"fmt"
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
	for _, q := range []string{
		"INSERT INTO users (id, name) VALUES (1, 'alice')",
		"INSERT INTO users (id, name) VALUES (2, 'bob')",
		"INSERT INTO users (id, name) VALUES (3, 'carol')",
		"CREATE TABLE orders (id INTEGER PRIMARY KEY)",
		"CREATE TABLE members (id INTEGER PRIMARY KEY, users_id INTEGER)",
	} {
		if _, err := sess.RunStatement(context.Background(), q); err != nil {
			t.Fatal(err)
		}
	}

	hist := OpenHistory(t.TempDir())
	tools := NewReadOnlyToolbox(sess, "tool-id", "tool", hist)
	tools.ConnKind = "sqlite"
	if len(tools.Specs()) != 10 {
		t.Fatalf("specs: %+v", tools.Specs())
	}

	conns, err := tools.Execute(context.Background(), aiCall("list_connections", `{}`))
	if err != nil || !strings.Contains(conns, `"name":"tool"`) || !strings.Contains(conns, `"kind":"sqlite"`) {
		t.Fatalf("connections=%s err=%v", conns, err)
	}
	tables, err := tools.Execute(context.Background(), aiCall("list_tables", `{}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(tables, `"users"`) {
		t.Fatalf("tables: %s", tables)
	}
	listPage, err := tools.Execute(context.Background(), aiCall("list_tables", `{"limit":1,"offset":0}`))
	if err != nil || !strings.Contains(listPage, `"nextOffset":1`) {
		t.Fatalf("list page=%s err=%v", listPage, err)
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
	if !strings.Contains(rows, `"alice"`) || !strings.Contains(rows, `"rowCount":3`) {
		t.Fatalf("rows: %s", rows)
	}
	page, err := tools.Execute(context.Background(), aiCall("run_query", `{"sql":"SELECT id, name FROM users","maxRows":1,"offset":1}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(page, `"offset":1`) || !strings.Contains(page, `"nextOffset":2`) ||
		!strings.Contains(page, `"rowCount":1`) {
		t.Fatalf("page: %s", page)
	}
	var pageOut QueryOutput
	if err := json.Unmarshal([]byte(page), &pageOut); err != nil || pageOut.NextCursor == "" {
		t.Fatalf("page cursor: %s err=%v", page, err)
	}
	more, err := tools.Execute(context.Background(), aiCall("fetch_more", fmt.Sprintf(`{"cursor":%q}`, pageOut.NextCursor)))
	if err != nil || !strings.Contains(more, `"offset":2`) || !strings.Contains(more, `"carol"`) {
		t.Fatalf("fetch more: %s err=%v", more, err)
	}
	if _, err := tools.Execute(context.Background(), aiCall("fetch_more", `{"cursor":"not-a-cursor"}`)); err == nil {
		t.Fatal("invalid cursor must be rejected")
	}
	found, err := tools.Execute(context.Background(), aiCall("search_objects", `{"query":"use"}`))
	if err != nil || !strings.Contains(found, `"users"`) {
		t.Fatalf("search=%s err=%v", found, err)
	}
	byColumn, err := tools.Execute(context.Background(), aiCall("search_objects", `{"query":"name"}`))
	if err != nil || !strings.Contains(byColumn, `"users"`) || !strings.Contains(byColumn, `"matched":["name"]`) {
		t.Fatalf("column search=%s err=%v", byColumn, err)
	}
	ranked, err := tools.Execute(context.Background(), aiCall("search_objects", `{"query":"users"}`))
	if err != nil {
		t.Fatal(err)
	}
	var rankedOut SearchObjectsOutput
	if err := json.Unmarshal([]byte(ranked), &rankedOut); err != nil {
		t.Fatal(err)
	}
	if len(rankedOut.Objects) < 2 || rankedOut.Objects[0].Name != "users" ||
		rankedOut.Objects[0].Score <= rankedOut.Objects[1].Score {
		t.Fatalf("ranked search: %+v", rankedOut.Objects)
	}
	ddl, err := tools.Execute(context.Background(), aiCall("table_ddl", `{"table":"users"}`))
	if err != nil || !strings.Contains(strings.ToUpper(ddl), "CREATE") {
		t.Fatalf("ddl=%s err=%v", ddl, err)
	}
	explain, err := tools.ExplainQuery(context.Background(), "SELECT * FROM users")
	if err != nil {
		t.Fatal(err)
	}
	if len(explain.Nodes) == 0 || explain.Nodes[0].Op == "" {
		t.Fatalf("structured plan missing: %+v", explain)
	}
	tools.MaskColumns = []string{"name"}
	masked, err := tools.Execute(context.Background(), aiCall("run_query", `{"sql":"SELECT id, name FROM users"}`))
	if err != nil || strings.Contains(masked, "alice") || !strings.Contains(masked, "[redacted]") {
		t.Fatalf("masked rows=%s err=%v", masked, err)
	}

	if _, err := tools.Execute(context.Background(), aiCall("run_query", `{"sql":"DELETE FROM users"}`)); err == nil {
		t.Fatal("write must be rejected")
	}
	entries := hist.List("tool-id", 20)
	var sawQuery, sawFetch, sawRejected bool
	for _, e := range entries {
		if e.Source != "ai" {
			continue
		}
		if e.Tool == "run_query" && e.OK && e.Rows == 1 && strings.Contains(e.SQL, "SELECT id") {
			sawQuery = true
		}
		if e.Tool == "fetch_more" && e.OK && e.Rows == 1 && strings.Contains(e.SQL, "SELECT id") {
			sawFetch = true
		}
		if e.Tool == "run_query" && !e.OK && strings.Contains(e.SQL, "DELETE") {
			sawRejected = true
		}
	}
	if !sawQuery || !sawFetch || !sawRejected {
		t.Fatalf("tool history: query=%v fetch=%v rejected=%v entries=%+v", sawQuery, sawFetch, sawRejected, entries)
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

func TestToolboxLoadsSkills(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "plan"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plan", "SKILL.md"), []byte("---\nname: plan\ndescription: Plan help.\n---\nbody text\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	skills := LoadSkills([]string{dir})
	tools := &ReadOnlyToolbox{Skills: skills}
	specs := tools.Specs()
	if len(specs) != 0 {
		// Specs requires a session; use the static helper instead.
	}
	static := ReadOnlyToolSpecsWithSkills(skills)
	if len(static) != 11 || static[10].Name != "load_skill" {
		t.Fatalf("static specs: %+v", static)
	}
	body, err := tools.Execute(context.Background(), aiCall("load_skill", `{"name":"plan"}`))
	if err != nil || !strings.Contains(body, "body text") {
		t.Fatalf("skill body=%q err=%v", body, err)
	}
}
