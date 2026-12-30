package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
)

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
