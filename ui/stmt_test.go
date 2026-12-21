package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	myeditor "github.com/egoist/mygo/ui/editor"
)

// waitStmts 等到「已开始的语句都跑完，且至少 started 条已开始」。
func waitStmts(t *testing.T, a *root, tt *testRootTester, started int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		done := 0
		for _, run := range a.tabs.StmtRuns {
			if run.started && !a.runtimeFor(run.runtimeID).Running() {
				done++
			}
		}
		nStarted := 0
		for _, run := range a.tabs.StmtRuns {
			if run.started {
				nStarted++
			}
		}
		if nStarted >= started && done >= nStarted {
			drainUI(t, a, tt)
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("statements did not finish: %+v", a.tabs.StmtRuns)
}

func TestMultiStatementTabsAndSequentialRun(t *testing.T) {
	a := openForSelection(t)
	a.setActiveText("SELECT 1 AS a; SELECT 2 AS b")
	a.setSelection(0, len([]rune("SELECT 1 AS a; SELECT 2 AS b")))
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	a.runSQL()
	waitStmts(t, a, tt, 2)
	tt.Frame()
	tt.Frame()
	if len(a.tabs.StmtRuns) != 2 {
		t.Fatalf("expected two statements: %d", len(a.tabs.StmtRuns))
	}
	for i, run := range a.tabs.StmtRuns {
		if !run.started {
			t.Fatalf("statement %d must run", i+1)
		}
		rt := a.runtimeFor(run.runtimeID)
		if rt.Err() != "" {
			t.Fatalf("statement %d err: %s", i+1, rt.Err())
		}
		if rt.Result() == nil || len(rt.Result().Columns) != 1 {
			t.Fatalf("statement %d result: %+v", i+1, rt.Result())
		}
	}
	img := tt.Image()
	for _, name := range []string{"结果 1 · 成功", "结果 2 · 成功"} {
		r, ok := tt.Find(name)
		if !ok {
			t.Fatalf("result tab %q missing: %q", name, tt.Texts())
		}
		if !rectHasColor(img, r, a.stmtOKColor) {
			t.Fatalf("tab %q must show a green status dot", name)
		}
	}
}

// 点击结果 tab 必须切到该语句的结果：不仅改 ActiveStmt，网格也要跟着重建。
func TestResultTabsClickSwitchesResult(t *testing.T) {
	a := openForSelection(t)
	a.setActiveText("SELECT 1 AS a; SELECT 2 AS b")
	a.setSelection(0, len([]rune("SELECT 1 AS a; SELECT 2 AS b")))
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	a.runSQL()
	waitStmts(t, a, tt, 2)
	tt.Frame()
	tt.Frame()
	if a.tabs.ActiveStmt != 1 {
		t.Fatalf("latest statement must be active: %d", a.tabs.ActiveStmt)
	}
	if got := a.grid.data.result; got == nil || got.Columns[0] != "b" {
		t.Fatalf("grid should show the second result: %+v", got)
	}
	if err := tt.Click("结果 1 · 成功"); err != nil {
		t.Fatalf("click first result tab: %v", err)
	}
	tt.Frame()
	if a.tabs.ActiveStmt != 0 {
		t.Fatalf("click must switch active statement: %d", a.tabs.ActiveStmt)
	}
	if got := a.grid.data.result; got == nil || got.Columns[0] != "a" {
		t.Fatalf("grid should switch to the first result: %+v", got)
	}
}

// 新的单语句执行在开始时就要刷新结果区，不能等执行完才换。
func TestSingleStatementStartRefreshesResult(t *testing.T) {
	a := openForSelection(t)
	a.setActiveText("SELECT 1 AS a")
	a.setSelection(0, len([]rune("SELECT 1 AS a")))
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	a.runSQL()
	waitStmts(t, a, tt, 1)
	tt.Frame()
	before := a.resultVersion.Peek()

	a.setActiveText("SELECT 2 AS a")
	a.setSelection(0, len([]rune("SELECT 2 AS a")))
	a.runSQL()
	if a.resultVersion.Peek() == before {
		t.Fatal("starting a statement must refresh the result pane")
	}
	waitStmts(t, a, tt, 1)
	tt.Frame()
	if got := a.grid.data.result; got == nil || got.Rows[0][0] != int64(2) {
		t.Fatalf("grid must show the new result: %+v", got)
	}
}

// 列相同的两次单语句执行也要换一张结果表，不能沿用上一结果的可见行。
func TestSingleStatementRebuildsSameShapeTable(t *testing.T) {
	a := openForSelection(t)
	run := func(sql string) {
		a.setActiveText(sql)
		a.setSelection(0, len([]rune(sql)))
		a.runSQL()
	}
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	run("SELECT 1 AS a")
	waitStmts(t, a, tt, 1)
	tt.Frame()
	first := a.grid.tableSig.Peek()

	run("SELECT 2 AS a")
	waitStmts(t, a, tt, 1)
	tt.Frame()
	if got := a.grid.data.result; got == nil || got.Rows[0][0] != int64(2) {
		t.Fatalf("grid must show the new result: %+v", got)
	}
	if sig := a.grid.tableSig.Peek(); sig == first {
		t.Fatalf("same-shape result must still rebuild the table: %q", sig)
	}
}

func TestMultiStatementStopsOnError(t *testing.T) {
	a := openForSelection(t)
	a.setActiveText("SELECT * FROM nope; SELECT 2 AS b; SELECT 3 AS c")
	a.setSelection(0, len([]rune("SELECT * FROM nope; SELECT 2 AS b; SELECT 3 AS c")))
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	a.runSQL()
	waitStmts(t, a, tt, 1) // 第一条失败即停，只需等它结束
	tt.Frame()
	tt.Frame()
	if got := a.runtimeFor(a.tabs.StmtRuns[0].runtimeID).Err(); got == "" {
		t.Fatal("first statement must fail")
	}
	if a.tabs.StmtRuns[1].started || a.tabs.StmtRuns[2].started {
		t.Fatal("statements after a failure must not run")
	}
	if !tt.HasText("结果 2 · 未执行") {
		t.Fatalf("skipped tab missing: %q", tt.Texts())
	}
	if r, ok := tt.Find("结果 1 · 失败"); !ok {
		t.Fatalf("failed tab missing: %q", tt.Texts())
	} else if !rectHasColor(tt.Image(), r, a.stmtErrColor) {
		t.Fatal("failed tab must show a red status dot")
	}
	marks := a.code.marks
	if len(marks) != 1 || marks[0].Line != 0 || marks[0].Color != a.stmtErrColor {
		t.Fatalf("失败语句的 gutter 标记应为红色圆点: %+v", marks)
	}
}

// 成功语句只在行号后的 gutter 画绿点，正文不再整行着色。
func TestStmtMarksOnlyBumpWhenChanged(t *testing.T) {
	a := newConsoleRoot(t)
	dots := a.code.dotsVersion.Peek()
	a.setStmtMarks(nil)
	if a.code.dotsVersion.Peek() != dots {
		t.Fatal("empty marks must not bump dots version")
	}
	mark := myeditor.GutterMark{Line: 1, Color: a.stmtOKColor}
	a.setStmtMarks([]myeditor.GutterMark{mark})
	if a.code.dotsVersion.Peek() != dots+1 {
		t.Fatalf("new mark must bump dots version: %d -> %d", dots, a.code.dotsVersion.Peek())
	}
	dots = a.code.dotsVersion.Peek()
	a.setStmtMarks([]myeditor.GutterMark{mark})
	if a.code.dotsVersion.Peek() != dots {
		t.Fatal("identical marks must not bump dots version")
	}
	a.setStmtMarks(nil)
	if a.code.dotsVersion.Peek() != dots+1 {
		t.Fatal("clearing marks must bump dots version")
	}
}

func TestStmtSuccessMarksGutterOnly(t *testing.T) {
	a := openForSelection(t)
	a.setActiveText("SELECT 1;")
	a.setSelection(0, len([]rune("SELECT 1;")))
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	a.runSQL()
	waitStmts(t, a, tt, 1)
	tt.Frame()
	if lbs := a.code.state.LineBackgrounds; len(lbs) != 0 {
		t.Fatalf("正文不应再整行着色: %+v", lbs)
	}
	marks := a.code.marks
	if len(marks) != 1 || marks[0].Line != 0 {
		t.Fatalf("成功语句的 gutter 标记应为绿色圆点: %+v", marks)
	}
	want := marks[0].Color
	r, ok := tt.Find("编辑器")
	if !ok {
		t.Fatal("editor missing")
	}
	if !rectHasColor(tt.Image(), ui.Rect{X: r.X, Y: r.Y, W: 48, H: 40}, want) {
		t.Fatalf("行号后的 gutter 里没有画出绿色圆点: %v", r)
	}
}

func TestSingleStatementKeepsCurrentRuntime(t *testing.T) {
	// 单条语句沿用当前控制台的运行态（既有测试与行为依赖 a.con）。
	a := openForSelection(t)
	a.setActiveText("SELECT 1 AS a; SELECT 2 AS b")
	a.setSelection(0, len([]rune("SELECT 1 AS a")))
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	a.runSQL()
	pollResult(t, a, tt)
	if len(a.tabs.StmtRuns) != 1 || a.tabs.StmtRuns[0].runtimeID != "" {
		t.Fatalf("single statement must reuse the scratch runtime: %+v", a.tabs.StmtRuns)
	}
	if !strings.Contains(tt.Texts()[len(tt.Texts())-1], "") { // 只是确保渲染不崩
		t.Fatal("unreachable")
	}
}

// 改过的语句不能再保留 gutter 标记：同长度的编辑也要让该语句的圆点消失。
func TestEditingStatementClearsItsMark(t *testing.T) {
	a, tt := focusEditor(t, "SELECT 1;\nSELECT 2;")
	a.setSelection(0, len([]rune(a.code.Text())))
	tt.Frame()
	a.runSQL()
	waitStmts(t, a, tt, 2)
	tt.Frame()
	if got := len(a.code.marks); got != 2 {
		t.Fatalf("两条语句都应有状态圆点: %d", got)
	}
	// 只改第一行的 1 → 9，长度不变，第二段的偏移仍然有效。
	a.setSelection(7, 8)
	tt.Frame()
	tt.Type("9")
	tt.Frame()
	if got := a.code.Text(); got != "SELECT 9;\nSELECT 2;" {
		t.Fatalf("text: %q", got)
	}
	marks := a.code.marks
	if len(marks) != 1 || marks[0].Line != 1 {
		t.Fatalf("只有未改动的第二段保留标记: %+v", marks)
	}
	if lbs := a.code.state.LineBackgrounds; len(lbs) != 0 {
		t.Fatalf("正文不应再有整行底色: %+v", lbs)
	}
}

// 删除一行后，旧语句的行号不能漂移到下面的行上。
func TestDeleteLineClearsStmtMark(t *testing.T) {
	a, tt := focusEditor(t, "SELECT 1;\nSELECT 2;")
	a.setSelection(0, len([]rune(a.code.Text())))
	tt.Frame()
	a.runSQL()
	waitStmts(t, a, tt, 2)
	tt.Frame()
	a.setSelection(0, 0)
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyD)
	tt.Frame()
	if got := a.code.Text(); got != "SELECT 2;" {
		t.Fatalf("text: %q", got)
	}
	if marks := a.code.marks; len(marks) != 0 {
		t.Fatalf("删行后不能再有旧行号标记: %+v", marks)
	}
}

// 执行排队后正文被改，后续语句仍按入队时的快照执行，不能拿失效偏移切片。
func TestStartStmtUsesSnapshotAfterEdit(t *testing.T) {
	a, tt := focusEditor(t, "SELECT 1;\nSELECT 2;")
	a.setSelection(0, len([]rune(a.code.Text())))
	tt.Frame()
	a.resetStmtRuns(a.execRanges(a.code.Text()))
	a.setActiveText("x")
	a.startStmt(0) // 旧实现会在这里用新正文切旧偏移而 panic
	if a.tabs.LastExecSQL != "SELECT 1" {
		t.Fatalf("应执行快照语句，实际 %q", a.tabs.LastExecSQL)
	}
}

// 没有激活控制台的临时缓冲：编辑后同样不能留下旧行标记。
func TestEditingScratchBufferClearsMark(t *testing.T) {
	a := openForSelection(t)
	a.setActiveText("SELECT 1;\nSELECT 2;")
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if err := tt.Click("编辑器"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	a.setSelection(0, len([]rune(a.code.Text())))
	tt.Frame()
	a.runSQL()
	waitStmts(t, a, tt, 2)
	tt.Frame()
	if got := len(a.code.marks); got != 2 {
		t.Fatalf("两条语句都应有状态圆点: %d", got)
	}
	a.setSelection(7, 8)
	tt.Frame()
	tt.Type("9")
	tt.Frame()
	if marks := a.code.marks; len(marks) != 1 || marks[0].Line != 1 {
		t.Fatalf("只有未改动的第二段保留标记: %+v", marks)
	}
}

// 切换控制台时状态点跟着控制台走：A 的点不能出现在 B，切回 A 也要恢复。
func TestStmtMarksFollowActiveConsole(t *testing.T) {
	a := newSidebarRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	if err := a.openConn(prof); err != nil {
		t.Fatal(err)
	}
	m := a.consoleMgr()
	ra, err := m.Create(prof.ID, "A")
	if err != nil {
		t.Fatal(err)
	}
	rb, err := m.Create(prof.ID, "B")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(ra.ID) {
		t.Fatal("activate A")
	}
	text := "SELECT 1;\nSELECT 2;\nSELECT 3;"
	a.setActiveText(text)
	a.setSelection(0, len([]rune(text)))
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	a.runSQL()
	waitStmts(t, a, tt, 3)
	tt.Frame()
	if got := len(a.code.marks); got != 3 {
		t.Fatalf("A 执行后应有 3 个状态点，得到 %d", got)
	}
	if !a.activateConsole(rb.ID) {
		t.Fatal("activate B")
	}
	if got := len(a.code.marks); got != 0 {
		t.Fatalf("B 没有执行记录，不该显示 A 的状态点，得到 %d", got)
	}
	if !a.activateConsole(ra.ID) {
		t.Fatal("activate A again")
	}
	if got := len(a.code.marks); got != 3 {
		t.Fatalf("切回 A 应恢复 3 个状态点，得到 %d", got)
	}
}
