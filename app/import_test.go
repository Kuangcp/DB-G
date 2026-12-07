package app_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"db-g/app"
)

func writeTempSQL(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "dump.sql")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestImportSQLiteRoundTrip(t *testing.T) {
	src := openEditSession(t)
	ctx := context.Background()
	for _, stmt := range []string{
		`CREATE TABLE users (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, payload BLOB)`,
		`CREATE INDEX users_name ON users(name)`,
		`CREATE VIEW active_users AS SELECT id, name FROM users`,
		`CREATE TABLE audit (id INTEGER PRIMARY KEY, user_id INTEGER REFERENCES users(id), note TEXT)`,
		`CREATE TRIGGER users_ai AFTER INSERT ON users BEGIN INSERT INTO audit(user_id, note) VALUES (new.id, 'created'); END`,
		`INSERT INTO users(name, payload) VALUES ('O''Reilly', X'00ff')`,
	} {
		if _, err := src.RunStatement(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	var buf []byte
	{
		var b writerBuffer
		if _, err := app.DumpDB(ctx, &b, src, app.DumpOptions{Kind: "sqlite", Mode: app.DumpBoth}, nil); err != nil {
			t.Fatal(err)
		}
		buf = b.Bytes()
	}
	path := filepath.Join(t.TempDir(), "dump.sql")
	if err := os.WriteFile(path, buf, 0o600); err != nil {
		t.Fatal(err)
	}
	dst := openEditSession(t)
	res, err := app.ImportSQLFile(ctx, path, dst, app.ImportOptions{Kind: "sqlite"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Statements == 0 || res.Tables != 2 {
		t.Fatalf("result: %+v", res)
	}
	got, err := dst.RunStatement(ctx, `SELECT name, hex(payload) FROM users`)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Rows) != 1 || got.Rows[0][0] != "O'Reilly" {
		t.Fatalf("rows: %#v", got.Rows)
	}
}

func TestImportEncryptedRoundTrip(t *testing.T) {
	src := openEditSession(t)
	ctx := context.Background()
	if _, err := src.RunStatement(ctx, `CREATE TABLE t (id INTEGER PRIMARY KEY, v TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := src.RunStatement(ctx, `INSERT INTO t(id, v) VALUES (1, 'x')`); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "dump.sql.enc")
	if _, err := app.WriteDumpFile(ctx, path, src, app.DumpOptions{Kind: "sqlite", Mode: app.DumpBoth, Passphrase: "s3cret"}, nil); err != nil {
		t.Fatal(err)
	}
	dst := openEditSession(t)
	if _, err := app.ImportSQLFile(ctx, path, dst, app.ImportOptions{Kind: "sqlite", Passphrase: "bad"}, nil); !errorsIs(err, app.ErrWrongPassphrase) {
		t.Fatalf("wrong passphrase: %v", err)
	}
	dst2 := openEditSession(t)
	if _, err := app.ImportSQLFile(ctx, path, dst2, app.ImportOptions{Kind: "sqlite", Passphrase: "s3cret"}, nil); err != nil {
		t.Fatal(err)
	}
	got, err := dst2.RunStatement(ctx, `SELECT v FROM t`)
	if err != nil || len(got.Rows) != 1 || got.Rows[0][0] != "x" {
		t.Fatalf("rows=%#v err=%v", got, err)
	}
}

func TestImportContinueOnError(t *testing.T) {
	path := writeTempSQL(t, "CREATE TABLE a (id INTEGER);\nINSERT INTO missing VALUES (1);\nCREATE TABLE b (id INTEGER);\n")
	dst := openEditSession(t)
	res, err := app.ImportSQLFile(context.Background(), path, dst, app.ImportOptions{Kind: "sqlite", ContinueOnError: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Failed != 1 || res.Tables != 2 {
		t.Fatalf("result: %+v", res)
	}
	if _, err := dst.RunStatement(context.Background(), `SELECT * FROM b`); err != nil {
		t.Fatalf("b not created: %v", err)
	}
}

type writerBuffer struct{ b []byte }

func (w *writerBuffer) Write(p []byte) (int, error) { w.b = append(w.b, p...); return len(p), nil }
func (w *writerBuffer) Bytes() []byte               { return w.b }

func errorsIs(err, target error) bool {
	for err != nil {
		if err == target {
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

func TestWriteDumpFilePlainAndEncryptedDetection(t *testing.T) {
	src := openEditSession(t)
	ctx := context.Background()
	if _, err := src.RunStatement(ctx, `CREATE TABLE t (id INTEGER PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	plain := filepath.Join(dir, "plain.sql")
	if _, err := app.WriteDumpFile(ctx, plain, src, app.DumpOptions{Kind: "sqlite", Mode: app.DumpBoth}, nil); err != nil {
		t.Fatal(err)
	}
	if enc, err := app.IsEncryptedDump(plain); err != nil || enc {
		t.Fatalf("plain detection: %v %v", enc, err)
	}
	encPath := filepath.Join(dir, "enc.sql.enc")
	if _, err := app.WriteDumpFile(ctx, encPath, src, app.DumpOptions{Kind: "sqlite", Mode: app.DumpBoth, Passphrase: "pw"}, nil); err != nil {
		t.Fatal(err)
	}
	if enc, err := app.IsEncryptedDump(encPath); err != nil || !enc {
		t.Fatalf("encrypted detection: %v %v", enc, err)
	}
	dst := openEditSession(t)
	if _, err := app.ImportSQLFile(ctx, encPath, dst, app.ImportOptions{Kind: "sqlite", Passphrase: "pw"}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestImportStopsAndRollsBackTransaction(t *testing.T) {
	path := writeTempSQL(t, "BEGIN;\nCREATE TABLE a (id INTEGER);\nINSERT INTO missing VALUES (1);\nCOMMIT;\n")
	dst := openEditSession(t)
	if _, err := app.ImportSQLFile(context.Background(), path, dst, app.ImportOptions{Kind: "sqlite"}, nil); err == nil {
		t.Fatal("expected import error")
	}
	res, err := dst.RunStatement(context.Background(), `SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'a'`)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 0 {
		t.Fatalf("transaction should roll back table a: %#v", res.Rows)
	}
}
