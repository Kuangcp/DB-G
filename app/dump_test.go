package app_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"db-g/app"
)

func TestDumpSQLiteStructureAndData(t *testing.T) {
	s := openEditSession(t)
	ctx := context.Background()
	for _, stmt := range []string{
		`CREATE TABLE users (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, payload BLOB, total INTEGER GENERATED ALWAYS AS (id * 2) VIRTUAL)`,
		`CREATE INDEX users_name ON users(name)`,
		`CREATE VIEW active_users AS SELECT id, name FROM users`,
		`CREATE TABLE audit (id INTEGER PRIMARY KEY, user_id INTEGER REFERENCES users(id), note TEXT)`,
		`CREATE TRIGGER users_ai AFTER INSERT ON users BEGIN INSERT INTO audit(user_id, note) VALUES (new.id, 'created'); END`,
		`INSERT INTO users(name, payload) VALUES ('O''Reilly', X'00ff')`,
	} {
		if _, err := s.RunStatement(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	var buf bytes.Buffer
	res, err := app.DumpDB(ctx, &buf, s, app.DumpOptions{Kind: "sqlite", Schemas: []string{""}, Mode: app.DumpBoth}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Tables != 2 || res.Rows != 2 {
		t.Fatalf("result: %+v", res)
	}
	out := buf.String()
	for _, want := range []string{
		"CREATE TABLE users",
		"CREATE INDEX users_name",
		"CREATE VIEW active_users",
		"CREATE TRIGGER users_ai",
		"INSERT INTO \"users\"",
		"X'00ff'",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("dump missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, `"total"`) {
		t.Fatalf("generated column must not be inserted:\n%s", out)
	}
	if strings.Index(out, "CREATE TABLE users") > strings.Index(out, "INSERT INTO \"users\"") {
		t.Fatalf("table DDL must precede data:\n%s", out)
	}
	if strings.Index(out, "INSERT INTO \"users\"") > strings.Index(out, "CREATE TRIGGER") {
		t.Fatalf("trigger must be created after data:\n%s", out)
	}
}

func TestDumpSQLiteDataOnly(t *testing.T) {
	s := openEditSession(t)
	ctx := context.Background()
	if _, err := s.RunStatement(ctx, `CREATE TABLE t (id INTEGER PRIMARY KEY, v TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RunStatement(ctx, `INSERT INTO t(id, v) VALUES (1, 'a')`); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if _, err := app.DumpDB(ctx, &buf, s, app.DumpOptions{Kind: "sqlite", Mode: app.DumpData}, nil); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if strings.Contains(out, "CREATE TABLE") {
		t.Fatalf("data-only dump has DDL:\n%s", out)
	}
	if !strings.Contains(out, `INSERT INTO "t"`) {
		t.Fatalf("data-only dump missing insert:\n%s", out)
	}
}

func TestDumpSQLiteStructureOnly(t *testing.T) {
	s := openEditSession(t)
	ctx := context.Background()
	if _, err := s.RunStatement(ctx, `CREATE TABLE t (id INTEGER PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RunStatement(ctx, `INSERT INTO t(id) VALUES (1)`); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if _, err := app.DumpDB(ctx, &buf, s, app.DumpOptions{Kind: "sqlite", Mode: app.DumpStructure}, nil); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "CREATE TABLE t") || strings.Contains(out, "INSERT INTO") {
		t.Fatalf("structure-only dump wrong:\n%s", out)
	}
}
