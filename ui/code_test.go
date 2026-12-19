package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/app"
	"db-g/locales"
)

// 选中 SQL 后右键菜单里有「运行」，选择后只执行选区。
func TestEditorSelectionContextMenuRunsSelection(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	if err := a.openConn(prof); err != nil {
		t.Fatal(err)
	}
	rec, err := a.consoleMgr().Create(prof.ID, "查询")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate console")
	}
	a.setActiveText("SELECT 1;\nSELECT 2;")
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	// 选中第一条语句，Shift+F10 打开编辑器菜单。
	rect, ok := tt.Find(locales.TopEditor())
	if !ok {
		t.Fatalf("editor missing: %q", tt.Texts())
	}
	tt.ClickAt(rect.X+90, rect.Y+20)
	tt.Frame()
	a.setSelection(0, len([]rune("SELECT 1")))
	tt.Frame()
	if _, _, has := a.code.Selection(); !has {
		t.Fatal("setup: selection missing")
	}
	tt.Key(ui.Shift, ui.KeyF10)
	tt.Frame()
	menu := tt.Menu()
	if !slices.Contains(menu, locales.EditorRun()) {
		t.Fatalf("Run missing from menu: %v", menu)
	}
	if err := tt.ChooseMenuItem(locales.EditorRun()); err != nil {
		t.Fatal(err)
	}
	waitStmts(t, a, tt, 1)
	ran := false
	for _, run := range a.tabs.StmtRuns {
		if strings.Contains(run.sql, "SELECT 1") && !strings.Contains(run.sql, "SELECT 2") {
			ran = true
		}
	}
	if !ran {
		t.Fatalf("menu Run should execute the selection: %+v", a.tabs.StmtRuns)
	}
}

// 有真实窗口时右键菜单改为窗口内绘制，颜色跟随应用主题，而不是系统的
// 深灰色原生菜单；headless 测试默认仍是系统菜单（便于 tt.Menu 断言）。
func TestContextMenusDrawnInWindow(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	if err := a.openConn(prof); err != nil {
		t.Fatal(err)
	}
	rec, err := a.consoleMgr().Create(prof.ID, "查询")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate console")
	}
	a.setActiveText("SELECT 1;")
	a.drawnMenus = true
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	rect, ok := tt.Find(locales.TopEditor())
	if !ok {
		t.Fatalf("editor missing: %q", tt.Texts())
	}
	tt.ClickAt(rect.X+90, rect.Y+20)
	tt.Frame()
	a.setSelection(0, len([]rune("SELECT 1")))
	tt.Frame()
	tt.Key(ui.Shift, ui.KeyF10)
	tt.Frame()
	if menu := tt.Menu(); menu != nil {
		t.Fatalf("menus must be drawn in the window, got system menu: %v", menu)
	}
	if !tt.HasText(locales.EditorRun()) {
		t.Fatalf("drawn menu missing %q: %q", locales.EditorRun(), tt.Texts())
	}
}

func newTestCode() *codeEditor { return newCodeEditor("在左侧数据源下新建或打开控制台") }
func TestCodeEditorRuneByteRoundTrip(t *testing.T) {
	c := newTestCode()
	text := "SELECT '你好😀' AS s" // 含 CJK 与 4 字节 emoji
	c.SetActive("c1", text)
	for _, runePos := range []int{0, 7, 8, 10, 14, len([]rune(text))} {
		c.SetSelection(runePos, runePos)
		if s, e := c.CaretRunes(); s != runePos || e != runePos {
			t.Fatalf("caret %d round trip → %d,%d", runePos, s, e)
		}
	}
	c.SetSelection(8, 10) // '你好'
	if got, ok := c.SelectedText(); !ok || got != "你好" {
		t.Fatalf("selected text = %q ok=%v", got, ok)
	}
	if s, e, has := c.Selection(); !has || s != runeToByte(text, 8) || e != runeToByte(text, 10) {
		t.Fatalf("byte selection = %d,%d", s, e)
	}
}

func TestCodeEditorPerConsoleBuffers(t *testing.T) {
	c := newTestCode()
	c.SetActive("a", "SELECT 'A'")
	c.SetActive("b", "SELECT 'B'")
	if len(c.buffers) != 2 {
		t.Fatalf("each console keeps its own buffer: %d", len(c.buffers))
	}
	c.SetActive("a", "SELECT 'A'")
	if got := c.Text(); got != "SELECT 'A'" {
		t.Fatalf("buffer per console: %q", got)
	}
	c.SetActive("b", "SELECT 'B'")
	if got := c.Text(); got != "SELECT 'B'" {
		t.Fatalf("buffer per console: %q", got)
	}
}

func TestCodeEditorResetHasNoUndoButTypingDoes(t *testing.T) {
	c := newTestCode()
	c.SetActive("a", "SELECT 1")
	c.SetText("SELECT 2")
	if c.state.Buffer.CanUndo() {
		t.Fatal("SetText/Reset must not create an undo step")
	}
	c.Insert("3")
	if !c.state.Buffer.CanUndo() {
		t.Fatal("typing must create an undo step")
	}
}

func TestCodeEditorEmptyState(t *testing.T) {
	c := newTestCode()
	c.SetActive("a", "SELECT 1")
	c.Clear()
	if c.Text() != "" || c.ByteLen() != 0 {
		t.Fatalf("clear: text=%q bytes=%d", c.Text(), c.ByteLen())
	}
	if _, _, has := c.Selection(); has {
		t.Fatal("empty state must have no selection")
	}
	if _, ok := c.SelectedText(); ok {
		t.Fatal("empty state has no selected text")
	}
	// 清空后仍可重新激活原来的控制台（Buffer 未丢）
	c.SetActive("a", "SELECT 1")
	if got := c.Text(); got != "SELECT 1" {
		t.Fatalf("reactivate after clear: %q", got)
	}
}

func TestCodeEditorDropForgetsBuffer(t *testing.T) {
	c := newTestCode()
	c.SetActive("a", "SELECT 1")
	c.Drop("a")
	if len(c.buffers) != 0 {
		t.Fatalf("drop must forget the buffer: %d", len(c.buffers))
	}
	if c.active != "" || c.Text() != "" {
		t.Fatalf("dropping the active console clears the editor: active=%q", c.active)
	}
}

func TestCtrlEnterIsTakenFromTheEditor(t *testing.T) {
	c := newTestCode()
	c.SetActive("a", "SELECT 1")
	tt := newTester(t, func() {
		c.View().AutoFocus()
	}, 800, 400)
	tt.Frame()
	before := c.Text()
	tt.Key(ui.Ctrl, ui.KeyEnter)
	tt.Frame()
	if got := c.Text(); got != before {
		t.Fatalf("Ctrl+Enter must not edit the text: %q", got)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := c.Text(); got == before {
		t.Fatal("plain Enter must still insert a newline")
	}
}

func TestCodeEditorKeepsUndoAcrossConsoleSwitch(t *testing.T) {
	c := newTestCode()
	c.SetActive("a", "SELECT 1")
	c.Insert("x")
	edited := c.Text()
	if !c.state.Buffer.CanUndo() {
		t.Fatal("typing must create an undo step")
	}
	c.SetActive("b", "SELECT 2")
	c.SetActive("a", edited) // 切回来时正文与 Buffer 一致：不得清空撤销历史
	if !c.state.Buffer.CanUndo() {
		t.Fatal("undo history must survive switching between consoles")
	}
	c.state.Buffer.Undo()
	if got := c.Text(); got != "SELECT 1" {
		t.Fatalf("undo after switch: %q", got)
	}
}

func TestFormatActiveFormatsDocument(t *testing.T) {
	a := newConsoleRoot(t)
	a.setActiveText("select a,b from t where x=1")
	a.setSelection(0, 0)
	a.formatActive()
	want := "SELECT a,\n       b\nFROM t\nWHERE x = 1"
	if got := a.activeText(); got != want {
		t.Fatalf("format:\n%q\nwant\n%q", got, want)
	}
	if !a.code.state.Buffer.CanUndo() {
		t.Fatal("formatting must be undoable")
	}
}

func TestFormatActiveFormatsSelectionOnly(t *testing.T) {
	a := newConsoleRoot(t)
	a.setActiveText("-- keep me as is\nselect 1")
	start := len([]rune("-- keep me as is\n"))
	a.setSelection(start, start+len([]rune("select 1")))
	a.formatActive()
	if got := a.activeText(); got != "-- keep me as is\nSELECT 1" {
		t.Fatalf("selection format: %q", got)
	}
}

// 3 位数行号时，状态圆点必须留在行号数字左侧：圆点右缘不超过编辑器
// 左起 8 DIP。编辑器的 GutterMarks 从 +3 画 9 DIP 的点，会压到行号。
func TestGutterDotsStayLeftOfLineNumbers(t *testing.T) {
	c := newTestCode()
	lines := make([]string, 0, 120)
	for i := 1; i <= 120; i++ {
		lines = append(lines, fmt.Sprintf("SELECT %d;", i))
	}
	c.SetActive("a", strings.Join(lines, "\n"))
	c.state.ScrollTo(100)
	var th *ui.Theme
	tt := newTester(t, func() {
		ctx := ui.Current()
		th = ui.Untrack(func() *ui.Theme { return ctx.Theme() })
		c.marks = []myeditor.GutterMark{{Line: 100, Color: th.Success}}
		c.ViewWithDots().Label("ed")
	}, 800, 400)
	tt.Frame()
	tt.Frame()
	r, ok := tt.Find("ed")
	if !ok {
		t.Fatal("编辑器缺少标签")
	}
	img := tt.Image()
	maxX := -1
	for y := 0; y < img.Bounds().Dy(); y++ {
		for x := int(r.X); x < int(r.X+r.W); x++ {
			p := img.RGBAAt(x, y)
			if p.R == th.Success.R && p.G == th.Success.G && p.B == th.Success.B {
				maxX = max(maxX, x)
			}
		}
	}
	if maxX < 0 {
		t.Fatal("没有画出绿色状态圆点")
	}
	if got := float32(maxX) - r.X; got > 8 {
		t.Fatalf("状态圆点压到行号：右缘 x=%v > 8", got)
	}
}

// 格式化按控制台数据源方言词法化：MySQL 的反斜杠字符串整段保留。
func TestFormatActiveUsesConnectionDialect(t *testing.T) {
	a := newConsoleRoot(t)
	p := app.ConnProfile{Name: "mysql", Kind: "mysql", Host: "127.0.0.1", Port: 3306}
	added, err := a.store.AddProfile(p)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := a.consoleMgr().Create(added.ID, "查询")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate console")
	}
	a.setActiveText("select 'it\\'s' from t")
	a.setSelection(0, 0)
	a.formatActive()
	want := "SELECT 'it\\'s'\nFROM t"
	if got := a.activeText(); got != want {
		t.Fatalf("format:\n%q\nwant\n%q", got, want)
	}
}

// 格式化后光标回到原词：光标在 WHERE 里，格式化完仍在 WHERE 之后。
func TestFormatActiveKeepsCaret(t *testing.T) {
	a := newConsoleRoot(t)
	text := "select a from t where x=1"
	a.setActiveText(text)
	caret := strings.Index(text, "where") + len("where")
	a.setSelection(len([]rune(text[:caret])), len([]rune(text[:caret])))
	a.formatActive()
	got := a.activeText()
	wantOut := "SELECT a\nFROM t\nWHERE x = 1"
	if got != wantOut {
		t.Fatalf("format:\n%q\nwant\n%q", got, wantOut)
	}
	start, end, has := a.code.Selection()
	if has {
		t.Fatalf("caret must stay collapsed, got selection %d..%d", start, end)
	}
	if want := strings.Index(got, "WHERE") + len("WHERE"); start != want {
		t.Fatalf("caret = %d want %d (text %q)", start, want, got)
	}
}

// 格式化保留选区：选中一列，格式化后选区仍覆盖该列。
func TestFormatActiveKeepsSelection(t *testing.T) {
	a := newConsoleRoot(t)
	text := "select a,b from t"
	a.setActiveText(text)
	start := strings.Index(text, "a,b")
	a.setSelection(len([]rune(text[:start])), len([]rune(text[:start+3])))
	a.formatActive()
	got := a.activeText()
	s, e, has := a.code.Selection()
	if !has || got[s:e] != "a, b" {
		t.Fatalf("selection = %d..%d (text %q)", s, e, got)
	}
}

// 子查询缩进后，光标仍落在同一子查询内。
func TestFormatActiveCaretInSubquery(t *testing.T) {
	a := newConsoleRoot(t)
	text := "select * from (select abc from t) d"
	a.setActiveText(text)
	caret := strings.Index(text, "abc")
	a.setSelection(len([]rune(text[:caret])), len([]rune(text[:caret])))
	a.formatActive()
	got := a.activeText()
	s, _, has := a.code.Selection()
	if has || s != strings.Index(got, "abc") {
		t.Fatalf("caret = %d want %d (text %q)", s, strings.Index(got, "abc"), got)
	}
}

// 格式化后光标持久化仍按 rune 记账：重启恢复时位置不能漂移。
func TestFormatActiveCaretPersistsInRunes(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	if err := a.openConn(prof); err != nil {
		t.Fatal(err)
	}
	rec, err := a.consoleMgr().Create(prof.ID, "查询")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate console")
	}
	text := "select '你好' from t where x=1"
	a.setActiveText(text)
	caret := strings.Index(text, "where")
	a.setSelection(len([]rune(text[:caret])), len([]rune(text[:caret])))
	a.formatActive()
	a.syncActiveBuffer() // 落盘光标（rune 语义）
	got, _ := a.consoleMgr().Caret(rec.ID)
	want := len([]rune(a.activeText()[:strings.Index(a.activeText(), "WHERE")]))
	if got != want {
		t.Fatalf("persisted caret = %d want %d (%q)", got, want, a.activeText())
	}
}

// 正文比视口短时不应有可滚空间；长正文滚到底时末行贴住视口底，
// 且视口比编辑器外框矮一点，末行不顶着边框。
func TestEditorStopsAtLastLine(t *testing.T) {
	short, tt := focusEditor(t, strings.Join(slices.Repeat([]string{"SELECT 1;"}, 13), "\n"))
	rect, ok := tt.Find(locales.TopEditor())
	if !ok {
		t.Fatalf("editor missing: %q", tt.Texts())
	}
	tt.Wheel(rect.X+rect.W/2, rect.Y+rect.H/2, 0, 4000)
	tt.Frame()
	st := short.code.state
	if st.ScrollY() != 0 {
		t.Fatalf("13 行不足一屏却可滚动: scrollY=%.2f viewH=%.2f", st.ScrollY(), st.ViewportHeight())
	}
	if gap := float64(rect.H) - st.ViewportHeight(); gap < 4 || gap > 10 {
		t.Fatalf("视口应比外框矮一点留白: rect.H=%.2f viewH=%.2f", rect.H, st.ViewportHeight())
	}

	long, tt := focusEditor(t, strings.Join(slices.Repeat([]string{"SELECT 1;"}, 60), "\n"))
	rect, ok = tt.Find(locales.TopEditor())
	if !ok {
		t.Fatalf("editor missing: %q", tt.Texts())
	}
	tt.Wheel(rect.X+rect.W/2, rect.Y+rect.H/2, 0, 8000)
	tt.Frame()
	st = long.code.state
	lh := st.LineTop(1) - st.LineTop(0)
	lastBottom := st.LineTop(st.Buffer.LineCount()-1) + lh - st.ScrollY()
	if diff := lastBottom - st.ViewportHeight(); diff < -1 || diff > 1 {
		t.Fatalf("末行应贴在视口底: lastBottom=%.2f viewH=%.2f", lastBottom, st.ViewportHeight())
	}
	if float64(rect.H)-st.ViewportHeight() < 4 {
		t.Fatalf("末行会顶到外框: rect.H=%.2f viewH=%.2f", rect.H, st.ViewportHeight())
	}
}

// 布局重建会重挂编辑器（Dynamic 先挂新树再清理旧树）：重挂后的滚动与
// 输入必须落到新 State 上，不能踩到已被清理的旧编辑器上下文。
func TestEditorSurvivesLayoutRebuild(t *testing.T) {
	a, tt := focusEditor(t, strings.Join(slices.Repeat([]string{"SELECT 1;"}, 60), "\n"))
	tt.Frame()
	text := a.activeText()
	a.bumpLayout()
	tt.Frame()
	rect, ok := tt.Find(locales.TopEditor())
	if !ok {
		t.Fatalf("editor missing after rebuild: %q", tt.Texts())
	}
	tt.Wheel(rect.X+rect.W/2, rect.Y+rect.H/2, 0, 400)
	tt.Frame()
	if got := a.code.state.ScrollY(); got <= 0 {
		t.Fatalf("wheel did not scroll the remounted editor: %v", got)
	}
	tt.Type("x")
	tt.Frame()
	got := a.activeText()
	if got == text || strings.ReplaceAll(got, "x", "") != text {
		t.Fatalf("typing did not reach the remounted editor: %q", got)
	}
}

// 帧构建不能顺手读会话/编辑器信号：它们只在构建时读一次，不会跟随更新。
func TestEditorFrameHasNoUntrackedReads(t *testing.T) {
	_, tt := focusEditor(t, "SELECT 1")
	tt.Frame()
	if reads := tt.Untracked(); len(reads) > 0 {
		t.Fatalf("signals read outside bindings: %v", reads)
	}
}

func TestEditorTextCacheFollowsBufferVersion(t *testing.T) {
	c := newCodeEditor("")
	c.SetActive("c1", "SELECT 1")
	if got := c.Text(); got != "SELECT 1" {
		t.Fatalf("initial text = %q", got)
	}
	if got := c.Text(); got != "SELECT 1" {
		t.Fatalf("cached text = %q", got)
	}
	c.SetText("SELECT 2")
	if got := c.Text(); got != "SELECT 2" {
		t.Fatalf("after reset = %q", got)
	}
	c.SetSelectionBytes(len("SELECT 2"), len("SELECT 2"))
	c.Insert("\nSELECT 3")
	if got := c.Text(); got != "SELECT 2\nSELECT 3" {
		t.Fatalf("after insert = %q", got)
	}
	c.SetActive("c2", "SELECT 9")
	if got := c.Text(); got != "SELECT 9" {
		t.Fatalf("after buffer switch = %q", got)
	}
	c.SetActive("c1", "SELECT 2\nSELECT 3")
	if got := c.Text(); got != "SELECT 2\nSELECT 3" {
		t.Fatalf("after switching back = %q", got)
	}
}
