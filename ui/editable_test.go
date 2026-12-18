package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

func runEditQuery(t *testing.T, a *root, sql string) *testRootTester {
	t.Helper()
	a.setActiveText(sql)
	a.setSelection(0, len([]rune(sql)))
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	a.runSQL()
	pollResult(t, a, tt)
	tt.Frame()
	return tt
}

func TestEditPlanGating(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	runEditQuery(t, a, "SELECT id, name FROM users")
	if a.grid.plan == nil {
		t.Fatalf("single table with pk must be editable: %q", a.grid.readonly)
	}
	// JOIN → 只读
	if _, err := a.testSession(t).RunStatement(t.Context(), "CREATE TABLE other (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT u.id, u.name FROM users u JOIN other o ON o.id = u.id")
	tt.Frame()
	if a.grid.plan != nil || !strings.Contains(a.grid.readonly, "单表") {
		t.Fatalf("join must be read-only: plan=%v reason=%q", a.grid.plan, a.grid.readonly)
	}
	// 视图 → 只读（无主键）
	if _, err := a.testSession(t).RunStatement(t.Context(), "CREATE VIEW v_users AS SELECT id, name FROM users"); err != nil {
		t.Fatal(err)
	}
	tt = runEditQuery(t, a, "SELECT id, name FROM v_users")
	tt.Frame()
	if a.grid.plan != nil {
		t.Fatalf("view must be read-only: %+v", a.grid.plan)
	}
}

func TestEditCellCommitThroughUI(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	if _, err := a.testSession(t).RunStatement(t.Context(), "INSERT INTO users (id, name) VALUES (1, 'alice')"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT id, name FROM users")
	if a.grid.plan == nil {
		t.Fatalf("not editable: %q", a.grid.readonly)
	}
	a.setCellEdit(0, 1, "alice2")
	lines, err := a.previewEdits()
	if err != nil || len(lines) != 1 || !strings.Contains(lines[0], "alice2") {
		t.Fatalf("preview: %v err=%v", lines, err)
	}
	if err := a.applyEditsSync(); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	r, err := a.testSession(t).RunStatement(t.Context(), "SELECT name FROM users WHERE id = 1")
	if err != nil || r.Rows[0][0] != "alice2" {
		t.Fatalf("db value: %+v err=%v", r, err)
	}
	if a.editSet().Count() != 0 {
		t.Fatal("overlay must be cleared after commit")
	}
}

// 刷新会丢弃旧改动集并新建 map；持久表格必须读当前 map，
// 否则待提交的空串/NULL 仍显示旧值，而提交预览已经正确。
func TestCellDisplayUsesCurrentEditSetAfterRefresh(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	if _, err := a.testSession(t).RunStatement(t.Context(), "INSERT INTO users (id, name) VALUES (1, 'user')"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT id, name FROM users")
	rt := a.currentRuntime()
	r := rt.Result()
	a.discardEditState(a.gridRuntimeID())
	a.ensureEditState(r)
	a.setCellEdit(0, 1, "")
	tt.Frame()
	if tt.HasExactText("user") {
		t.Fatalf("清空后仍显示旧值: %q", tt.Texts())
	}
	a.setCellEdit(0, 1, nil)
	tt.Frame()
	if !tt.HasExactText("NULL") || tt.HasExactText("user") {
		t.Fatalf("设为 NULL 后显示错误: %q", tt.Texts())
	}
}

func TestEditInsertAndDeleteThroughUI(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	if _, err := a.testSession(t).RunStatement(t.Context(), "INSERT INTO users (id, name) VALUES (1, 'alice')"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT id, name FROM users")
	_ = tt
	ins := a.addInsertRow(a.currentRuntime().Result())
	a.editSet().Inserts[ins][0] = int64(2)
	a.editSet().Inserts[ins][1] = "bob"
	a.deleteRow(0)
	if err := a.applyEditsSync(); err != nil {
		t.Fatal(err)
	}
	r, err := a.testSession(t).RunStatement(t.Context(), "SELECT id, name FROM users ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Rows) != 1 || r.Rows[0][0] != int64(2) || r.Rows[0][1] != "bob" {
		t.Fatalf("rows: %v", r.Rows)
	}
}

// 新增行必须能逐格编辑（包括主键列），不能只是画一行空文本。
func TestEditInsertRowCellsThroughUI(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	if _, err := a.testSession(t).RunStatement(t.Context(), "DELETE FROM users"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT id, name FROM users")
	r := a.currentRuntime().Result()
	ins := a.addInsertRow(r)
	if ins != 0 || !a.edit.InlineOn || a.edit.InlineRow != -1 || a.edit.InlineCol != 1 {
		t.Fatalf("add row should edit first non-pk column: ins=%d inline=%v row=%d col=%d",
			ins, a.edit.InlineOn, a.edit.InlineRow, a.edit.InlineCol)
	}
	a.edit.InlineText.Set("bob")
	a.commitInlineEdit()
	if got, ok := a.editSet().Inserts[0][1]; !ok || got != "bob" {
		t.Fatalf("insert name: %v %v", got, ok)
	}
	// 主键列对已有行只读，但对新增行必须可填。
	a.beginEditAt(r, -1, 0)
	if !a.edit.InlineOn || a.edit.InlineRow != -1 || a.edit.InlineCol != 0 {
		t.Fatalf("insert pk editor: %v %d %d", a.edit.InlineOn, a.edit.InlineRow, a.edit.InlineCol)
	}
	a.edit.InlineText.Set("2")
	a.commitInlineEdit()
	if got, ok := a.editSet().Inserts[0][0]; !ok || got != int64(2) {
		t.Fatalf("insert pk: %v %v", got, ok)
	}
	lines, err := a.previewEdits()
	if err != nil || len(lines) != 1 || !strings.Contains(lines[0], `"id"`) || !strings.Contains(lines[0], `"name"`) {
		t.Fatalf("preview: %v err=%v", lines, err)
	}
	if err := a.applyEditsSync(); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	got, err := a.testSession(t).RunStatement(t.Context(), "SELECT id, name FROM users")
	if err != nil || len(got.Rows) != 1 || got.Rows[0][0] != int64(2) || got.Rows[0][1] != "bob" {
		t.Fatalf("inserted row: %+v err=%v", got, err)
	}
}

func TestEditDeleteInsertRow(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	runEditQuery(t, a, "SELECT id, name FROM users")
	r := a.currentRuntime().Result()
	a.addInsertRow(r)
	if len(a.editSet().Inserts) != 1 {
		t.Fatal("insert row missing")
	}
	a.grid.row = len(a.grid.view.apply(r)) // 新增行
	a.deleteSelectedRow(r)
	if len(a.editSet().Inserts) != 0 || a.editSet().Count() != 0 {
		t.Fatalf("insert row must be removed: %+v", a.editSet())
	}
}

func TestEditCommitFailureKeepsOverlay(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	if _, err := a.testSession(t).RunStatement(t.Context(), "INSERT INTO users (id, name) VALUES (1,'alice'),(2,'bob')"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.testSession(t).RunStatement(t.Context(), "CREATE UNIQUE INDEX ux_users_name ON users(name)"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT id, name FROM users ORDER BY id")
	tt.Frame()
	a.setCellEdit(0, 1, "bob") // 冲突
	if err := a.applyEditsSync(); err == nil {
		t.Fatal("conflict must fail")
	}
	if a.editSet().Count() == 0 {
		t.Fatal("failed commit must keep the overlay")
	}
	r, _ := a.testSession(t).RunStatement(t.Context(), "SELECT name FROM users ORDER BY id")
	if r.Rows[0][0] != "alice" || r.Rows[1][0] != "bob" {
		t.Fatalf("rollback must keep data: %v", r.Rows)
	}
}

func TestEditToolbarShowsUndoAndCommitOnlyWithChanges(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	if _, err := a.testSession(t).RunStatement(t.Context(), "INSERT INTO users (id, name) VALUES (1,'alice')"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT id, name FROM users")
	if tt.HasText(locales.EditUndoChanges()) || tt.HasText(locales.EditCommitN(1)) {
		t.Fatalf("undo/commit must stay hidden without changes: %q", tt.Texts())
	}
	editRect, ok := tt.Find(locales.EditCurrentCell())
	if !ok {
		t.Fatalf("edit-cell button missing: %q", tt.Texts())
	}
	pinRect, ok := tt.Find(locales.PinResult())
	if !ok {
		t.Fatalf("pin button missing: %q", tt.Texts())
	}
	if editRect.W > pinRect.W {
		t.Fatalf("edit icon should be as compact as pin: edit=%+v pin=%+v", editRect, pinRect)
	}
	a.setCellEdit(0, 1, "alice2")
	tt.Frame()
	if !tt.HasText(locales.EditUndoChanges()) || !tt.HasText(locales.EditCommitN(1)) {
		t.Fatalf("undo/commit should appear with changes: %q", tt.Texts())
	}
	if err := tt.Click(locales.EditUndoChanges()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.editSet().Count() != 0 {
		t.Fatalf("undo must clear pending edits: %d", a.editSet().Count())
	}
	if tt.HasText(locales.EditUndoChanges()) || tt.HasText(locales.EditCommitN(1)) {
		t.Fatalf("undo/commit should hide again after undo: %q", tt.Texts())
	}
}

func TestCommitThroughPreviewModal(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	if _, err := a.testSession(t).RunStatement(t.Context(), "INSERT INTO users (id, name) VALUES (1,'alice')"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT id, name FROM users")
	tt.Frame()
	a.setCellEdit(0, 1, "alice3")
	tt.Frame()
	if err := tt.Click("提交 (1)"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.edit.PreviewOpen || !tt.HasText("提交 1 条改动") {
		t.Fatalf("preview missing: %q", tt.Texts())
	}
	if err := tt.Click("确认提交"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	r, err := a.testSession(t).RunStatement(t.Context(), "SELECT name FROM users WHERE id = 1")
	if err != nil || r.Rows[0][0] != "alice3" {
		t.Fatalf("db value: %+v err=%v", r, err)
	}
}

func TestReadonlyReasonShownInToolbar(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	if _, err := a.testSession(t).RunStatement(t.Context(), "CREATE TABLE other2 (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT u.id FROM users u JOIN other2 o ON o.id = u.id")
	tt.Frame()
	found := false
	for _, s := range tt.Texts() {
		if strings.Contains(s, "只读") {
			found = true
		}
	}
	if !found {
		t.Fatalf("read-only hint missing: %q", tt.Texts())
	}
}

func TestCtrlDoubleClickEditsShortCellInline(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	if _, err := a.testSession(t).RunStatement(t.Context(), "INSERT INTO users (id, name) VALUES (1, 'alice')"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT id, name FROM users")
	if a.grid.plan == nil {
		t.Fatalf("not editable: %q", a.grid.readonly)
	}
	rect, ok := tt.Find("alice")
	if !ok {
		t.Fatalf("cell missing: %q", tt.Texts())
	}
	tt.HoldModifiers(ui.Ctrl)
	tt.ClickAtWith(ui.Ctrl, rect.X+2, rect.Y+2)
	tt.ClickAtWith(ui.Ctrl, rect.X+2, rect.Y+2)
	tt.Frame()
	tt.Frame()
	tt.HoldModifiers(0)
	if !a.edit.InlineOn || a.edit.CellOpen {
		t.Fatalf("short cell must edit inline: inline=%v modal=%v view=%v row=%d cursor=%q plan=%v err=%q", a.edit.InlineOn, a.edit.CellOpen, a.cellView.Open, a.grid.row, a.grid.state.Cells.Cursor, a.grid.plan, a.consoleErr)
	}
	if a.edit.InlineRow != 0 || a.edit.InlineCol != 1 {
		t.Fatalf("inline target = (%d,%d)", a.edit.InlineRow, a.edit.InlineCol)
	}
	tt.Type("2")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.edit.InlineOn {
		t.Fatal("Enter must finish inline editing")
	}
	if a.cellView.Open || a.edit.CellOpen {
		t.Fatalf("Enter must not open another panel: view=%v modal=%v", a.cellView.Open, a.edit.CellOpen)
	}
	got, ok := a.editSet().Cells[app.CellKey{Row: 0, Col: 1}]
	if !ok || got != "alice2" {
		t.Fatalf("pending edit = %#v, %v", got, ok)
	}
	tt.Frame()
	if !tt.HasText("alice2") {
		t.Fatalf("grid must show the pending value: %q", tt.Texts())
	}
	// 修改过的单元格被选中时底色是 Accent，文字必须用 AccentText，不能同色隐形。
	if err := tt.Click("alice2"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	cell, ok := tt.Find("alice2")
	if !ok {
		t.Fatalf("pending cell missing: %q", tt.Texts())
	}
	th := a.resolvedThemeFor(ui.LightTheme(), ui.Preferences{}).Theme
	if !rectHasColor(tt.Image(), cell, th.AccentText) {
		t.Fatalf("selected dirty cell text lacks contrast %v: %v", th.AccentText, cell)
	}
}

// 选择焦点变化不会重建单元格内容；待提交文字的颜色必须自己跟着选择走，
// 选中后从 Accent 换成 AccentText，否则同色看不见。
func TestDirtyCellTextFollowsSelectionWithoutRebuild(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	if _, err := a.testSession(t).RunStatement(t.Context(), "INSERT INTO users (id, name) VALUES (1, 'user')"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT id, name FROM users")
	th := a.resolvedThemeFor(ui.LightTheme(), ui.Preferences{}).Theme
	a.setCellEdit(0, 1, "user1")
	tt.Frame()

	// 只改表选择信号，不 bump result：单元格内容仍是旧节点。
	a.grid.chosen.Set(0, true)
	a.grid.cells.Set(ui.ColumnRange{Cursor: "name", Anchor: "name"})
	tt.Frame()
	cell, ok := tt.Find("user1")
	if !ok {
		t.Fatalf("pending cell missing: %q", tt.Texts())
	}
	if !rectHasColor(tt.Image(), cell, th.AccentText) {
		t.Fatalf("selected dirty text lacks contrast %v: %v", th.AccentText, cell)
	}
}

func TestCtrlDoubleClickLongCellOpensModal(t *testing.T) {
	a := openForSelection(t)
	long := strings.Repeat("长", inlineEditMaxRunes+1)
	if _, err := a.testSession(t).RunStatement(t.Context(), "INSERT INTO users (id, name) VALUES (1, '"+long+"')"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT id, name FROM users")
	if a.grid.plan == nil {
		t.Fatalf("not editable: %q", a.grid.readonly)
	}
	label := ""
	for _, text := range tt.Texts() {
		if strings.HasPrefix(text, "长") {
			label = text
			break
		}
	}
	rect, ok := tt.Find(label)
	if !ok {
		t.Fatalf("cell missing: %q", tt.Texts())
	}
	tt.HoldModifiers(ui.Ctrl)
	tt.ClickAtWith(ui.Ctrl, rect.X+2, rect.Y+2)
	tt.ClickAtWith(ui.Ctrl, rect.X+2, rect.Y+2)
	tt.Frame()
	tt.Frame()
	tt.HoldModifiers(0)
	if !a.edit.CellOpen || a.edit.InlineOn {
		t.Fatalf("long cell must open modal: modal=%v inline=%v view=%v row=%d cursor=%q plan=%v err=%q", a.edit.CellOpen, a.edit.InlineOn, a.cellView.Open, a.grid.row, a.grid.state.Cells.Cursor, a.grid.plan, a.consoleErr)
	}
	if a.edit.CellText != long {
		t.Fatalf("modal text = %q", a.edit.CellText)
	}
	if !tt.HasText("编辑 name · 第 1 行") {
		t.Fatalf("modal title missing: %q", tt.Texts())
	}
	if a.cellView.ModalW < 900 || a.cellView.ModalH < 560 {
		t.Fatalf("edit modal too narrow: %vx%v", a.cellView.ModalW, a.cellView.ModalH)
	}
	tt.Type("!")
	tt.Frame()
	if !strings.Contains(a.edit.CellEditor.Buffer.String(), "!") {
		t.Fatal("typing did not reach the modal editor")
	}
	a.edit.CellEditor.Buffer.Reset(long + "改")
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.edit.CellOpen {
		t.Fatal("save must close the edit modal")
	}
	got, ok := a.editSet().Cells[app.CellKey{Row: 0, Col: 1}]
	if !ok || got != long+"改" {
		t.Fatalf("saved edit = %#v, %v", got, ok)
	}
}

func TestCellViewerCloseIcon(t *testing.T) {
	a := newTestRoot()
	a.con.SetOutcome(&engine.QueryResult{
		IsQuery: true,
		Columns: []string{"v"},
		Rows:    [][]any{{"hello"}},
	}, "")
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	a.openCellViewer(a.con.Result(), 0, 0)
	tt.Frame()
	if !a.cellView.Open || !tt.HasText("hello") {
		t.Fatalf("viewer missing: %v %q", a.cellView.Open, tt.Texts())
	}
	if _, ok := tt.Find("复制原文"); !ok {
		t.Fatalf("copy icon missing: %q", tt.Texts())
	}
	if err := tt.Click("关闭"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.cellView.Open {
		t.Fatal("close icon must close the viewer")
	}
}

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

func TestNewExecutionDiscardsEditState(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	if _, err := a.testSession(t).RunStatement(t.Context(), "INSERT INTO users (id, name) VALUES (1,'alice'),(2,'bob')"); err != nil {
		t.Fatal(err)
	}
	runEditQuery(t, a, "SELECT id, name FROM users ORDER BY id")
	a.setCellEdit(0, 1, "alice2")
	a.grid.view.sortBy(a.currentRuntime().Result(), 1, true)
	a.grid.view.setFilter(1, "ali")
	if a.editSet().Count() == 0 {
		t.Fatal("precondition: pending edit")
	}
	tt := runEditQuery(t, a, "SELECT id, name FROM users WHERE id = 2")
	tt.Frame()
	if got := a.editSet().Count(); got != 0 {
		t.Fatalf("new execution must discard the old edit set, got %d pending changes", got)
	}
	if _, ok := a.editSet().Cells[app.CellKey{Row: 0, Col: 1}]; ok {
		t.Fatal("old pending cell leaked into the new result")
	}
	if len(a.grid.view.sorts) != 0 || len(a.grid.view.filters) != 0 || a.grid.view.quick != "" {
		t.Fatalf("view cache leaked: sorts=%v filters=%v quick=%q", a.grid.view.sorts, a.grid.view.filters, a.grid.view.quick)
	}
}

func TestPinnedResultKeepsEditState(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	if _, err := a.testSession(t).RunStatement(t.Context(), "INSERT INTO users (id, name) VALUES (1,'alice'),(2,'bob')"); err != nil {
		t.Fatal(err)
	}
	runEditQuery(t, a, "SELECT id, name FROM users ORDER BY id")
	a.setCellEdit(0, 1, "alice2")
	a.togglePin()
	if len(a.tabs.StmtRuns) != 1 || !a.tabs.StmtRuns[0].pinned {
		t.Fatalf("pin failed: %+v", a.tabs.StmtRuns)
	}
	pinID := a.tabs.StmtRuns[0].runtimeID
	if v, ok := a.editSet().Cells[app.CellKey{Row: 0, Col: 1}]; !ok || v != "alice2" {
		t.Fatalf("pending edit must follow the pin, got %v (set=%v)", v, ok)
	}

	tt := runEditQuery(t, a, "SELECT id, name FROM users WHERE id = 2")
	if got := a.editSet().Count(); got != 0 {
		t.Fatalf("new result must start clean, got %d pending changes", got)
	}

	found := false
	for i, run := range a.tabs.StmtRuns {
		if run.runtimeID == pinID {
			a.tabs.ActiveStmt = i
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("pinned run missing: %+v", a.tabs.StmtRuns)
	}
	tt.Frame()
	if a.grid.plan == nil {
		t.Fatalf("pinned result must stay editable: %q", a.grid.readonly)
	}
	if v, ok := a.editSet().Cells[app.CellKey{Row: 0, Col: 1}]; !ok || v != "alice2" {
		t.Fatalf("switching back must restore the pending edit, got %v (set=%v)", v, ok)
	}
}

func TestCommitSuccessStatusShownInResultToolbar(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	if _, err := a.testSession(t).RunStatement(t.Context(), "INSERT INTO users (id, name) VALUES (1,'alice')"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT id, name FROM users")
	a.setCellEdit(0, 1, "alice2")
	a.applyConfirmedEdits()
	for i := 0; i < 200; i++ {
		if !a.currentRuntime().Running() && a.currentRuntime().Result() != nil {
			break
		}
		tt.Frame()
	}
	tt.Frame()
	drainUI(t, a, tt)
	if a.consoleErr != "" {
		t.Fatalf("提交成功不应占用顶栏错误: %q", a.consoleErr)
	}
	if a.edit.Status != "提交成功" {
		t.Fatalf("edit status = %q", a.edit.Status)
	}
	if !tt.HasText("提交成功") {
		t.Fatalf("结果工具条缺少提交状态: %q", tt.Texts())
	}
}

// 双击预览/编辑的手势可配置：互换后普通双击编辑，Ctrl+双击预览。
func swapCellGestures(t *testing.T) (*root, *testRootTester, ui.Rect) {
	t.Helper()
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	if _, err := a.testSession(t).RunStatement(t.Context(), "INSERT INTO users (id, name) VALUES (1, 'alice')"); err != nil {
		t.Fatal(err)
	}
	a.setMouseBinding(mouseCellEdit, 0) // 默认预览↔编辑互换
	tt := runEditQuery(t, a, "SELECT id, name FROM users")
	if a.grid.plan == nil {
		t.Fatalf("not editable: %q", a.grid.readonly)
	}
	rect, ok := tt.Find("alice")
	if !ok {
		t.Fatalf("cell missing: %q", tt.Texts())
	}
	return a, tt, rect
}

func TestMouseDoubleClickPlainEditsWhenSwapped(t *testing.T) {
	a, tt, rect := swapCellGestures(t)
	tt.ClickAt(rect.X+2, rect.Y+2)
	tt.ClickAt(rect.X+2, rect.Y+2)
	tt.Frame()
	tt.Frame()
	if !a.edit.InlineOn || a.cellView.Open {
		t.Fatalf("普通双击应变成编辑: inline=%v view=%v", a.edit.InlineOn, a.cellView.Open)
	}
}

func TestMouseDoubleClickCtrlPreviewsWhenSwapped(t *testing.T) {
	a, tt, rect := swapCellGestures(t)
	tt.HoldModifiers(ui.Ctrl)
	tt.ClickAtWith(ui.Ctrl, rect.X+2, rect.Y+2)
	tt.ClickAtWith(ui.Ctrl, rect.X+2, rect.Y+2)
	tt.Frame()
	tt.Frame()
	tt.HoldModifiers(0)
	if a.resultClickMods != ui.Ctrl {
		t.Fatalf("应记录双击时的 Ctrl 修饰键，得到 %v", a.resultClickMods)
	}
	if !a.cellView.Open || a.edit.InlineOn {
		t.Fatalf("Ctrl+双击应变成预览: view=%v inline=%v", a.cellView.Open, a.edit.InlineOn)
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

// 内联编辑框必须铺满单元格：绝对定位贴住单元格的边框盒，不吃表格的行内边距，
// 否则选中时的格子比输入框大一圈，内容被裁得看不清。
func TestInlineEditorFillsCell(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	if _, err := a.testSession(t).RunStatement(t.Context(), "INSERT INTO users (id, name) VALUES (1, 'alice')"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT id, name FROM users")
	text, ok := tt.Find("alice")
	if !ok {
		t.Fatalf("cell missing: %q", tt.Texts())
	}
	var cell ui.Rect
	foundCell := false
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleCell && n.Bounds.Contains(ui.Point{X: text.X + 1, Y: text.Y + text.H/2}) {
			cell, foundCell = n.Bounds, true
		}
	}
	if !foundCell {
		t.Fatalf("cell box missing: %+v", tt.AccessAll())
	}
	tt.HoldModifiers(ui.Ctrl)
	tt.ClickAtWith(ui.Ctrl, text.X+2, text.Y+2)
	tt.ClickAtWith(ui.Ctrl, text.X+2, text.Y+2)
	tt.Frame()
	tt.Frame()
	tt.HoldModifiers(0)
	if !a.edit.InlineOn {
		t.Fatalf("double click must edit inline: plan=%v readonly=%q", a.grid.plan, a.grid.readonly)
	}
	var field ui.Rect
	foundField := false
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleTextField && n.Value == "alice" {
			field, foundField = n.Bounds, true
		}
	}
	if !foundField {
		t.Fatalf("inline input missing: %+v", tt.AccessAll())
	}
	if field.X != cell.X || field.Y != cell.Y || field.W != cell.W || field.H != cell.H {
		t.Fatalf("inline input %+v must fill the cell %+v", field, cell)
	}
}

// 内联编辑框的字号跟随结果区字体设置，不再是写死的 12pt。
func TestInlineEditorFollowsResultFont(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	a.settings.FontPrefs.Result.Size = 20
	if _, err := a.testSession(t).RunStatement(t.Context(), "INSERT INTO users (id, name) VALUES (1, 'alice')"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT id, name FROM users")
	text, ok := tt.Find("alice")
	if !ok {
		t.Fatalf("cell missing: %q", tt.Texts())
	}
	tt.HoldModifiers(ui.Ctrl)
	tt.ClickAtWith(ui.Ctrl, text.X+2, text.Y+2)
	tt.ClickAtWith(ui.Ctrl, text.X+2, text.Y+2)
	tt.Frame()
	tt.Frame()
	tt.HoldModifiers(0)
	if !a.edit.InlineOn {
		t.Fatalf("double click must edit inline: plan=%v readonly=%q", a.grid.plan, a.grid.readonly)
	}
	caret, ok := tt.TextCaret()
	if !ok {
		t.Fatal("inline input must take the text focus")
	}
	if caret.H < 20 {
		t.Fatalf("inline input must use the 20pt result font, caret height = %v", caret.H)
	}
}

// Ctrl+双击另一个可编辑单元格时，应以被双击的单元格为准，而不是上一次选中格。
func TestCtrlDoubleClickUsesClickedCell(t *testing.T) {
	a := openForSelection(t)
	if _, err := a.testSession(t).RunStatement(t.Context(), "CREATE TABLE t (id INTEGER PRIMARY KEY, a TEXT, b TEXT)"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.testSession(t).RunStatement(t.Context(), "INSERT INTO t (id, a, b) VALUES (1, 'alpha', 'beta')"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT id, a, b FROM t")
	first, ok := tt.Find("alpha")
	if !ok {
		t.Fatalf("first cell missing: %q", tt.Texts())
	}
	tt.ClickAt(first.X+2, first.Y+2)
	tt.Frame()
	second, ok := tt.Find("beta")
	if !ok {
		t.Fatalf("second cell missing: %q", tt.Texts())
	}
	tt.HoldModifiers(ui.Ctrl)
	tt.ClickAtWith(ui.Ctrl, second.X+2, second.Y+2)
	tt.ClickAtWith(ui.Ctrl, second.X+2, second.Y+2)
	tt.Frame()
	tt.Frame()
	tt.HoldModifiers(0)
	if !a.edit.InlineOn || a.edit.InlineRow != 0 || a.edit.InlineCol != 2 {
		t.Fatalf("edited (%d,%d), want (0,2): inline=%v", a.edit.InlineRow, a.edit.InlineCol, a.edit.InlineOn)
	}
}

// Ctrl+双击另一行另一列时，行和列都必须取被双击的单元格。
func TestCtrlDoubleClickUsesClickedRowAndColumn(t *testing.T) {
	a := openForSelection(t)
	sess := a.testSession(t)
	for _, q := range []string{
		"CREATE TABLE t (id INTEGER PRIMARY KEY, a TEXT, b TEXT)",
		"INSERT INTO t (id, a, b) VALUES (1, 'alpha', 'beta'), (2, 'gamma', 'delta')",
	} {
		if _, err := sess.RunStatement(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	tt := runEditQuery(t, a, "SELECT id, a, b FROM t")
	first, ok := tt.Find("alpha")
	if !ok {
		t.Fatalf("first cell missing: %q", tt.Texts())
	}
	tt.ClickAt(first.X+2, first.Y+2)
	tt.Frame()
	second, ok := tt.Find("delta")
	if !ok {
		t.Fatalf("second cell missing: %q", tt.Texts())
	}
	tt.HoldModifiers(ui.Ctrl)
	tt.ClickAtWith(ui.Ctrl, second.X+2, second.Y+2)
	tt.ClickAtWith(ui.Ctrl, second.X+2, second.Y+2)
	tt.Frame()
	tt.Frame()
	tt.HoldModifiers(0)
	if !a.edit.InlineOn || a.edit.InlineRow != 1 || a.edit.InlineCol != 2 {
		t.Fatalf("edited (%d,%d), want (1,2): inline=%v", a.edit.InlineRow, a.edit.InlineCol, a.edit.InlineOn)
	}
	if a.grid.cells.Peek().Cursor != "b" || a.grid.chosen.PeekLen() != 1 || !a.grid.chosen.PeekHas(1) {
		t.Fatalf("selection did not move to B: cursor=%q chosen=%v", a.grid.cells.Peek().Cursor, a.grid.chosen.PeekKeys())
	}
}

func ctrlDoubleClick(t *testing.T, tt *testRootTester, r ui.Rect) {
	t.Helper()
	tt.ClickAtWith(ui.Ctrl, r.X+2, r.Y+2)
	tt.ClickAtWith(ui.Ctrl, r.X+2, r.Y+2)
	tt.Frame()
	tt.Frame()
}

// 新增行的单元格也必须能通过双击进入编辑：之前按结果行判断，整条新增行被直接
// 当成越界行返回，只有 + 自动打开的第一格能编辑。
func TestCtrlDoubleClickEditsInsertRowCells(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	if _, err := a.testSession(t).RunStatement(t.Context(), "DELETE FROM users"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT id, name FROM users")
	r := a.currentRuntime().Result()
	a.addInsertRow(r)
	a.edit.InlineText.Set("new-name") // 不按 Enter，直接双击下一格；失焦会先提交
	a.setCellEdit(-1, 0, int64(77))
	tt.Frame()
	tt.Frame()

	idCell, ok := tt.Find("77")
	if !ok {
		t.Fatalf("insert id cell missing: %q", tt.Texts())
	}
	tt.HoldModifiers(ui.Ctrl)
	ctrlDoubleClick(t, tt, idCell)
	tt.HoldModifiers(0)
	if !a.edit.InlineOn || a.edit.InlineRow != -1 || a.edit.InlineCol != 0 {
		t.Fatalf("insert primary key must edit: inline=%v row=%d col=%d err=%q",
			a.edit.InlineOn, a.edit.InlineRow, a.edit.InlineCol, a.consoleErr)
	}
	if got := a.editSet().Inserts[0][1]; got != "new-name" {
		t.Fatalf("blur must commit the previous cell, got %v", got)
	}
	a.commitInlineEdit()
	tt.Frame()

	nameCell, ok := tt.Find("new-name")
	if !ok {
		t.Fatalf("insert name cell missing: %q", tt.Texts())
	}
	tt.HoldModifiers(ui.Ctrl)
	ctrlDoubleClick(t, tt, nameCell)
	tt.HoldModifiers(0)
	if !a.edit.InlineOn || a.edit.InlineRow != -1 || a.edit.InlineCol != 1 {
		t.Fatalf("insert name must edit: inline=%v row=%d col=%d err=%q",
			a.edit.InlineOn, a.edit.InlineRow, a.edit.InlineCol, a.consoleErr)
	}
}

// 排序后双击的是显示行，编辑必须落到它对应的结果行，而不是同一显示下标的原行。
func TestCtrlDoubleClickEditsClickedRowAfterSort(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	sess := a.testSession(t)
	for _, q := range []string{
		"CREATE TABLE sortable (id INTEGER PRIMARY KEY, name TEXT)",
		"INSERT INTO sortable (id, name) VALUES (1, 'apple'), (2, 'banana')",
	} {
		if _, err := sess.RunStatement(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	tt := runEditQuery(t, a, "SELECT id, name FROM sortable")
	a.grid.view.sortBy(a.currentRuntime().Result(), 1, true) // banana, apple
	a.resultChanged()
	tt.Frame()

	cell, ok := tt.Find("apple")
	if !ok {
		t.Fatalf("apple cell missing: %q", tt.Texts())
	}
	tt.HoldModifiers(ui.Ctrl)
	ctrlDoubleClick(t, tt, cell)
	tt.HoldModifiers(0)
	if !a.edit.InlineOn || a.edit.InlineRow != 0 || a.edit.InlineCol != 1 {
		t.Fatalf("sorted edit must target result row 0: inline=%v row=%d col=%d",
			a.edit.InlineOn, a.edit.InlineRow, a.edit.InlineCol)
	}
	if a.edit.InlineText.Get() != "apple" {
		t.Fatalf("editor prefill = %q, want apple", a.edit.InlineText.Get())
	}
}

// 筛选后显示行 0 可能对应结果行 1，双击编辑同样要映射回结果行。
func TestCtrlDoubleClickEditsClickedRowAfterFilter(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	sess := a.testSession(t)
	for _, q := range []string{
		"CREATE TABLE filterable (id INTEGER PRIMARY KEY, name TEXT)",
		"INSERT INTO filterable (id, name) VALUES (1, 'apple'), (2, 'banana')",
	} {
		if _, err := sess.RunStatement(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	tt := runEditQuery(t, a, "SELECT id, name FROM filterable")
	a.grid.view.setFilter(1, "banana")
	a.resultChanged()
	tt.Frame()

	cell, ok := tt.Find("banana")
	if !ok {
		t.Fatalf("banana cell missing: %q", tt.Texts())
	}
	tt.HoldModifiers(ui.Ctrl)
	ctrlDoubleClick(t, tt, cell)
	tt.HoldModifiers(0)
	if !a.edit.InlineOn || a.edit.InlineRow != 1 || a.edit.InlineCol != 1 {
		t.Fatalf("filtered edit must target result row 1: inline=%v row=%d col=%d",
			a.edit.InlineOn, a.edit.InlineRow, a.edit.InlineCol)
	}
	if a.edit.InlineText.Get() != "banana" {
		t.Fatalf("editor prefill = %q, want banana", a.edit.InlineText.Get())
	}
}

// 确认提交后弹窗保持打开并显示提交中，事务结束后才关闭；期间撤销/取消不可用。
func TestEditCommitShowsBusyUntilDone(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	if _, err := a.testSession(t).RunStatement(t.Context(), "INSERT INTO users (id, name) VALUES (1, 'alice')"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT id, name FROM users")
	a.setCellEdit(0, 1, "alice2")
	a.commitEdits()
	tt.Frame()
	if !tt.HasText(locales.EditConfirmCommit()) {
		t.Fatalf("confirm dialog missing: %q", tt.Texts())
	}

	var work, done func()
	a.session.BgRun = func(w, d func()) { work, done = w, d }
	if err := tt.Click(locales.EditConfirmCommit()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.edit.PreviewOpen || !a.edit.Busy.Get() {
		t.Fatalf("commit must keep the dialog open while busy: open=%v busy=%v", a.edit.PreviewOpen, a.edit.Busy.Get())
	}
	if !tt.HasText(locales.EditCommitting()) {
		t.Fatalf("committing indicator missing: %q", tt.Texts())
	}
	if work == nil || done == nil {
		t.Fatal("commit did not reach the background runner")
	}

	work()
	done()
	tt.Frame()
	if a.edit.PreviewOpen || a.edit.Busy.Get() {
		t.Fatalf("commit done must close the dialog: open=%v busy=%v", a.edit.PreviewOpen, a.edit.Busy.Get())
	}
	for i := 0; i < 200 && a.edit.Status != locales.EditCommitOK(); i++ {
		tt.Frame()
	}
	if a.edit.Status != locales.EditCommitOK() {
		t.Fatalf("commit status = %q", a.edit.Status)
	}
}

// 新增行没有数据库原行可预览：普通双击也直接进入编辑；已有行仍保持
// 「双击预览、Ctrl+双击编辑」的手势区分。
func TestPlainDoubleClickEditsInsertRowButPreviewsExistingRow(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	if _, err := a.testSession(t).RunStatement(t.Context(), "INSERT INTO users (id, name) VALUES (1, 'alice')"); err != nil {
		t.Fatal(err)
	}
	tt := runEditQuery(t, a, "SELECT id, name FROM users")
	r := a.currentRuntime().Result()

	// 已有行：普通双击仍走预览。
	alice, ok := tt.Find("alice")
	if !ok {
		t.Fatalf("existing cell missing: %q", tt.Texts())
	}
	tt.ClickAt(alice.X+2, alice.Y+2)
	tt.ClickAt(alice.X+2, alice.Y+2)
	tt.Frame()
	tt.Frame()
	if !a.cellView.Open || a.edit.InlineOn {
		t.Fatalf("existing row plain double-click must preview: view=%v inline=%v", a.cellView.Open, a.edit.InlineOn)
	}
	a.setDialogFlag(&a.cellView.Open, false)
	tt.Frame()

	// 新增行：不加 Ctrl 双击也要进入编辑。
	a.addInsertRow(r)
	a.edit.InlineText.Set("seed")
	a.commitInlineEdit()
	a.setCellEdit(-1, 0, int64(77))
	tt.Frame()
	tt.Frame()
	idCell, ok := tt.Find("77")
	if !ok {
		t.Fatalf("insert cell missing: %q", tt.Texts())
	}
	tt.ClickAt(idCell.X+2, idCell.Y+2)
	tt.ClickAt(idCell.X+2, idCell.Y+2)
	tt.Frame()
	tt.Frame()
	if !a.edit.InlineOn || a.edit.InlineRow != -1 || a.edit.InlineCol != 0 {
		t.Fatalf("insert row plain double-click must edit: inline=%v row=%d col=%d",
			a.edit.InlineOn, a.edit.InlineRow, a.edit.InlineCol)
	}
}
