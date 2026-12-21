package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
)

func TestExecRecordsHistory(t *testing.T) {
	a := openForSelection(t)
	a.history = app.OpenHistory(t.TempDir())
	a.setActiveText("SELECT 1 AS x")
	a.setSelection(0, len([]rune("SELECT 1 AS x")))
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	a.runSQL()
	pollResult(t, a, tt)
	deadline := len(a.history.List(a.activeConnID(), 1))
	_ = deadline
	list := a.history.List(a.activeConnID(), 10)
	if len(list) != 1 {
		t.Fatalf("history entries: %d", len(list))
	}
	if list[0].SQL != "SELECT 1 AS x" || !list[0].OK {
		t.Fatalf("entry: %+v", list[0])
	}
}

// 历史弹窗和新建连接弹窗统一：右上角是主窗口同款红色关闭圆点，面板放大到能多看几行。
func TestHistoryPanelCloseDotAndSize(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	rec, err := a.consoleMgr().Create(prof.ID, "历史")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate")
	}
	tt := newRootTester(t, a, 1200, 700)
	tt.Frame()
	a.modal.HistoryOpen.Set(true)
	tt.Frame()
	dot, ok := tt.Find("关闭")
	if !ok {
		t.Fatalf("history close dot missing: %v", tt.Texts())
	}
	img := tt.Image()
	if !rectHasColor(img, dot, windowDotClose) {
		t.Fatal("history close button must be the red window dot")
	}
	if cx := dot.X + dot.W/2; cx < 600 {
		t.Fatalf("close dot should sit at the panel's top right: %v", dot)
	}
	if cy := dot.Y + dot.H/2; cy > 200 {
		t.Fatalf("close dot should sit at the panel's top: %v", dot)
	}
	// 空列表时面板底部整行都是弹窗背景：量出来应是放大后的宽度与高度，
	// 而不是旧 Dialog 的 560 宽、约 460 高。背景色从面板内部取，避免
	// 主题色和 theme.Background 之间的差异。
	bg := img.RGBAAt(600, 300)
	if w := colorWidth(img, ui.Rect{X: 0, Y: 600, W: 1200, H: 1}, style.Color{R: bg.R, G: bg.G, B: bg.B}); w < 1100 {
		t.Fatalf("history panel width = %d, want the enlarged %v", w, historyPanelWidth)
	}
	firstY, lastY := -1, -1
	for y := range 700 {
		c := img.RGBAAt(600, y)
		if c.R != bg.R || c.G != bg.G || c.B != bg.B {
			continue
		}
		if firstY < 0 {
			firstY = y
		}
		lastY = y
	}
	if h := lastY - firstY + 1; h < 600 {
		t.Fatalf("history panel height = %d, want the enlarged %v", h, historyPanelHeight)
	}
	if err := tt.Click("关闭"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.modal.HistoryOpen.Get() {
		t.Fatal("red dot must close the history panel")
	}
}

// 摘要不按固定 80 字截断：长语句完整进入文本节点，由实际宽度决定省略。
func TestHistoryPanelSummaryUsesWidth(t *testing.T) {
	a, tt := focusEditor(t, "")
	a.history = app.OpenHistory(t.TempDir())
	long := "SELECT " + strings.Repeat("x", 160) + " AS value"
	if err := a.history.Add(app.HistoryEntry{ConnID: a.activeConnID(), SQL: long, OK: true}); err != nil {
		t.Fatal(err)
	}
	a.modal.HistoryOpen.Set(true)
	tt.Frame()
	if !tt.HasExactText(long) {
		t.Fatalf("history summary truncated early: %v", tt.Texts())
	}
	// 摘要占满行内剩余宽度，而不是被固定字符数截短。
	if r, ok := tt.Find(long); !ok || r.W < 400 {
		t.Fatalf("history summary should use the row width: %v ok=%v", r, ok)
	}
}

// 历史 SQL 和对象树「插入预览 SQL」一致：落在光标语句下方，不在光标处切断语句。
func TestHistoryPanelInsertBelowStatement(t *testing.T) {
	a, tt := focusEditor(t, "SELECT 1;")
	a.history = app.OpenHistory(t.TempDir())
	if err := a.history.Add(app.HistoryEntry{ConnID: a.activeConnID(), SQL: "SELECT 42 AS answer", OK: true}); err != nil {
		t.Fatal(err)
	}
	a.setSelection(2, 2) // 光标在语句中间
	a.modal.HistoryOpen.Set(true)
	tt.Frame()
	if !tt.HasText("SQL 历史") {
		t.Fatalf("panel missing: %q", tt.Texts())
	}
	if err := tt.Click("插入到语句下方"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	want := "SELECT 1;\nSELECT 42 AS answer;"
	if got := a.activeText(); got != want {
		t.Fatalf("插入位置不对:\n got %q\nwant %q", got, want)
	}
	start, _ := a.code.CaretRunes()
	if got := string([]rune(a.activeText())[:start]); !strings.HasSuffix(got, "SELECT 42 AS answer;") {
		t.Fatalf("插入后光标不在新 SQL 末尾: %q", got)
	}
	if a.modal.HistoryOpen.Get() {
		t.Fatal("panel must close after insert")
	}
}

// 历史行的执行状态和编辑器 gutter 一致：成功绿点、失败红点，不再用 ✓/✗。
func TestHistoryPanelStatusDots(t *testing.T) {
	a, tt := focusEditor(t, "")
	a.history = app.OpenHistory(t.TempDir())
	for _, e := range []app.HistoryEntry{
		{ConnID: a.activeConnID(), SQL: "SELECT 1", OK: true},
		{ConnID: a.activeConnID(), SQL: "SELECT nope", OK: false},
	} {
		if err := a.history.Add(e); err != nil {
			t.Fatal(err)
		}
	}
	a.modal.HistoryOpen.Set(true)
	tt.Frame()
	img := tt.Image()
	for label, want := range map[string]style.Color{"成功": a.stmtOKColor, "失败": a.stmtErrColor} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("status dot %q missing: %v", label, tt.Texts())
		}
		if !rectHasColor(img, r, want) {
			t.Fatalf("status dot %q should be %v", label, want)
		}
	}
	if tt.HasText("✓") || tt.HasText("✗") {
		t.Fatalf("history rows must not use ✓/✗: %v", tt.Texts())
	}
}
