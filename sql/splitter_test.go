package sql_test

import (
	"errors"
	"io"
	"strings"
	"testing"

	"db-g/sql"
)

func collect(t *testing.T, kind, text string) []string {
	t.Helper()
	s := sql.NewSplitter(kind, strings.NewReader(text))
	var out []string
	for {
		st, err := s.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatalf("Next: %v", err)
		}
		out = append(out, st.Text)
	}
}

func TestSplitterBasics(t *testing.T) {
	got := collect(t, "sqlite", "SELECT 1; SELECT ';' AS x; -- c;\n")
	if len(got) != 2 || got[0] != "SELECT 1" || got[1] != "SELECT ';' AS x" {
		t.Fatalf("got %#v", got)
	}
}

func TestSplitterPostgresDollarQuote(t *testing.T) {
	text := `CREATE FUNCTION f() RETURNS int AS $fn$
BEGIN
  RETURN $1; -- not a separator
END;
$fn$ LANGUAGE plpgsql;
SELECT 2;`
	got := collect(t, "postgres", text)
	if len(got) != 2 {
		t.Fatalf("got %d: %#v", len(got), got)
	}
	if !strings.Contains(got[0], "RETURN $1") || !strings.HasPrefix(got[1], "SELECT 2") {
		t.Fatalf("bad split: %#v", got)
	}
}

func TestSplitterMySQLBackslashAndHash(t *testing.T) {
	got := collect(t, "mysql", "SELECT 'a\\';b'; # c;\nSELECT 2;")
	if len(got) != 2 || !strings.Contains(got[0], "a\\';b") {
		t.Fatalf("got %#v", got)
	}
}

func TestSplitterMySQLDelimiter(t *testing.T) {
	text := `DELIMITER $$
CREATE TRIGGER tr AFTER INSERT ON t FOR EACH ROW BEGIN
  INSERT INTO a VALUES (NEW.id, ';');
END$$
DELIMITER ;
SELECT 1;`
	got := collect(t, "mysql", text)
	if len(got) != 2 {
		t.Fatalf("got %#v", got)
	}
	if !strings.Contains(got[0], "BEGIN") || !strings.Contains(got[0], "END") {
		t.Fatalf("trigger split: %#v", got)
	}
}

func TestSplitterSQLiteTriggerAndCase(t *testing.T) {
	text := `CREATE TRIGGER tr AFTER INSERT ON t BEGIN
  UPDATE u SET v = CASE WHEN NEW.x THEN 1 ELSE 2 END;
  INSERT INTO a VALUES (1);
END;
INSERT INTO t VALUES (1);`
	got := collect(t, "sqlite", text)
	if len(got) != 2 {
		t.Fatalf("got %#v", got)
	}
	if !strings.Contains(got[0], "CASE") || !strings.Contains(got[1], "INSERT INTO t") {
		t.Fatalf("bad split: %#v", got)
	}
}

func TestSplitterBOMAndIncomplete(t *testing.T) {
	got := collect(t, "sqlite", "\ufeffSELECT 1;")
	if len(got) != 1 || got[0] != "SELECT 1" {
		t.Fatalf("BOM: %#v", got)
	}
	s := sql.NewSplitter("sqlite", strings.NewReader("SELECT 'x"))
	if _, err := s.Next(); !errors.Is(err, sql.ErrIncompleteSQL) {
		t.Fatalf("expected incomplete, got %v", err)
	}
}

func TestSplitterLineNumbers(t *testing.T) {
	s := sql.NewSplitter("sqlite", strings.NewReader("\n\nSELECT 1;\n\nSELECT 2;"))
	first, err := s.Next()
	if err != nil || first.Line != 3 || first.Index != 1 {
		t.Fatalf("first: %+v err=%v", first, err)
	}
	second, err := s.Next()
	if err != nil || second.Line != 5 || second.Index != 2 {
		t.Fatalf("second: %+v err=%v", second, err)
	}
}

func TestSplitterMySQLCommentOnly(t *testing.T) {
	got := collect(t, "mysql", "# only a comment;\n-- another;\nSELECT 1;")
	if len(got) != 1 || !strings.Contains(got[0], "SELECT 1") {
		t.Fatalf("got %#v", got)
	}
}

func TestSplitterKeepsMultilineStringExact(t *testing.T) {
	got := collect(t, "postgres", "INSERT INTO t VALUES ('a\nb');")
	if len(got) != 1 || got[0] != "INSERT INTO t VALUES ('a\nb')" {
		t.Fatalf("got %#v", got)
	}
}

func TestSplitterDuckDBDollarQuote(t *testing.T) {
	text := "SELECT $$a;b$$ AS x; SELECT 2;"
	got := collect(t, "duckdb", text)
	if len(got) != 2 || got[0] != "SELECT $$a;b$$ AS x" || got[1] != "SELECT 2" {
		t.Fatalf("got %#v", got)
	}
}

func TestSplitterSQLServerBracketsAndGO(t *testing.T) {
	text := "SELECT [a;b], 'c;d' FROM t\nGO\nSELECT 2\nGO\n"
	got := collect(t, "sqlserver", text)
	if len(got) != 2 || !strings.Contains(got[0], "[a;b]") || !strings.HasPrefix(got[1], "SELECT 2") {
		t.Fatalf("got %#v", got)
	}
	incomplete := sql.NewSplitter("sqlserver", strings.NewReader("SELECT [x"))
	if _, err := incomplete.Next(); !errors.Is(err, sql.ErrIncompleteSQL) {
		t.Fatalf("bracket incomplete = %v", err)
	}
}

func TestSplitterOracleQQuoteAndPLSQLSlash(t *testing.T) {
	text := "SELECT q'[a;b]' FROM dual;\nCREATE OR REPLACE PROCEDURE p AS BEGIN NULL; NULL; END;\n/\nSELECT 2 FROM dual;\n"
	got := collect(t, "oracle", text)
	if len(got) != 3 {
		t.Fatalf("got %d: %#v", len(got), got)
	}
	if !strings.Contains(got[0], "q'[a;b]'") || !strings.Contains(got[1], "END;") || !strings.HasPrefix(got[2], "SELECT 2") {
		t.Fatalf("bad split: %#v", got)
	}
}
