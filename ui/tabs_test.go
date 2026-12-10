package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

func newConsoleRoot(t *testing.T) *root {
	t.Helper()
	a := newRoot("")
	a.store = app.LoadStore(filepath.Join(t.TempDir(), "connections.json"))
	a.tree.MetaCache = app.NewMetaCache(filepath.Join(t.TempDir(), "meta"))
	a.tabs.Consoles, a.tabs.LastVer = map[string]*app.Console{}, map[string]uint64{}
	return a
}

func mustWorkspace(t *testing.T, m *app.ConsoleManager) app.WorkspaceRecord {
	t.Helper()
	ws, ok := m.ActiveWorkspace()
	if !ok {
		t.Fatal("no active workspace")
	}
	return ws
}

func seedConsoleConn(t *testing.T, a *root, name string) app.ConnProfile {
	t.Helper()
	p := app.ConnProfile{Name: name, Kind: "sqlite", Path: seedConnFile(t)}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	return a.store.List()[len(a.store.List())-1]
}

func TestTabBarShowsWorkspaceMembers(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	if _, err := a.consoleMgr().Create(prof.ID, "查询一"); err != nil {
		t.Fatal(err)
	}
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	// 一个数据源只打开一个控制台：标签只显示数据源名。
	if !tt.HasText("本地") {
		t.Fatalf("tab missing: %q", tt.Texts())
	}
	if tt.HasText("查询一") {
		t.Fatalf("single console should omit its name: %q", tt.Texts())
	}
	if !tt.HasText("默认") {
		t.Fatalf("workspace switcher missing: %q", tt.Texts())
	}

	// 同一个数据源再开一个控制台：两个标签都显示「数据源 / 控制台」。
	if _, err := a.consoleMgr().Create(prof.ID, "查询二"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("查询一") || !tt.HasText("查询二") {
		t.Fatalf("console names should show with two open consoles: %q", tt.Texts())
	}
}

func TestTabClickSwitchesBufferAndCaret(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	m := a.consoleMgr()
	first, _ := m.Create(prof.ID, "A")
	m.SetText(first.ID, "SELECT 1")
	second, _ := m.Create(prof.ID, "B")
	m.SetText(second.ID, "SELECT 2")
	m.SetCaret(second.ID, 3, 3)

	if !a.activateConsole(first.ID) {
		t.Fatal("activate A")
	}
	if got := a.activeText(); got != "SELECT 1" {
		t.Fatalf("buffer: %q", got)
	}
	if !a.activateConsole(second.ID) {
		t.Fatal("activate B")
	}
	if got := a.activeText(); got != "SELECT 2" {
		t.Fatalf("buffer: %q", got)
	}
	if s, e := a.code.CaretRunes(); s != 3 || e != 3 {
		t.Fatalf("caret of B: %d,%d", s, e)
	}
	// 失焦后再激活 A：A 的光标也应从元数据恢复（0/0）
	if !a.activateConsole(first.ID) {
		t.Fatal("reactivate A")
	}
	if s, e := a.code.CaretRunes(); s != 0 || e != 0 {
		t.Fatalf("caret of A: %d,%d", s, e)
	}
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if s, e := a.code.CaretRunes(); s != 0 || e != 0 {
		t.Fatalf("frames must not move the caret: %d,%d", s, e)
	}
}

func TestTabDirtyMarker(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	rec, _ := a.consoleMgr().Create(prof.ID, "脏")
	a.consoleMgr().SetText(rec.ID, "SELECT 1")
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if !tt.HasText("●") {
		t.Fatalf("dirty dot missing: %q", tt.Texts())
	}
	a.consoleMgr().Flush(rec.ID)
	tt.Frame()
	if tt.HasText("● 脏") {
		t.Fatalf("dirty dot must clear after flush: %q", tt.Texts())
	}
}

func TestTabCreateButtonNeedsConnection(t *testing.T) {
	a := newConsoleRoot(t)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	// mygo 的 headless Click 不会因 Disabled 报错，因此断言副作用：没有连接时点＋不得建工作区/控制台。
	_ = tt.Click("＋")
	if m := a.consoleMgr(); len(m.Workspaces()) != 0 || len(m.Open()) != 0 {
		t.Fatalf("＋ must not create anything without a connection: ws=%d open=%d", len(m.Workspaces()), len(m.Open()))
	}
}

func TestCaretClampedAfterExternalShorten(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	m := a.consoleMgr()
	rec, _ := m.Create(prof.ID, "c")
	m.SetText(rec.ID, "SELECT 1")
	m.SetCaret(rec.ID, 500, 500) // 超出正文长度
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate")
	}
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	tt.Frame()
	limit := len([]rune("SELECT 1"))
	if s, e := a.code.CaretRunes(); s > limit || e > limit {
		t.Fatalf("caret not clamped: %d %d", s, e)
	}
}

func TestEmptyStateHintWithoutConsole(t *testing.T) {
	a := newConsoleRoot(t)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if !tt.HasText("在左侧数据源下新建或打开控制台") {
		t.Fatalf("hint missing: %q", tt.Texts())
	}
}

func TestWorkspaceCreateAndSwitch(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	m := a.consoleMgr()
	recA, err := m.Create(prof.ID, "A")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(recA.ID) {
		t.Fatal("activate A")
	}
	firstWS := mustWorkspace(t, m)

	a.openModal("ws-new", "", "B")
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if !tt.HasText("新建工作区") {
		t.Fatalf("modal missing: %q", tt.Texts())
	}
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	ws, ok := m.ActiveWorkspace()
	if !ok || ws.Name != "B" {
		t.Fatalf("active workspace: %+v %v", ws, ok)
	}
	if len(m.Open()) != 0 {
		t.Fatalf("new workspace must start empty: %+v", m.Open())
	}
	if a.tabs.ActiveConsole != "" {
		t.Fatalf("editor must be in empty state, active=%q", a.tabs.ActiveConsole)
	}
	if !tt.HasText("在左侧数据源下新建或打开控制台") {
		t.Fatalf("empty hint missing: %q", tt.Texts())
	}

	a.deferSwitchWorkspace(firstWS.ID)
	tt.Frame()
	tt.Frame()
	if a.tabs.ActiveConsole != recA.ID {
		t.Fatalf("switching back must restore A: %q", a.tabs.ActiveConsole)
	}
	if got := a.activeText(); got != "" {
		t.Fatalf("A body: %q", got)
	}
}

func TestWorkspaceDeleteKeepsConsoles(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	m := a.consoleMgr()
	rec, _ := m.Create(prof.ID, "A")
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate A")
	}
	ws := mustWorkspace(t, m)
	a.openModal("ws-delete", ws.ID, ws.Name)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := m.ActiveWorkspace(); ok {
		t.Fatal("workspace must be deleted")
	}
	if a.tabs.ActiveConsole != "" {
		t.Fatalf("editor must be empty: %q", a.tabs.ActiveConsole)
	}
	if recs := m.ConsolesOf(prof.ID); len(recs) != 1 {
		t.Fatalf("console must survive: %+v", recs)
	}
}

func TestSwitchKeepsCaretWithWideRunes(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	m := a.consoleMgr()
	A, _ := m.Create(prof.ID, "甲")
	m.SetText(A.ID, "SELECT '你好😀'")
	_ = m.Flush(A.ID)
	B, _ := m.Create(prof.ID, "乙")
	m.SetText(B.ID, "SELECT 'B'")
	_ = m.Flush(B.ID)
	if !a.activateConsole(A.ID) {
		t.Fatal("activate A")
	}
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	tt.Frame()
	a.setSelection(9, 9)
	tt.Frame()
	if err := tt.Click("乙"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if err := tt.Click("甲"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if got := a.activeText(); got != "SELECT '你好😀'" {
		t.Fatalf("body: %q", got)
	}
	if s, e := a.code.CaretRunes(); s != 9 || e != 9 {
		t.Fatalf("caret must come back at the same rune: %d,%d", s, e)
	}
}

func TestCtrlSSavesActiveConsole(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	m := a.consoleMgr()
	rec, _ := m.Create(prof.ID, "保存")
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate")
	}
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	tt.Click("编辑器")
	tt.Frame()
	a.setActiveText("SELECT 'saved'")
	tt.Frame() // 帧首同步正文版本
	tt.Key(ui.Ctrl, ui.KeyS)
	tt.Frame()
	text, err := app.ConsoleFiles{Dir: a.store.ConsolesDir(), Store: a.store}.Read(rec.ID)
	if err != nil || text != "SELECT 'saved'" {
		t.Fatalf("Ctrl+S must flush the console: %q %v", text, err)
	}
}

func TestTabBarScrollsHorizontally(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	m := a.consoleMgr()
	var last app.ConsoleRecord
	for i := 1; i <= 10; i++ {
		rec, err := m.Create(prof.ID, fmt.Sprintf("查询%02d", i))
		if err != nil {
			t.Fatal(err)
		}
		last = rec
	}
	tt := newRootTester(t, a, 760, 700)
	tt.Frame()
	// 不再折叠：窄窗口没有 More 溢出菜单。
	if tt.HasText("More") {
		t.Fatalf("标签行不应再折叠成 More 菜单: %q", tt.Texts())
	}
	first, ok := tt.Find("查询01")
	if !ok || first.X < 0 || first.X > 760 {
		t.Fatalf("第一个标签应留在可视区: %v %v", first, ok)
	}
	if far, ok := tt.Find("查询10"); ok && far.X < 760 {
		t.Fatalf("放不下的标签应被裁到可视区外: %v", far)
	}
	if max := a.tabs.TabScroll.MaxX(); max <= 0 {
		t.Fatalf("标签行应可横向滚动: MaxX=%v", max)
	}
	// 标签行右侧只留基于当前数据源的新建入口；超出可视区的标签靠横向滚动。
	if _, ok := tt.Find(locales.TabNewConsole()); !ok {
		t.Fatalf("标签行右侧应有新建控制台入口: %q", tt.Texts())
	}
	if !tt.HasText("默认") {
		t.Fatalf("workspace switcher must stay visible: %q", tt.Texts())
	}
	// 竖滚轮在标签行上转成横向滚动。
	y := first.Y + first.H/2
	if a.tabs.TabScrollShown {
		t.Fatal("静止时标签行滚动条应隐藏")
	}
	tt.Scroll(first.X+10, y, 0, 120)
	tt.Frame()
	if a.tabs.TabScroll.X() <= 0 {
		t.Fatalf("滚轮应把标签行横向滚动: X=%v", a.tabs.TabScroll.X())
	}
	if !a.tabs.TabScrollShown {
		t.Fatal("滚动时标签行滚动条应可见")
	}
	// 滚到最右：最后一个标签进入可视区，第一个被裁掉。
	tt.Scroll(400, y, 0, 10000)
	tt.Frame()
	if a.tabs.TabScroll.X() < a.tabs.TabScroll.MaxX()-0.5 {
		t.Fatalf("滚轮应滚到最右: X=%v MaxX=%v", a.tabs.TabScroll.X(), a.tabs.TabScroll.MaxX())
	}
	if lastRect, ok := tt.Find("查询10"); !ok || lastRect.X+lastRect.W > 760.5 {
		t.Fatalf("最右时最后一个标签应可见: %v %v", lastRect, ok)
	}
	// 激活靠后的控制台时，标签行自动把它滚进可视区。
	a.tabs.TabScroll.ScrollTo(0, 0)
	tt.Frame()
	if !a.activateConsole(last.ID) {
		t.Fatal("activate")
	}
	tt.Frame()
	tt.Frame()
	tt.Frame()
	if a.tabs.TabScroll.X() <= 0 {
		t.Fatalf("激活后的标签应被滚进可视区: X=%v", a.tabs.TabScroll.X())
	}
	// 停手 2 秒后滚动条消失。
	tt.Advance(2*time.Second + 10*time.Millisecond)
	if a.tabs.TabScrollShown {
		t.Fatal("停手 2 秒后标签行滚动条应隐藏")
	}
}

// 按住横向滚动条拖动时，即使指针停顿超过滚动条显示时间，拖动也必须接着走：
// 历史 bug 是到点关掉坐标轴，mygo 立刻结束拖动，表现为「拖着拖着就消失」。
func TestTabBarScrollbarDragSurvivesLinger(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	m := a.consoleMgr()
	for i := 1; i <= 10; i++ {
		if _, err := m.Create(prof.ID, fmt.Sprintf("查询%02d", i)); err != nil {
			t.Fatal(err)
		}
	}
	tt := newRootTester(t, a, 760, 700)
	tt.Frame()
	bar, ok := tt.Find(locales.TabToolbarLabel())
	if !ok {
		t.Fatalf("没有控制台标签行: %v", tt.Texts())
	}
	first, ok := tt.Find("查询01")
	if !ok {
		t.Fatalf("没有标签: %v", tt.Texts())
	}
	// 先滚一下：隐藏的滚动条不接受按下。
	tt.Scroll(first.X+10, first.Y+first.H/2, 0, 120)
	tt.Frame()
	start := a.tabs.TabScroll.X()
	if start <= 0 || !a.tabs.TabScrollShown {
		t.Fatalf("滚动应让滚动条现身: X=%v shown=%v", start, a.tabs.TabScrollShown)
	}
	// 滑块几何按 mygo 的 scrollBars 复算：轨道落在标签行最下面 6px，
	// 滑块宽 2px，轨道两端各留 2px，位置按滚动比例走。
	maxX := a.tabs.TabScroll.MaxX()
	inner := bar.W - 4
	thumb := min(max(inner*bar.W/(maxX+bar.W), 24), inner)
	travel := inner - thumb
	x := bar.X + 2 + travel*start/maxX + thumb/2
	y := bar.Y + bar.H - 3
	tt.Press(x, y)
	tt.Frame()
	tt.Move(x+30, y)
	tt.Frame()
	dragged := a.tabs.TabScroll.X()
	if dragged <= start {
		t.Fatalf("按住滑块右拖应滚动: %v -> %v", start, dragged)
	}
	// 停在原地超过显示时间：指针还按着时滚动条不能藏起来（1.0 的拖动
	// 由框架自己维护，长时间停顿会结束这次拖动，但滚动条必须仍在）。
	tt.Advance(tabScrollbarLinger + 100*time.Millisecond)
	if !a.tabs.TabScrollShown {
		t.Fatal("指针按着时滚动条不应隐藏")
	}
	tt.Release(x+60, y)
	tt.Frame()
	// 松开后重新按住滑块仍能拖动。
	start2 := a.tabs.TabScroll.X()
	maxX2 := a.tabs.TabScroll.MaxX()
	inner2 := bar.W - 4
	thumb2 := min(max(inner2*bar.W/(maxX2+bar.W), 24), inner2)
	travel2 := inner2 - thumb2
	x2 := bar.X + 2 + travel2*start2/maxX2 + thumb2/2
	tt.Press(x2, y)
	tt.Frame()
	tt.Move(x2+30, y)
	tt.Frame()
	if a.tabs.TabScroll.X() <= start2 {
		t.Fatalf("重新按住滑块应能拖动: %v -> %v", start2, a.tabs.TabScroll.X())
	}
	tt.Release(x2+30, y)
	tt.Frame()
}

// 标签行右侧的 + 按当前激活控制台的数据源新建控制台并激活它。
func TestTabBarCreatesConsoleFromActiveDatasource(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	m := a.consoleMgr()
	first, err := m.Create(prof.ID, "一")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(first.ID) {
		t.Fatal("activate")
	}
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if err := tt.Click(locales.TabNewConsole()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	recs := m.ConsolesOf(prof.ID)
	if len(recs) != 2 {
		t.Fatalf("应在当前数据源下新建控制台: %d", len(recs))
	}
	cur, ok := a.store.GetConsole(a.tabs.ActiveConsole)
	if !ok || cur.ConnectionID != prof.ID || cur.ID == first.ID {
		t.Fatalf("新控制台应被激活且属于当前数据源: %v %v", cur, ok)
	}
}

// dragTabCtrl 按住 Ctrl 从一个标签拖到另一个标签的指定横向位置（相对文本矩形）。
func dragTabCtrl(tt *testRootTester, from, to ui.Rect, toX float32) {
	tt.HoldModifiers(ui.Ctrl)
	tt.Frame()
	sx, sy := from.X+from.W/2, from.Y+from.H/2
	tt.Press(sx, sy)
	tt.HoldModifiers(ui.Ctrl)
	tt.Frame()
	for k := 1; k <= 4; k++ {
		f := float32(k) / 4
		tt.Move(sx+(toX-sx)*f, sy)
	}
	tt.Release(toX, sy)
	tt.Frame()
	tt.HoldModifiers(0)
	tt.Frame()
}

// 按住 Ctrl 拖动标签可以调整控制台在工作区内的顺序。
func TestTabDragReordersWorkspace(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	m := a.consoleMgr()
	c1, _ := m.Create(prof.ID, "一")
	c2, _ := m.Create(prof.ID, "二")
	c3, _ := m.Create(prof.ID, "三")
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	rc1, ok1 := tt.Find("一")
	rc3, ok3 := tt.Find("三")
	if !ok1 || !ok3 {
		t.Fatalf("tabs missing: %v", tt.Texts())
	}
	// 把「一」拖到「三」的右半边（标签右边缘）：插到「三」后面，即工作区末尾。
	dragTabCtrl(tt, rc1, rc3, rc3.X+rc3.W-2)
	ws := mustWorkspace(t, m)
	want := []string{c2.ID, c3.ID, c1.ID}
	if len(ws.Members) != 3 || ws.Members[0] != want[0] || ws.Members[1] != want[1] || ws.Members[2] != want[2] {
		t.Fatalf("after drag: %v want %v", ws.Members, want)
	}
}

// 不按 Ctrl 拖动不会改顺序。
func TestTabDragRequiresCtrl(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	m := a.consoleMgr()
	c1, _ := m.Create(prof.ID, "一")
	m.Create(prof.ID, "二")
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	r1, _ := tt.Find("一")
	r2, _ := tt.Find("二")
	sx, sy := r2.X+r2.W/2, r2.Y+r2.H/2
	tt.Press(sx, sy)
	tt.Move(r1.X+2, sy)
	tt.Release(r1.X+2, sy)
	tt.Frame()
	ws := mustWorkspace(t, m)
	if len(ws.Members) != 2 || ws.Members[0] != c1.ID {
		t.Fatalf("drag without Ctrl reordered: %v", ws.Members)
	}
}

// Ctrl+Tab 在最近使用的两个控制台之间切换。
func TestCtrlTabSwitchesRecentConsole(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	m := a.consoleMgr()
	c1, _ := m.Create(prof.ID, "一")
	c2, _ := m.Create(prof.ID, "二")
	if !a.activateConsole(c1.ID) {
		t.Fatal("activate 1")
	}
	if !a.activateConsole(c2.ID) {
		t.Fatal("activate 2")
	}
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyTab)
	tt.Frame()
	tt.Frame()
	if a.tabs.ActiveConsole != c1.ID {
		t.Fatalf("Ctrl+Tab should go back to the previous console: %q", a.tabs.ActiveConsole)
	}
	tt.Key(ui.Ctrl, ui.KeyTab)
	tt.Frame()
	tt.Frame()
	if a.tabs.ActiveConsole != c2.ID {
		t.Fatalf("Ctrl+Tab again should toggle back: %q", a.tabs.ActiveConsole)
	}
}

// 没有未保存改动时，右键「重新加载」直接读盘，不弹确认。
func TestConsoleReloadCleanWithoutConfirm(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	first, err := a.consoleMgr().Create(prof.ID, "查询一")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.consoleMgr().Create(prof.ID, "查询二"); err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(first.ID) {
		t.Fatal("activate")
	}
	files := app.ConsoleFiles{Dir: a.store.ConsolesDir(), Store: a.store}
	if err := files.Write(first.ID, "SELECT 88;\n"); err != nil {
		t.Fatal(err)
	}
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if err := tt.RightClick("查询一"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem(locales.TabMenuReload()); err != nil {
		t.Fatalf("右键菜单缺少重新加载: %v", err)
	}
	tt.Frame()
	if a.modal.ReloadConfirmOpen {
		t.Fatal("没有未保存改动时不应弹确认")
	}
	if got := a.code.Text(); got != "SELECT 88;\n" {
		t.Fatalf("应从磁盘重新加载: %q", got)
	}
}

func TestCloseAllConsolesSavesAndCloses(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	m := a.consoleMgr()
	first, err := m.Create(prof.ID, "一")
	if err != nil {
		t.Fatal(err)
	}
	second, err := m.Create(prof.ID, "二")
	if err != nil {
		t.Fatal(err)
	}
	a.activateConsole(second.ID)
	a.setActiveText("SELECT 2\n")
	a.syncActiveBuffer()
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if err := tt.RightClick("本地 / 一"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem(locales.TabMenuCloseAll()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if open := m.Open(); len(open) != 0 {
		t.Fatalf("close all left consoles open: %v", open)
	}
	data, err := os.ReadFile(second.FilePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "SELECT 2\n" {
		t.Fatalf("active console not saved before close: %q", data)
	}
	if _, err := os.Stat(first.FilePath); err != nil {
		t.Fatalf("first console file missing: %v", err)
	}
	if a.tabs.ActiveConsole != "" {
		t.Fatalf("active console should be clear: %q", a.tabs.ActiveConsole)
	}
}

func TestCloseAllStopsOnExternalConflict(t *testing.T) {
	a, prof, path := externalRoot(t, "SELECT 1\n")
	extID := a.tabs.ActiveConsole
	if _, err := a.consoleMgr().Create(prof.ID, "其他"); err != nil {
		t.Fatal(err)
	}
	a.activateConsole(extID)
	a.setActiveText("local edit\n")
	a.syncActiveBuffer()
	if err := os.WriteFile(path, []byte("outside edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.pollExternalFiles(true)
	before := len(a.consoleMgr().Open())
	a.closeAllConsoles()
	if got := len(a.consoleMgr().Open()); got != before {
		t.Fatalf("conflict must stop closing all: before=%d after=%d", before, got)
	}
	if !a.external.ResolveOpen {
		t.Fatal("conflict must open the resolve dialog")
	}
	a.drainDeferred()
	if a.tabs.ActiveConsole != extID {
		t.Fatalf("conflict console not activated: %q", a.tabs.ActiveConsole)
	}
}

// 弹窗注册表只随外壳信号重绘：渲染后再打开工作区弹窗也必须出现。
func TestWorkspaceModalOpensAfterFrame(t *testing.T) {
	a := newConsoleRoot(t)
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	a.openModal("ws-new", "", "")
	tt.Frame()
	if !tt.HasText(locales.ModalNewWorkspace()) {
		t.Fatalf("new workspace modal missing: %q", tt.Texts())
	}
}

// 切到空工作区时编辑区和结果区都要清空，旧结果不能留在屏幕上。
func TestSwitchToEmptyWorkspaceClearsEditorAndResult(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	m := a.consoleMgr()
	rec, err := m.Create(prof.ID, "A")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate A")
	}
	a.setActiveText("SELECT OLD_CONSOLE_BODY")
	a.runtimeFor(rec.ID).SetOutcome(&engine.QueryResult{
		IsQuery: true,
		Columns: []string{"v"},
		Rows:    [][]any{{"old-result"}},
	}, "")
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	if !tt.HasText("old-result") {
		t.Fatalf("precondition: result missing: %q", tt.Texts())
	}
	blank, err := m.CreateWorkspace("blank")
	if err != nil {
		t.Fatal(err)
	}
	a.deferSwitchWorkspace(blank.ID)
	tt.Frame()
	tt.Frame()
	if a.tabs.ActiveConsole != "" {
		t.Fatalf("active console = %q", a.tabs.ActiveConsole)
	}
	if got := a.code.Text(); got != "" {
		t.Fatalf("editor must be empty: %q", got)
	}
	if !a.grid.hidden.Peek() {
		t.Fatal("result grid must be hidden on empty workspace")
	}
	if tt.HasText("old-result") {
		t.Fatalf("old result still visible: %q", tt.Texts())
	}
	if tt.HasText("SELECT OLD_CONSOLE_BODY") {
		t.Fatalf("old editor body still visible: %q", tt.Texts())
	}
}
