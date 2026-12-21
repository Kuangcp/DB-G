package ui

import (
	"strings"
	"testing"
)

// 插入预览 SQL 落在我光标行的下一行，不从光标处切断当前行。
func TestInsertSQLGoesBelowCaretLine(t *testing.T) {
	a := newConsoleRoot(t)
	const before = "SELECT 1; SELECT 2;"
	a.setActiveText(before)
	a.setSelection(2, 2)

	const sql = `SELECT * FROM "users" LIMIT 200;`
	a.insertSQLAtCaret(sql)

	want := before + "\n" + sql
	if got := a.activeText(); got != want {
		t.Fatalf("插入位置不对:\n got %q\nwant %q", got, want)
	}
	start, _ := a.code.CaretRunes()
	if got := string([]rune(a.activeText())[:start]); !strings.HasSuffix(got, sql) {
		t.Fatalf("插入后光标不在新 SQL 末尾: %q", got)
	}
}

// 光标落在跨行语句内部时，插到整条语句结束行的下一行。
func TestInsertSQLGoesBelowMultiLineStatement(t *testing.T) {
	a := newConsoleRoot(t)
	const before = "SELECT *\nFROM users\nWHERE id = 1;\nSELECT 2;"
	a.setActiveText(before)
	caret := strings.Index(before, "FROM") + 2
	a.setSelection(caret, caret)

	const sql = `SELECT * FROM "orders" LIMIT 200;`
	a.insertSQLAtCaret(sql)

	want := "SELECT *\nFROM users\nWHERE id = 1;\n" + sql + "\nSELECT 2;"
	if got := a.activeText(); got != want {
		t.Fatalf("多行语句插入位置不对:\n got %q\nwant %q", got, want)
	}
}

func TestTerminateSQL(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"missing", "SELECT 1", "SELECT 1;"},
		{"already terminated", "SELECT 1;", "SELECT 1;"},
		{"trailing whitespace", "SELECT 1;  \n", "SELECT 1;"},
		{"multi-line", "SELECT *\nFROM users", "SELECT *\nFROM users;"},
		{"blank", " \n\t", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := terminateSQL(tc.in); got != tc.want {
				t.Fatalf("terminateSQL(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestInsertSQLOffset(t *testing.T) {
	tests := []struct {
		name  string
		text  string
		caret int
		want  int
	}{
		{"empty", "", 0, 0},
		{"inside single line", "SELECT 1;\nSELECT 2;", 3, 10},
		{"caret at line end", "SELECT 1;\nSELECT 2;", 9, 10},
		{"multi-line statement", "SELECT *\nFROM users\nWHERE id = 1;\nSELECT 2;", 12, 34},
		{"after statement on same line", "SELECT 1;  \nSELECT 2;", 11, 12},
		{"last line without newline", "SELECT 1;", 9, 9},
		{"blank line between statements", "SELECT 1;\n\nSELECT 2;", 10, 11},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := insertSQLOffset(tc.text, tc.caret); got != tc.want {
				t.Fatalf("insertSQLOffset(%q, %d) = %d, want %d", tc.text, tc.caret, got, tc.want)
			}
		})
	}
}
