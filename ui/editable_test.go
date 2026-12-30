package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"db-g/app"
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
