package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

// 编辑器/结果分隔线按窗口高度取比例：窗口变矮时两栏等比缩小。
func TestEditorResultSplitIsProportional(t *testing.T) {
	a := newTestRoot()
	a.con.SetOutcome(&engine.QueryResult{
		IsQuery: true,
		Columns: []string{"v"},
		Rows:    [][]any{{"alice"}},
	}, "")
	tt := newRootTester(t, a, 1200, 900)
	tt.Frame()
	big, ok := tt.Find("编辑器")
	if !ok {
		t.Fatal("editor missing")
	}
	tt.SetSize(1200, 600)
	tt.Frame()
	small, ok := tt.Find("编辑器")
	if !ok {
		t.Fatal("editor missing after resize")
	}
	if small.H >= big.H {
		t.Fatalf("editor should shrink with the window: %v -> %v", big.H, small.H)
	}
	// 编辑器按设置比例分配“窗口变矮减少的高度”；标题栏/工具栏/常驻状态栏是固定 chrome。
	got := (big.H - small.H) / float32(900-600)
	want := a.editorPercent.Get() / 100
	if got < want-0.06 || got > want+0.06 {
		t.Fatalf("editor keeps its share: shrunk %.3f want ~%.3f", got, want)
	}
}

func TestSafeUpdateOnlyDoesNotInvalidateResults(t *testing.T) {
	a := newTestRoot()
	a.con.SetOutcome(&engine.QueryResult{
		IsQuery: true,
		Columns: []string{"v"},
		Rows:    [][]any{{"alice"}},
	}, "")
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	rv, dots := a.resultVersion.Peek(), a.code.dotsVersion.Peek()
	made := tt.Stats().Made
	ran := false
	a.safeUpdateOnlyFunc(func(f func()) { f() }, func() { ran = true })
	if !ran {
		t.Fatal("callback must run")
	}
	if a.resultVersion.Peek() != rv || a.code.dotsVersion.Peek() != dots {
		t.Fatalf("light update must not bump result/editor signals: result %d->%d dots %d->%d",
			rv, a.resultVersion.Peek(), dots, a.code.dotsVersion.Peek())
	}
	tt.Frame()
	if got := tt.Stats().Made; got != made {
		t.Fatalf("light update rebuilt nodes: %d -> %d", made, got)
	}
}

// 结果区隐藏/最大化只触发停靠信号，不再 bump 外壳布局或标签版本。
func TestResultsDockUsesFocusedSignal(t *testing.T) {
	a := newTestRoot()
	a.con.SetOutcome(&engine.QueryResult{
		IsQuery: true,
		Columns: []string{"v"},
		Rows:    [][]any{{"alice"}},
	}, "")
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	layout, tabs, dock := a.layoutVersion.Peek(), a.tabs.Version.Peek(), a.resultsDockVersion.Peek()
	if err := tt.Click(locales.ResultHide()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.resultsDockVersion.Peek() == dock {
		t.Fatal("hiding results must bump resultsDockVersion")
	}
	if a.layoutVersion.Peek() != layout || a.tabs.Version.Peek() != tabs {
		t.Fatalf("dock change must not bump shell/tabs versions: layout %d->%d tabs %d->%d",
			layout, a.layoutVersion.Peek(), tabs, a.tabs.Version.Peek())
	}
	if err := tt.Click(locales.ResultShow()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("alice") {
		t.Fatalf("result must be back after restore: %q", tt.Texts())
	}
}

// Alt+D 显示/隐藏结果区；再按一次恢复。
func TestAltDTogglesResults(t *testing.T) {
	a := newTestRoot()
	a.con.SetOutcome(&engine.QueryResult{
		IsQuery: true,
		Columns: []string{"v"},
		Rows:    [][]any{{"alice"}},
	}, "")
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	if !tt.HasText("alice") {
		t.Fatalf("results should show first: %q", tt.Texts())
	}
	tt.Key(ui.Alt, ui.KeyD)
	tt.Frame()
	if !a.resultsHidden || tt.HasText("alice") {
		t.Fatalf("Alt+D should hide the results: hidden=%v", a.resultsHidden)
	}
	if _, ok := tt.Find(locales.TopFind()); !ok {
		t.Fatal("editor tools should stay")
	}
	tt.Key(ui.Alt, ui.KeyD)
	tt.Frame()
	if a.resultsHidden || !tt.HasText("alice") {
		t.Fatalf("Alt+D again should show the results: hidden=%v", a.resultsHidden)
	}
}

// 启动时（没有连接、没有结果）结果区默认收起；第一次执行语句时自动展开。
func TestResultsHiddenOnStartupUntilFirstRun(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "connections.json")
	a := newRootWithStore(storePath)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if !a.resultsHidden || !a.resultsIntroHidden {
		t.Fatalf("startup should hide the results: hidden=%v intro=%v", a.resultsHidden, a.resultsIntroHidden)
	}
	if _, ok := tt.Find(locales.TopEditor()); !ok {
		t.Fatalf("editor should occupy the pane: %q", tt.Texts())
	}
	if !tt.HasText(locales.ResultShow()) {
		t.Fatalf("floating restore button missing: %q", tt.Texts())
	}

	prof := seedConsoleConn(t, a, "本地")
	if err := a.openConn(prof); err != nil {
		t.Fatal(err)
	}
	rec, err := a.consoleMgr().Create(prof.ID, "首次")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate console")
	}
	a.setActiveText("SELECT 1")
	a.setSelection(0, len([]rune("SELECT 1")))
	tt.Frame()
	a.runSQL()
	for range 200 {
		if rt := a.currentRuntime(); rt.Result() != nil || rt.Err() != "" {
			break
		}
		tt.Frame()
	}
	tt.Frame()
	if rt := a.currentRuntime(); rt.Result() == nil && rt.Err() == "" {
		t.Fatal("timeout waiting for result")
	}
	if a.resultsHidden || a.resultsIntroHidden {
		t.Fatalf("first run should reveal the results: hidden=%v intro=%v", a.resultsHidden, a.resultsIntroHidden)
	}
	if !tt.HasText("1") {
		t.Fatalf("query result missing: %q", tt.Texts())
	}
}

// 结果区工具栏最右侧：最大化盖住编辑器、还原，以及隐藏后的悬浮恢复入口。
func TestResultDockMaximizeRestoreAndHide(t *testing.T) {
	a := newTestRoot()
	a.con.SetOutcome(&engine.QueryResult{
		IsQuery: true,
		Columns: []string{"v"},
		Rows:    [][]any{{"alice"}},
	}, "")
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	if _, ok := tt.Find("编辑器"); !ok {
		t.Fatalf("editor should show first: %q", tt.Texts())
	}
	before, ok := tt.Find("alice")
	if !ok {
		t.Fatalf("result row missing: %q", tt.Texts())
	}
	if err := tt.Click(locales.ResultMaximize()); err != nil {
		t.Fatalf("maximize: %v", err)
	}
	tt.Frame()
	if !a.resultsMaximized || !tt.HasText("alice") {
		t.Fatalf("results should fill the console: max=%v", a.resultsMaximized)
	}
	if _, ok := tt.Find("编辑器"); ok {
		t.Fatalf("editor must be covered while maximized: %q", tt.Texts())
	}
	if !tt.HasText("未连接数据源") {
		t.Fatalf("status bar must stay visible while maximized: %q", tt.Texts())
	}
	if after, ok := tt.Find("alice"); !ok || after.Y >= before.Y {
		t.Fatalf("maximized results should move up over the editor: before=%+v after=%+v ok=%v", before, after, ok)
	}
	if r, ok := tt.Find("未连接数据源"); !ok || r.Y+r.H > 800 {
		t.Fatalf("status bar pushed out of the window: %+v ok=%v", r, ok)
	}
	if err := tt.Click(locales.ResultRestore()); err != nil {
		t.Fatalf("restore: %v", err)
	}
	tt.Frame()
	if a.resultsMaximized || !tt.HasText("alice") {
		t.Fatalf("restore should bring the split back: max=%v", a.resultsMaximized)
	}
	if _, ok := tt.Find("编辑器"); !ok {
		t.Fatalf("editor should be back: %q", tt.Texts())
	}
	if err := tt.Click(locales.ResultHide()); err != nil {
		t.Fatalf("hide: %v", err)
	}
	tt.Frame()
	if !a.resultsHidden || tt.HasText("alice") {
		t.Fatalf("hide should remove the result pane: hidden=%v", a.resultsHidden)
	}
	if !tt.HasText(locales.ResultShow()) {
		t.Fatalf("floating restore button missing: %q", tt.Texts())
	}
	if r, ok := tt.Find(locales.ResultShow()); !ok || r.X+r.W < 1100 || r.Y < 600 {
		t.Fatalf("floating button should sit bottom-right: %+v ok=%v", r, ok)
	}
	if r, ok := tt.Find(locales.ResultShow()); ok {
		if foot, ok := tt.Find("未连接数据源"); !ok || r.Y+r.H > foot.Y {
			t.Fatalf("floating button overlaps the status bar: button=%+v footer=%+v ok=%v", r, foot, ok)
		}
	}
	if err := tt.Click(locales.ResultShow()); err != nil {
		t.Fatalf("floating restore: %v", err)
	}
	tt.Frame()
	if a.resultsHidden || !tt.HasText("alice") {
		t.Fatalf("floating button should show the results: hidden=%v", a.resultsHidden)
	}
}

// 从最大化状态 Alt+D 隐藏，再恢复时回到普通分屏，而不是继续占满。
func TestAltDHidesMaximizedResults(t *testing.T) {
	a := newTestRoot()
	a.con.SetOutcome(&engine.QueryResult{
		IsQuery: true,
		Columns: []string{"v"},
		Rows:    [][]any{{"alice"}},
	}, "")
	a.resultsMaximized = true
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	tt.Key(ui.Alt, ui.KeyD)
	tt.Frame()
	if !a.resultsHidden || a.resultsMaximized {
		t.Fatalf("Alt+D should hide and clear maximize: hidden=%v max=%v", a.resultsHidden, a.resultsMaximized)
	}
	tt.Key(ui.Alt, ui.KeyD)
	tt.Frame()
	if a.resultsHidden || a.resultsMaximized || !tt.HasText("alice") {
		t.Fatalf("Alt+D again should restore the split: hidden=%v max=%v", a.resultsHidden, a.resultsMaximized)
	}
}

// Ctrl+Q 打开所选对象的 DDL 弹窗。
func TestCtrlQShowsDDL(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	if err := a.openConn(prof); err != nil {
		t.Fatal(err)
	}
	a.selConn = prof
	a.selObj = engine.DBObject{Kind: engine.ObjectTable, Name: "users"}
	a.hasSelObj = true
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyQ)
	tt.Frame()
	if !a.modal.DDLOpen.Get() {
		t.Fatal("Ctrl+Q should open the DDL panel")
	}
	if !strings.Contains(a.modal.DDLTitle, "users") {
		t.Fatalf("ddl title: %q", a.modal.DDLTitle)
	}
}

// Ctrl+Q：光标停在编辑器里的表名上，即使左侧树没选中任何对象也要能看 DDL。
func TestCtrlQFromEditorCaret(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	if err := a.openConn(prof); err != nil {
		t.Fatal(err)
	}
	// 激活控制台绑定到该连接（只连库、不选中任何树节点）。
	a.session.Mgr = app.NewConsoleManager(a.store, app.ConsoleFiles{Dir: a.store.ConsolesDir(), Store: a.store})
	rec, err := a.session.Mgr.Create(prof.ID, "t")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate console")
	}
	a.hasSelObj = false
	a.setActiveText("select * from users;")
	a.setSelection(len([]rune("select * from use")), len([]rune("select * from use")))

	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	if word := editorWordAtCaret(a.code); word != "users" {
		t.Fatalf("word at caret: %q", word)
	}
	tt.Key(ui.Ctrl, ui.KeyQ)
	tt.Frame()
	if !a.modal.DDLOpen.Get() {
		t.Fatal("Ctrl+Q 应打开光标处对象的 DDL 弹窗")
	}
	if !strings.Contains(a.modal.DDLTitle, "users") {
		t.Fatalf("ddl title: %q", a.modal.DDLTitle)
	}
	if !strings.Contains(a.modal.DDLText, "CREATE TABLE") {
		t.Fatalf("ddl text: %q", a.modal.DDLText)
	}
}

// Ctrl+Q：光标处的词是视图时，按视图取 DDL，而不是当成表。
func TestCtrlQFromEditorCaretOnView(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	if err := a.openConn(prof); err != nil {
		t.Fatal(err)
	}
	if _, err := a.testSession(t).RunStatement(t.Context(),
		`CREATE VIEW user_view AS SELECT id FROM users`); err != nil {
		t.Fatal(err)
	}
	a.ensureCatalog(prof.ID) // headless：同步把表/视图装进目录
	a.session.Mgr = app.NewConsoleManager(a.store, app.ConsoleFiles{Dir: a.store.ConsolesDir(), Store: a.store})
	rec, err := a.session.Mgr.Create(prof.ID, "t")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate console")
	}
	a.hasSelObj = false
	a.setActiveText("select * from user_view;")
	a.setSelection(len([]rune("select * from user_vi")), len([]rune("select * from user_vi")))

	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyQ)
	tt.Frame()
	if !a.modal.DDLOpen.Get() {
		t.Fatal("Ctrl+Q should open the view DDL panel")
	}
	if !strings.Contains(strings.ToUpper(a.modal.DDLText), "CREATE VIEW") {
		t.Fatalf("view DDL expected, got %q", a.modal.DDLText)
	}
}

// 光标停在词的不同位置都要取到整词；不在词上返回空。
func TestEditorWordAtCaret(t *testing.T) {
	a := newConsoleRoot(t)
	text := "select * from category where id = 1;"
	a.setActiveText(text)
	cases := []struct {
		caret int
		want  string
	}{
		{0, "select"},                // 词首
		{3, "select"},                // 词中
		{6, "select"},                // 词末（空格前）
		{7, ""},                      // 空白处
		{14, "category"},             // 词首
		{17, "category"},             // 词中
		{21, "category"},             // 词末
		{len([]rune(text)) - 1, "1"}, // 数字也算标识符
	}
	for _, c := range cases {
		a.setSelection(c.caret, c.caret)
		if got := editorWordAtCaret(a.code); got != c.want {
			t.Fatalf("caret %d: got %q want %q", c.caret, got, c.want)
		}
	}
}

// 对象树已加载、光标处的词不是表/视图时，Ctrl+Q 不弹「未找到」的弹窗。
func TestCtrlQIgnoresNonTableWord(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	if err := a.openConn(prof); err != nil {
		t.Fatal(err)
	}
	a.tree.setData(map[string]map[engine.ObjectKind][]engine.DBObject{
		objectTreeKey(prof.ID, ""): {
			engine.ObjectTable: {{Kind: engine.ObjectTable, Name: "users"}},
		},
	})
	a.setActiveText("select * from users;")
	a.setSelection(2, 2) // 光标在 select 上

	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyQ)
	tt.Frame()
	if a.modal.DDLOpen.Get() {
		t.Fatalf("光标在关键字上不该弹 DDL：%q", a.modal.DDLTitle)
	}
}

// 左侧数据源列表通顶；标题栏下面是控制台标签行，再下面是数据源/数据库/执行。
func TestLayoutSidebarFullHeightConnRow(t *testing.T) {
	a, _ := topBarTestRoot(t)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	entry, ok := tt.Find(locales.PaletteOpen())
	if !ok {
		t.Fatalf("标题栏没有命令面板入口: %v", tt.Texts())
	}
	tabs, ok := tt.Find(locales.TabToolbarLabel())
	if !ok {
		t.Fatalf("没有控制台标签行: %v", tt.Texts())
	}
	conn, ok := tt.Find("数据源 本地")
	if !ok {
		t.Fatalf("第二行没有数据源名: %v", tt.Texts())
	}
	newConn, ok := tt.Find(locales.SidebarNewConn())
	if !ok {
		t.Fatalf("侧栏缺少新建数据源按钮: %v", tt.Texts())
	}
	if newConn.Y >= TitleBarHeight {
		t.Fatalf("侧栏应通顶，新建按钮 y=%v 低于顶栏高度 %v", newConn.Y, TitleBarHeight)
	}
	if entry.Y+entry.H > TitleBarHeight+1 {
		t.Fatalf("命令面板入口应在标题栏里: entry=%v 顶栏高 %v", entry, TitleBarHeight)
	}
	// 入口不能输入，只是点开的按钮：保持窄条，不占满顶栏。
	if entry.W > 340 {
		t.Fatalf("命令面板入口应保持窄条: entry=%v", entry)
	}
	// 缩窄后占位文案与快捷键仍要完整落在入口里。
	for _, label := range []string{locales.PaletteSearchPlaceholder(), formatChords(a.settings.Chords["commandPalette"])} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("入口里缺内容 %q: %v", label, tt.Texts())
		}
		if r.X < entry.X || r.X+r.W > entry.X+entry.W+0.5 {
			t.Fatalf("入口内容超出宽度 %q: %v entry=%v", label, r, entry)
		}
	}
	if tabs.Y < TitleBarHeight {
		t.Fatalf("控制台标签应在标题栏下面的第二行: tabs=%v", tabs)
	}
	if conn.Y <= tabs.Y {
		t.Fatalf("数据源名应在标签行下面: conn=%v tabs=%v", conn, tabs)
	}
	exec, ok := tt.Find(locales.TopExec())
	if !ok {
		t.Fatalf("缺少执行按钮: %v", tt.Texts())
	}
	ws, ok := tt.Find("默认")
	if !ok {
		t.Fatalf("缺少工作区切换器: %v", tt.Texts())
	}
	if d := exec.Y - conn.Y; d < -8 || d > 8 {
		t.Fatalf("执行按钮应与数据源同一行: exec=%v conn=%v", exec, conn)
	}
	if exec.X <= conn.X {
		t.Fatalf("执行按钮应在数据源控件右侧: exec=%v conn=%v", exec, conn)
	}
	if d := ws.Y - conn.Y; d < -8 || d > 8 {
		t.Fatalf("工作区切换器应与数据源同一行: ws=%v conn=%v", ws, conn)
	}
	if ws.X <= exec.X {
		t.Fatalf("工作区切换器应在执行按钮右侧: ws=%v exec=%v", ws, exec)
	}
	for _, label := range []string{locales.TopFind(), locales.KeyFormat()} {
		tool, ok := tt.Find(label)
		if !ok {
			t.Fatalf("找不到编辑工具 %q: %v", label, tt.Texts())
		}
		if ws.X <= tool.X {
			t.Fatalf("工作区切换器应在编辑工具 %q 右侧: ws=%v tool=%v", label, ws, tool)
		}
	}
}

// 侧栏顶部的图标能隐藏数据源面板，隐藏后顶栏左上角出现「显示」入口。
func TestSidebarToggleHidesAndShowsPanel(t *testing.T) {
	a, _ := topBarTestRoot(t)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if _, ok := tt.Find(locales.SidebarSearchObjects()); !ok {
		t.Fatalf("侧栏搜索框应可见: %v", tt.Texts())
	}
	if err := tt.Click(locales.SidebarHide()); err != nil {
		t.Fatalf("点击隐藏面板: %v", err)
	}
	tt.Frame()
	if !a.sidebarHidden {
		t.Fatal("点击后应隐藏侧栏")
	}
	if _, ok := tt.Find(locales.SidebarSearchObjects()); ok {
		t.Fatalf("隐藏后不该再有侧栏搜索框: %v", tt.Texts())
	}
	if err := tt.Click(locales.SidebarShow()); err != nil {
		t.Fatalf("顶栏应有显示面板按钮: %v", err)
	}
	tt.Frame()
	if a.sidebarHidden {
		t.Fatal("点击显示后应恢复侧栏")
	}
	if _, ok := tt.Find(locales.SidebarSearchObjects()); !ok {
		t.Fatalf("恢复后侧栏搜索框应可见: %v", tt.Texts())
	}
}

// 侧栏工具栏行压缩后，搜索框与控制台标签行垂直对齐（标签字号变化也保持居中）。
func TestSidebarSearchAlignsWithConsoleTabs(t *testing.T) {
	for _, size := range []float64{app.DefaultTabFontSize, 20} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			a, prof := topBarTestRoot(t)
			a.settings.FontPrefs.TabSize = size
			if _, err := a.consoleMgr().Create(prof.ID, "查询二"); err != nil {
				t.Fatal(err)
			}
			tt := newRootTester(t, a, 1400, 800)
			tt.Frame()
			search, ok := tt.Find(locales.SidebarSearchObjects())
			if !ok {
				t.Fatalf("找不到侧栏搜索框: %v", tt.Texts())
			}
			tab, ok := tt.Find("本地 / 查询")
			if !ok {
				t.Fatalf("找不到控制台标签: %v", tt.Texts())
			}
			if d := (search.Y + search.H/2) - (tab.Y + tab.H/2); d < -1.5 || d > 1.5 {
				t.Fatalf("搜索框应与标签行垂直居中: search=%v tab=%v", search, tab)
			}
		})
	}
}

// 查找/格式化在第二行右侧，不悬浮在编辑区上；工作区切换器在这行最右边。
func TestEditorToolsOnConnRow(t *testing.T) {
	a, _ := topBarTestRoot(t)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	editor, ok := tt.Find("编辑器")
	if !ok {
		t.Fatalf("找不到编辑区: %v", tt.Texts())
	}
	conn, ok := tt.Find("数据源 本地")
	if !ok {
		t.Fatalf("找不到数据源名: %v", tt.Texts())
	}
	exec, ok := tt.Find(locales.TopExec())
	if !ok {
		t.Fatalf("缺少执行按钮: %v", tt.Texts())
	}
	ws, ok := tt.Find("默认")
	if !ok {
		t.Fatalf("缺少工作区切换器: %v", tt.Texts())
	}
	for _, label := range []string{locales.TopFind(), locales.KeyFormat()} {
		tool, ok := tt.Find(label)
		if !ok {
			t.Fatalf("找不到编辑工具 %q: %v", label, tt.Texts())
		}
		if d := tool.Y - conn.Y; d < -8 || d > 8 {
			t.Fatalf("%q 应与数据源同一行: tool=%v conn=%v", label, tool, conn)
		}
		if tool.X <= exec.X {
			t.Fatalf("%q 应在执行按钮右侧: tool=%v exec=%v", label, tool, exec)
		}
		if tool.Y+tool.H > editor.Y {
			t.Fatalf("%q 不该压在编辑区上: tool=%v editor=%v", label, tool, editor)
		}
		if tool.X+tool.W > ws.X {
			t.Fatalf("%q 应在工作区切换器左侧: tool=%v ws=%v", label, tool, ws)
		}
	}
}
