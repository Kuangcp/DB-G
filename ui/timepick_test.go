package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"db-g/app"
)

// timePickFixture 建一张带时间列的表并跑查询，返回测试器与结果。
func timePickFixture(t *testing.T, ddl, insert, query string) (*root, *testRootTester, string) {
	t.Helper()
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	sess := a.testSession(t)
	for _, stmt := range []string{ddl, insert} {
		if _, err := sess.RunStatement(t.Context(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	tt := runEditQuery(t, a, query)
	if a.grid.plan == nil {
		t.Fatalf("query must be editable: %q", a.grid.readonly)
	}
	// 测试器有自己的格式语言（与 MYGO_LOCALE 无关），日历/时刻的标签跟着它走。
	tt.SetLocale("zh-Hans")
	return a, tt, query
}

// popupBox 返回浮层面板的可见框。
func popupBox(t *testing.T, tt *testRootTester) ui.Rect {
	t.Helper()
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RolePopup {
			return n.Bounds
		}
	}
	t.Fatalf("popup box missing: %+v", tt.AccessAll())
	return ui.Rect{}
}

// 日期列的内联编辑框只让出一条给日历按钮，其余铺满单元格；点日历上的某天就把
// 编辑文本换成那一天，并把改动放进待提交集。
func TestInlineEditorPicksDate(t *testing.T) {
	a, tt, _ := timePickFixture(t,
		"CREATE TABLE events (id INTEGER PRIMARY KEY, at DATE)",
		"INSERT INTO events VALUES (1, '2026-01-02')",
		"SELECT id, at FROM events")
	r := a.currentRuntime().Result()
	a.beginEditAt(r, 0, 1)
	tt.Frame()
	if !a.edit.InlineOn || a.edit.PickShape != app.TimeShapeDate {
		t.Fatalf("date cell must edit inline with a date picker: inline=%v shape=%v", a.edit.InlineOn, a.edit.PickShape)
	}
	if a.edit.InlineText.Get() != "2026-01-02" {
		t.Fatalf("inline text = %q", a.edit.InlineText.Get())
	}
	var cell ui.Rect
	var input ui.Rect
	found := false
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleTextField && n.Value == "2026-01-02" {
			input, found = n.Bounds, true
		}
	}
	if !found {
		t.Fatalf("inline input missing: %+v", tt.AccessAll())
	}
	cx, cy := input.X+input.W/2, input.Y+input.H/2
	found = false
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleCell && n.Bounds.Contains(ui.Point{X: cx, Y: cy}) {
			cell, found = n.Bounds, true
		}
	}
	if !found {
		t.Fatalf("cell box missing: %+v", tt.AccessAll())
	}
	if input.X != cell.X || input.H != cell.H || input.Y != cell.Y {
		t.Fatalf("input %+v must hug the cell %+v", input, cell)
	}
	if got := cell.W - input.W; got != inlinePickButtonW {
		t.Fatalf("input must only leave the picker button: cell=%v input=%v", cell, input)
	}

	if err := tt.Click("选择日期"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.edit.PickOpen.Get() {
		t.Fatalf("date picker must open: %+v", tt.AccessAll())
	}
	day := a.edit.PickTime.Get().AddDate(0, 0, 3)
	label := i18n.FormatDate("zh-Hans", day, i18n.DateOptions{Skeleton: "yMMMMd"})
	info, ok := tt.AccessByRole(ui.RoleButton, label)
	if !ok {
		t.Fatalf("calendar day %q missing: %+v", label, tt.AccessAll())
	}
	tt.ClickAt(info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2)
	tt.Frame()
	tt.Frame()
	want := day.Format("2006-01-02")
	if a.edit.PickOpen.Get() {
		t.Fatal("picking a date must close the picker")
	}
	if a.edit.InlineOn {
		tt.Frame()
	}
	got, ok := a.editSet().Cells[app.CellKey{Row: 0, Col: 1}]
	if !ok || got != want {
		t.Fatalf("picked date must be a pending edit: %#v (want %q), inline=%v text=%q",
			got, want, a.edit.InlineOn, a.edit.InlineText.Get())
	}
	// 待提交值直接显示在表格里，用户不必再手动输入。
	tt.Frame()
	if !tt.HasText(want) {
		t.Fatalf("grid must show the picked date %q: %q", want, tt.Texts())
	}
}

// 时间列的选择浮层给时分与秒；改小时就把时间写回编辑文本。
func TestInlineEditorPicksTime(t *testing.T) {
	a, tt, _ := timePickFixture(t,
		"CREATE TABLE slots (id INTEGER PRIMARY KEY, at TIME)",
		"INSERT INTO slots VALUES (1, '09:15:30')",
		"SELECT id, at FROM slots")
	r := a.currentRuntime().Result()
	a.beginEditAt(r, 0, 1)
	tt.Frame()
	if !a.edit.InlineOn || a.edit.PickShape != app.TimeShapeTime {
		t.Fatalf("time cell must edit inline with a time picker: inline=%v shape=%v", a.edit.InlineOn, a.edit.PickShape)
	}
	if err := tt.Click("选择时间"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.edit.PickOpen.Get() {
		t.Fatalf("time picker must open: %+v", tt.AccessAll())
	}
	// 时间形态没有日历，只有时分与秒。
	panel := popupBox(t, tt)
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleTable && panel.Contains(ui.Point{X: n.Bounds.X, Y: n.Bounds.Y}) {
			t.Fatalf("time-only picker must not show a calendar: %+v", n)
		}
	}
	if !tt.HasText("秒") {
		t.Fatalf("seconds field missing: %q", tt.Texts())
	}
	var hour ui.Rect
	found := false
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleStepper && strings.HasSuffix(n.Name, "小时") {
			hour, found = n.Bounds, true
		}
	}
	if !found {
		t.Fatalf("hour segment missing: %+v", tt.AccessAll())
	}
	tt.ClickAt(hour.X+hour.W/2, hour.Y+hour.H/2)
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	tt.Frame()
	if a.edit.InlineText.Get() != "10:15:30" {
		t.Fatalf("picked hour must update the text: %q", a.edit.InlineText.Get())
	}
	if err := tt.Click("Increase"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if a.edit.InlineText.Get() != "10:15:31" {
		t.Fatalf("picked seconds must update the text: %q", a.edit.InlineText.Get())
	}
	if !a.edit.InlineOn {
		t.Fatal("picking a time must not end inline editing")
	}
}

// 非时间列没有选择按钮。
func TestInlineEditorNoPickerForPlainColumns(t *testing.T) {
	a, tt, _ := timePickFixture(t,
		"CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT)",
		"INSERT INTO notes VALUES (1, 'hello')",
		"SELECT id, body FROM notes")
	r := a.currentRuntime().Result()
	a.beginEditAt(r, 0, 1)
	tt.Frame()
	if !a.edit.InlineOn || a.edit.PickShape != app.TimeShapeNone {
		t.Fatalf("text cell must not get a picker: inline=%v shape=%v", a.edit.InlineOn, a.edit.PickShape)
	}
	for _, name := range []string{"选择日期", "选择时间", "选择日期和时间"} {
		if _, ok := tt.Find(name); ok {
			t.Fatalf("plain text cell must not show %q", name)
		}
	}
}
