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

// 编辑过但未提交的单元格：Ctrl+C 复制编辑后的值，再粘贴到别处。
func TestCopyEditedCellThenPaste(t *testing.T) {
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
	a.setCellEdit(0, 1, "alice2")
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyC)
	tt.Frame()
	if got := tt.Clipboard(); got != "alice2" {
		t.Fatalf("Ctrl+C copied %q, want the edited value", got)
	}
	if err := tt.Click("bob"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyV)
	tt.Frame()
	if got := a.editSet().Cells[app.CellKey{Row: 1, Col: 1}]; got != "alice2" {
		t.Fatalf("pasted value = %#v", got)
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

// 右键菜单的复制/粘贴与 Ctrl+C / Ctrl+V 行为一致。
func TestResultMenuCopyPaste(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	if _, err := a.testSession(t).RunStatement(t.Context(),
		"INSERT INTO users (id, name) VALUES (1, 'alice'), (2, 'bob')"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT id, name FROM users ORDER BY id")
	if err := tt.RightClick("alice"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem(locales.MenuCopy()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := tt.Clipboard(); got != "alice" {
		t.Fatalf("menu copy = %q", got)
	}
	tt.SetClipboard("alice2")
	if err := tt.RightClick("alice"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem(locales.MenuPaste()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := a.editSet().Cells[app.CellKey{Row: 0, Col: 1}]; got != "alice2" {
		t.Fatalf("menu paste = %v (edits %+v)", got, a.editSet().Cells)
	}
}

// 粘贴后非光标格的待提交文本要用 AccentText；否则在整块 Accent 背景上看不见。
func TestPastedCellTextContrast(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	if _, err := a.testSession(t).RunStatement(t.Context(),
		"INSERT INTO users (id, name) VALUES (1, 'alice'), (2, 'bob')"); err != nil {
		t.Fatal(err)
	}
	a.setActiveText("SELECT id, name FROM users ORDER BY id")
	a.setSelection(0, len([]rune("SELECT id, name FROM users ORDER BY id")))
	tt, thp := newRootTesterTheme(t, a, 1400, 800)
	th := *thp
	tt.Frame()
	a.runSQL()
	pollResult(t, a, tt)
	tt.Frame()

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

	if err := tt.Click("alice2"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	r, ok := tt.Find("alice2")
	if !ok {
		t.Fatalf("pasted cell not rendered: %q", tt.Texts())
	}
	if !rectHasColorNear(tt.Image(), r, th.AccentText, 10) {
		t.Fatalf("pasted cell text is invisible on the accent block: rect=%+v", r)
	}
}

// 新增行的单元格也要能接收粘贴；之前只按结果行取选区，新增行直接被跳过。
func TestPasteIntoInsertRowCell(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	if _, err := a.testSession(t).RunStatement(t.Context(), "DELETE FROM users"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT id, name FROM users")
	r := a.currentRuntime().Result()
	a.addInsertRow(r)
	a.edit.InlineText.Set("seed")
	a.commitInlineEdit()
	a.setCellEdit(-1, 0, int64(77))
	tt.Frame()
	tt.Frame()
	if err := tt.Click("seed"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.SetClipboard("pasted")
	tt.Key(ui.Ctrl, ui.KeyV)
	tt.Frame()
	if got := a.editSet().Inserts[0][1]; got != "pasted" {
		t.Fatalf("pasted insert cell = %#v", a.editSet().Inserts[0])
	}
}

// 从新增行的一格向右展开粘贴多列，主键列也要能接收。
func TestPasteBlockIntoInsertRow(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	if _, err := a.testSession(t).RunStatement(t.Context(), "DELETE FROM users"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT id, name FROM users")
	r := a.currentRuntime().Result()
	a.addInsertRow(r)
	a.edit.InlineText.Set("seed")
	a.commitInlineEdit()
	a.setCellEdit(-1, 0, int64(77))
	tt.Frame()
	tt.Frame()
	if err := tt.Click("77"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.SetClipboard("88\tneo")
	tt.Key(ui.Ctrl, ui.KeyV)
	tt.Frame()
	ins := a.editSet().Inserts[0]
	if ins[0] != int64(88) || ins[1] != "neo" {
		t.Fatalf("pasted insert row = %#v", ins)
	}
}

// AI 面板打开（并排的非模态区域）但焦点在结果表格时，Ctrl+V 仍要粘贴到单元格。
// 曾经用 Chat.open 判断，面板一开结果区粘贴就静默失效。
func TestPasteWithAIPanelOpen(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	if _, err := a.testSession(t).RunStatement(t.Context(),
		"INSERT INTO users (id, name) VALUES (1, 'alice'), (2, 'bob')"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT id, name FROM users ORDER BY id")
	a.ai.Chat.open = true
	a.bumpAILayout()
	tt.Frame()
	if err := tt.Click("alice"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.SetClipboard("alice2")
	tt.Key(ui.Ctrl, ui.KeyV)
	tt.Frame()
	if got := a.editSet().Cells[app.CellKey{Row: 0, Col: 1}]; got != "alice2" {
		t.Fatalf("AI 面板打开时粘贴失效: %#v", a.editSet().Cells)
	}
}
