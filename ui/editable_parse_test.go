package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"db-g/app"
)

func TestCtrlShiftNSetsSelectedCellsNull(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	if _, err := a.testSession(t).RunStatement(t.Context(), "INSERT INTO users (id, name) VALUES (1,'alice'),(2,'bob')"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT id, name FROM users ORDER BY id")
	a.grid.row = 0
	a.grid.state.Cells = ui.ColumnRange{Cursor: "name", Anchor: "name"}
	a.grid.cells.Set(ui.ColumnRange{Cursor: "name", Anchor: "name"})
	a.grid.chosen.Clear()
	a.grid.chosen.Add(0)
	a.grid.chosen.Add(1)
	tt.Frame()
	tt.Key(ui.Ctrl|ui.Shift, ui.KeyN)
	tt.Frame()

	for row := 0; row < 2; row++ {
		v, ok := a.editSet().Cells[app.CellKey{Row: row, Col: 1}]
		if !ok || v != nil {
			t.Fatalf("row %d name must be pending NULL, got %v (set=%v)", row, v, ok)
		}
	}
	lines, err := a.previewEdits()
	if err != nil || len(lines) != 2 {
		t.Fatalf("preview: %v err=%v", lines, err)
	}
	for _, line := range lines {
		if !strings.Contains(line, `SET "name" = NULL`) {
			t.Fatalf("preview must set NULL: %q", line)
		}
	}
}

func TestCtrlShiftNSkipsNotNullColumn(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	s := a.testSession(t)
	if _, err := s.RunStatement(t.Context(), "CREATE TABLE strict (id INTEGER PRIMARY KEY, code TEXT NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RunStatement(t.Context(), "INSERT INTO strict (id, code) VALUES (1,'x')"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT id, code FROM strict")
	a.grid.row = 0
	a.grid.state.Cells = ui.ColumnRange{Cursor: "code", Anchor: "code"}
	a.grid.cells.Set(ui.ColumnRange{Cursor: "code", Anchor: "code"})
	a.grid.chosen.Clear()
	a.grid.chosen.Add(0)
	tt.Frame()
	tt.Key(ui.Ctrl|ui.Shift, ui.KeyN)
	tt.Frame()
	if _, ok := a.editSet().Cells[app.CellKey{Row: 0, Col: 1}]; ok {
		t.Fatal("NOT NULL column must not be marked as NULL")
	}
	if !strings.Contains(a.consoleErr, "不可为空") {
		t.Fatalf("expected NOT NULL hint, got %q", a.consoleErr)
	}
}

func TestEditingNullStartsWithEmptyText(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	if _, err := a.testSession(t).RunStatement(t.Context(), "INSERT INTO users (id, name) VALUES (1, NULL)"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT id, name FROM users")
	_ = tt
	r := a.currentRuntime().Result()
	if r == nil || a.grid.plan == nil {
		t.Fatalf("precondition: result=%v plan=%v reason=%q", r, a.grid.plan, a.grid.readonly)
	}
	a.beginEditAt(r, 0, 1)
	if !a.edit.InlineOn || a.edit.InlineText.Get() != "" {
		t.Fatalf("NULL cell must open an empty editor, got inline=%v text=%q", a.edit.InlineOn, a.edit.InlineText.Get())
	}
	a.commitInlineEdit()
	if _, ok := a.editSet().Cells[app.CellKey{Row: 0, Col: 1}]; ok {
		t.Fatal("saving an empty editor over NULL must not create a fake change")
	}
}

func TestParseEditValueKeepsDatetimeStrings(t *testing.T) {
	cases := []struct {
		in   string
		want any
	}{
		{"2026-10-09 19:17:45", "2026-10-09 19:17:45"},
		{"2026-10-09T19:17:45+08:00", "2026-10-09T19:17:45+08:00"},
		{"42", int64(42)},
		{"-7", int64(-7)},
		{"3.5", 3.5},
		{"12abc", "12abc"},
		{"NULL", nil},
	}
	for _, c := range cases {
		if got := parseEditValue(c.in); got != c.want {
			t.Fatalf("parseEditValue(%q) = %#v (%T), want %#v", c.in, got, got, c.want)
		}
	}
}

// 解析必须看列类型而不是输入的样子：TEXT 列里的 123 是字符串，INTEGER 列里的
// 123 是数字；时间列保留文本，交给提交时规范化。
func TestParseCellTextUsesColumnType(t *testing.T) {
	a := openForSelection(t)
	plan := &app.EditPlan{
		Kind:     "sqlite",
		Table:    "foo",
		Columns:  []string{"id", "name", "score", "flag", "created"},
		Types:    []string{"INTEGER", "TEXT", "REAL", "BOOLEAN", "DATETIME"},
		Editable: []bool{false, true, true, true, true},
		Nullable: []bool{false, true, true, true, true},
	}
	a.grid.plan = plan
	cases := []struct {
		col  int
		in   string
		want any
	}{
		{1, "123", "123"},      // TEXT 保持字符串
		{0, "123", int64(123)}, // INTEGER 变数字
		{2, "3.5", 3.5},        // REAL 变浮点
		{2, "abc", "abc"},      // 非法值留给按列校验报错
		{3, "true", true},      // BOOLEAN 认 true
		{3, "0", false},        // 与 1 等价
		{4, "2026-12-04 12:02:34", "2026-12-04 12:02:34"}, // 时间保留文本
	}
	for _, c := range cases {
		got := a.parseCellText(c.col, c.in)
		if got != c.want {
			t.Fatalf("col %d %q -> %#v (%T), want %#v", c.col, c.in, got, got, c.want)
		}
	}
	if got := a.parseCellText(1, "NULL"); got != nil {
		t.Fatalf("NULL -> %#v", got)
	}
	if msg := a.cellTextError(2, "abc"); msg == "" {
		t.Fatal("illegal real must be reported")
	}
	if msg := a.cellTextError(1, "123"); msg != "" {
		t.Fatalf("text column accepts 123: %q", msg)
	}
}

// 端到端：TEXT 列里输入 123，生成的 INSERT 参数是字符串；预览也是 '123'。
func TestInsertIntoTextColumnKeepsString(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	if _, err := a.testSession(t).RunStatement(t.Context(),
		"CREATE TABLE foo (id INTEGER NOT NULL PRIMARY KEY, name TEXT)"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT id, name FROM foo")
	if a.grid.plan == nil {
		t.Fatalf("table must be editable: %q", a.grid.readonly)
	}
	tt.Frame()
	a.addInsertRow(a.currentRuntime().Result())
	tt.Frame()
	idx := len(a.editSet().Inserts) - 1
	a.editSet().SetInsertCell(idx, 0, int64(1))
	a.commitCellEdit(-1-idx, 1, "123")
	tt.Frame()

	ops, err := a.editSet().BuildOps(a.grid.plan, a.rowsForPlan())
	if err != nil {
		t.Fatal(err)
	}
	if len(ops) != 1 || ops[0].Args[1] != "123" {
		t.Fatalf("insert args = %#v (want TEXT '123')", ops[0].Args)
	}
	preview, err := a.previewEdits()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(preview[0], "'123'") {
		t.Fatalf("preview = %q", preview[0])
	}
	if err := a.applyEditsSync(); err != nil {
		t.Fatal(err)
	}
	r, err := a.testSession(t).RunStatement(t.Context(), "SELECT id, name, typeof(name) FROM foo")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Rows) != 1 || r.Rows[0][1] != "123" || r.Rows[0][2] != "text" {
		t.Fatalf("stored row = %#v", r.Rows)
	}
}

// 数字列编辑框里的 "42" 生成数字参数；非法值在提交到编辑集前就提示。
func TestEditIntegerColumnAndRejectBadValue(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	if _, err := a.testSession(t).RunStatement(t.Context(),
		"CREATE TABLE nums (id INTEGER PRIMARY KEY, n INTEGER)"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.testSession(t).RunStatement(t.Context(), "INSERT INTO nums VALUES (1, 5)"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT id, n FROM nums")
	tt.Frame()
	a.commitCellEdit(0, 1, "42")
	ops, err := a.editSet().BuildOps(a.grid.plan, a.rowsForPlan())
	if err != nil || len(ops) != 1 || ops[0].Args[0] != int64(42) {
		t.Fatalf("ops = %+v err=%v", ops, err)
	}
	a.commitCellEdit(0, 1, "abc")
	if a.consoleErr == "" {
		t.Fatal("bad value must be reported before commit")
	}
	ops, err = a.editSet().BuildOps(a.grid.plan, a.rowsForPlan())
	if err != nil || ops[0].Args[0] != int64(42) {
		t.Fatalf("rejected edit must not replace the pending value: %+v err=%v", ops, err)
	}
}
