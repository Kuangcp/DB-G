package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// 单格选中 Ctrl+V：只改那一格，仍是待提交改动。
func TestPasteSingleCell(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	if _, err := a.testSession(t).RunStatement(t.Context(),
		"INSERT INTO users (id, name) VALUES (1, 'alice'), (2, 'bob')"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT id, name FROM users ORDER BY id")
	if err := tt.Click("alice"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.SetClipboard("alice2")
	tt.Key(ui.Ctrl, ui.KeyV)
	tt.Frame()
	got, ok := a.editSet().Cells[app.CellKey{Row: 0, Col: 1}]
	if !ok || got != "alice2" {
		t.Fatalf("pasted cell: %+v", a.editSet().Cells)
	}
	if a.editSet().Count() != 1 {
		t.Fatalf("edit count = %d", a.editSet().Count())
	}
	if err := a.applyEditsSync(); err != nil {
		t.Fatal(err)
	}
	r, err := a.testSession(t).RunStatement(t.Context(), "SELECT name FROM users WHERE id = 1")
	if err != nil || r.Rows[0][0] != "alice2" {
		t.Fatalf("db value: %+v err=%v", r, err)
	}
}

// 选中多行 Ctrl+V：按 TSV 写进待提交改动，提交时一次事务改多行。
func TestPasteMultipleRows(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	if _, err := a.testSession(t).RunStatement(t.Context(),
		"INSERT INTO users (id, name) VALUES (1, 'alice'), (2, 'bob')"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT id, name FROM users ORDER BY id")
	if err := tt.Click("alice"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ClickWith(ui.Shift, "bob"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.SetClipboard("alice2\nbob2")
	tt.Key(ui.Ctrl, ui.KeyV)
	tt.Frame()
	es := a.editSet()
	if got := es.Cells[app.CellKey{Row: 0, Col: 1}]; got != "alice2" {
		t.Fatalf("row 0 name = %v (edits %+v)", got, es.Cells)
	}
	if got := es.Cells[app.CellKey{Row: 1, Col: 1}]; got != "bob2" {
		t.Fatalf("row 1 name = %v (edits %+v)", got, es.Cells)
	}
	if err := a.applyEditsSync(); err != nil {
		t.Fatal(err)
	}
	r, err := a.testSession(t).RunStatement(t.Context(), "SELECT name FROM users ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Rows) != 2 || r.Rows[0][0] != "alice2" || r.Rows[1][0] != "bob2" {
		t.Fatalf("db rows: %+v", r.Rows)
	}
}

// 选中一格粘贴多行：以该格为左上角向下展开。
func TestPasteBlockFromSingleCell(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	if _, err := a.testSession(t).RunStatement(t.Context(),
		"INSERT INTO users (id, name) VALUES (1, 'alice'), (2, 'bob')"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT id, name FROM users ORDER BY id")
	if err := tt.Click("alice"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.SetClipboard("alice2\nbob2")
	tt.Key(ui.Ctrl, ui.KeyV)
	tt.Frame()
	es := a.editSet()
	if got := es.Cells[app.CellKey{Row: 0, Col: 1}]; got != "alice2" {
		t.Fatalf("row 0 = %v (edits %+v)", got, es.Cells)
	}
	if got := es.Cells[app.CellKey{Row: 1, Col: 1}]; got != "bob2" {
		t.Fatalf("row 1 = %v (edits %+v)", got, es.Cells)
	}
}

// 不可写的查询（无主键视图）粘贴时提示无法批量更新，不产生改动。
func TestPasteUnavailableWithoutPrimaryKey(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	if _, err := a.testSession(t).RunStatement(t.Context(),
		"INSERT INTO users (id, name) VALUES (1, 'alice')"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.testSession(t).RunStatement(t.Context(),
		"CREATE VIEW v_users AS SELECT id, name FROM users"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT id, name FROM v_users")
	if err := tt.Click("alice"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.SetClipboard("alice2")
	tt.Key(ui.Ctrl, ui.KeyV)
	tt.Frame()
	if a.editSet().Count() != 0 {
		t.Fatalf("read-only query must not change cells: %+v", a.editSet().Cells)
	}
	if !strings.Contains(a.consoleErr, locales.EditBatchUnavailable("")) {
		t.Fatalf("expected batch unavailable message, got %q", a.consoleErr)
	}
}
