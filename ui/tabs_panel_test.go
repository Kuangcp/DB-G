package ui

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// setupPanelRoot 准备一个左右布局可用的根：数据源 + n 个控制台，激活第一个。
func setupPanelRoot(t *testing.T, names ...string) (*root, *app.ConsoleManager, []app.ConsoleRecord) {
	t.Helper()
	a := newConsoleRoot(t)
	a.settings.ConsolePrefsPath = filepath.Join(t.TempDir(), "console.json")
	prof := seedConsoleConn(t, a, "本地")
	m := a.consoleMgr()
	var recs []app.ConsoleRecord
	for _, name := range names {
		rec, err := m.Create(prof.ID, name)
		if err != nil {
			t.Fatal(err)
		}
		recs = append(recs, rec)
	}
	if len(recs) > 0 && !a.activateConsole(recs[0].ID) {
		t.Fatal("activate first console")
	}
	return a, m, recs
}

// panelDivider 找到离 want 最近的 splitter：窗口里还有侧栏分隔线。
func panelDivider(tt *testRootTester, want float32) (ui.Rect, bool) {
	var best ui.Rect
	found := false
	for _, n := range tt.AccessAll() {
		if n.Role != ui.RoleSplitter {
			continue
		}
		if !found || absf(n.Bounds.X-want) < absf(best.X-want) {
			best, found = n.Bounds, true
		}
	}
	return best, found
}

func absf(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// 标签设置菜单能把标签换到左侧，并落盘；顶部标签行消失，换成独立面板。
func TestTabSettingsMovesTabsToLeftPanel(t *testing.T) {
	a, _, recs := setupPanelRoot(t, "一", "二")
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if _, ok := tt.Find(locales.TabToolbarLabel()); !ok {
		t.Fatalf("顶部应有标签行: %v", tt.Texts())
	}
	if err := tt.Click(locales.TabSettings()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.ChooseMenuItem(locales.TabPositionLeft()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := a.tabPosition(); got != app.TabPositionLeft {
		t.Fatalf("position = %q", got)
	}
	prefs, warn := app.LoadConsolePrefs(a.settings.ConsolePrefsPath)
	if warn != "" || prefs.TabPosition != app.TabPositionLeft {
		t.Fatalf("位置应落盘: %+v warn=%q", prefs, warn)
	}
	if _, ok := tt.Find(locales.TabToolbarLabel()); ok {
		t.Fatalf("左侧布局不应再渲染顶部标签行: %v", tt.Texts())
	}
	for _, label := range []string{locales.TabPanelSearch(), locales.TabPanelCollapse()} {
		if _, ok := tt.Find(label); !ok {
			t.Fatalf("面板缺少控制图标 %q: %v", label, tt.Texts())
		}
	}
	// 行是纵向排列的，且在内容左侧。
	r1, ok1 := tt.Find("一")
	r2, ok2 := tt.Find("二")
	if !ok1 || !ok2 {
		t.Fatalf("面板里应有控制台行: %v", tt.Texts())
	}
	if r1.X != r2.X || r2.Y <= r1.Y {
		t.Fatalf("面板行应纵向排列: r1=%v r2=%v", r1, r2)
	}
	if ed, ok := tt.Find(locales.TopEditor()); ok && r1.X > ed.X {
		t.Fatalf("左侧面板应在编辑区左边: row=%v editor=%v", r1, ed)
	}
	// 点行激活对应控制台。
	if err := tt.Click("二"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if a.tabs.ActiveConsole != recs[1].ID {
		t.Fatalf("点面板行应激活控制台: %q", a.tabs.ActiveConsole)
	}
}

// 右侧布局：面板落在内容右边。
func TestTabPanelOnRightSide(t *testing.T) {
	a, _, _ := setupPanelRoot(t, "一", "二")
	prefs := a.settings.ConsolePrefs
	prefs.TabPosition = app.TabPositionRight
	a.setConsolePrefs(prefs)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	row, ok := tt.Find("本地 / 一")
	if !ok {
		t.Fatalf("右侧面板缺少控制台行: %v", tt.Texts())
	}
	ed, ok := tt.Find(locales.TopEditor())
	if !ok {
		t.Fatalf("缺少编辑器: %v", tt.Texts())
	}
	if row.X < ed.X {
		t.Fatalf("右侧面板应在编辑区右边: row=%v editor=%v", row, ed)
	}
	// 面板在右边，但面板行与内容区仍按从左到右排。
	txt, ok := tt.Find("一")
	if !ok {
		t.Fatalf("缺少控制台名: %v", tt.Texts())
	}
	if txt.X+txt.W/2 >= row.X+row.W/2 {
		t.Fatalf("右面板行仍应左对齐: text=%v row=%v", txt, row)
	}
	conn, ok := tt.Find("数据源 本地")
	if !ok {
		t.Fatalf("缺少数据源开关: %v", tt.Texts())
	}
	if conn.X+conn.W/2 > row.X-200 {
		t.Fatalf("内容区被镜像成从右到左了: conn=%v panel=%v", conn, row)
	}
	// 分隔线跟着鼠标：往左拖，面板变宽、左边界左移。
	beforeW, beforeX, beforeRowW := a.settings.ConsolePrefs.TabPanelWidth, row.X, row.W
	edBefore, ok := tt.Find(locales.TopEditor())
	if !ok {
		t.Fatalf("缺少编辑器: %v", tt.Texts())
	}
	div, ok := panelDivider(tt, row.X)
	if !ok {
		t.Fatalf("no divider: %v", tt.Texts())
	}
	divX, divY := div.X+div.W/2, div.Y+div.H/2
	tt.Press(divX, divY)
	tt.Frame()
	for k := 1; k <= 4; k++ {
		tt.Move(divX-float32(10*k), divY)
		tt.Frame()
	}
	tt.Release(divX-40, divY)
	tt.Frame()
	row2, _ := tt.Find("本地 / 一")
	if a.settings.ConsolePrefs.TabPanelWidth <= beforeW {
		t.Fatalf("鼠标左移应加宽右面板: %v -> %v", beforeW, a.settings.ConsolePrefs.TabPanelWidth)
	}
	if row2.X >= beforeX {
		t.Fatalf("分隔线应跟着鼠标左移: panelX %v -> %v", beforeX, row2.X)
	}
	if row2.W <= beforeRowW {
		t.Fatalf("右面板内容宽度应随拖动变宽: %v -> %v", beforeRowW, row2.W)
	}
	if absf((row2.X+row2.W)-(row.X+row.W)) > 2 {
		t.Fatalf("右面板拖宽后右边缘应贴住窗口右侧，不能留空白: before right=%v after right=%v", row.X+row.W, row2.X+row2.W)
	}
	edAfter, ok := tt.Find(locales.TopEditor())
	if !ok || edAfter.W >= edBefore.W {
		t.Fatalf("编辑区宽度应随拖动变窄: %v -> %v", edBefore.W, edAfter.W)
	}
}

// 折叠后面板窄成图标条：只剩展开按钮与数据源类型图标，行变窄、仍带完整名称。
func TestTabPanelCollapsedShowsIconsOnly(t *testing.T) {
	a, _, _ := setupPanelRoot(t, "一", "二")
	prefs := a.settings.ConsolePrefs
	prefs.TabPosition = app.TabPositionLeft
	prefs.TabPanelCollapsed = true
	a.setConsolePrefs(prefs)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if _, ok := tt.Find(locales.TabPanelSearch()); ok {
		t.Fatalf("折叠后不该有搜索按钮: %v", tt.Texts())
	}
	if _, ok := tt.Find(locales.TabPanelExpand()); !ok {
		t.Fatalf("折叠后应有展开按钮: %v", tt.Texts())
	}
	// 折叠行只有图标；完整名称留在按钮 Label/Tooltip 上。
	row, ok := tt.Find("本地 / 一")
	if !ok {
		t.Fatalf("折叠行应保留完整名称标签: %v", tt.Texts())
	}
	if row.W > tabPanelCollapsedWidth {
		t.Fatalf("折叠行应很窄: %v", row)
	}
	// 展开按钮能点回来。
	if err := tt.Click(locales.TabPanelExpand()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.tabPanelCollapsed() {
		t.Fatal("点击展开后面板应展开")
	}
	if prefs, _ := app.LoadConsolePrefs(a.settings.ConsolePrefsPath); prefs.TabPanelCollapsed {
		t.Fatal("折叠状态应落盘")
	}
}

// 面板搜索按标签文字过滤。
func TestTabPanelSearchFiltersRows(t *testing.T) {
	a, _, _ := setupPanelRoot(t, "甲", "乙")
	prefs := a.settings.ConsolePrefs
	prefs.TabPosition = app.TabPositionLeft
	a.setConsolePrefs(prefs)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if err := tt.Click(locales.TabPanelSearch()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	a.tabs.PanelFilter.Set("乙")
	tt.Frame()
	if _, ok := tt.Find("本地 / 甲"); ok {
		t.Fatalf("过滤后不该显示不匹配的行: %v", tt.Texts())
	}
	if _, ok := tt.Find("本地 / 乙"); !ok {
		t.Fatalf("过滤后应保留匹配的行: %v", tt.Texts())
	}
}

// 竖向面板里 Ctrl 拖动同样能调整控制台顺序。
func TestTabPanelDragReordersWorkspace(t *testing.T) {
	a, m, recs := setupPanelRoot(t, "一", "二", "三")
	prefs := a.settings.ConsolePrefs
	prefs.TabPosition = app.TabPositionLeft
	a.setConsolePrefs(prefs)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	r1, ok1 := tt.Find("一")
	r3, ok3 := tt.Find("三")
	if !ok1 || !ok3 {
		t.Fatalf("面板行缺失: %v", tt.Texts())
	}
	dragTabCtrlVertical(tt, r1, r3)
	ws := mustWorkspace(t, m)
	want := []string{recs[1].ID, recs[2].ID, recs[0].ID}
	if len(ws.Members) != len(want) {
		t.Fatalf("members = %v want %v", ws.Members, want)
	}
	for i := range want {
		if ws.Members[i] != want[i] {
			t.Fatalf("after drag: %v want %v", ws.Members, want)
		}
	}
}

// 面板行文字左对齐（ButtonBase 默认居中），并且分隔线可拖动、宽度会落盘。
func TestTabPanelRowLeftAlignedAndResizable(t *testing.T) {
	a, _, _ := setupPanelRoot(t, "一", "二")
	prefs := a.settings.ConsolePrefs
	prefs.TabPosition = app.TabPositionLeft
	a.setConsolePrefs(prefs)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	row, ok := tt.Find("本地 / 一")
	if !ok {
		t.Fatalf("缺少控制台行: %v", tt.Texts())
	}
	txt, ok := tt.Find("一")
	if !ok {
		t.Fatalf("缺少控制台名: %v", tt.Texts())
	}
	if txt.X+txt.W/2 >= row.X+row.W/2 {
		t.Fatalf("控制台名应在行左半边（居中会被推到中间/右侧）: text=%v row=%v", txt, row)
	}
	// 按住面板与内容之间的分隔线向右拖，面板与面板行一起变宽、编辑区变窄。
	before := a.settings.ConsolePrefs.TabPanelWidth
	beforeRowW := row.W
	edBefore, ok := tt.Find(locales.TopEditor())
	if !ok {
		t.Fatalf("缺少编辑器: %v", tt.Texts())
	}
	div, ok := panelDivider(tt, row.X+row.W)
	if !ok {
		t.Fatalf("no divider: %v", tt.Texts())
	}
	divX := div.X + div.W/2
	divY := div.Y + div.H/2
	tt.Press(divX, divY)
	tt.Frame()
	for k := 1; k <= 4; k++ {
		tt.Move(divX+float32(10*k), divY)
		tt.Frame()
	}
	tt.Release(divX+40, divY)
	tt.Frame()
	if got := a.settings.ConsolePrefs.TabPanelWidth; got <= before {
		t.Fatalf("拖动分隔线应加宽面板: %v -> %v", before, got)
	}
	row2, _ := tt.Find("本地 / 一")
	if row2.W <= beforeRowW {
		t.Fatalf("左侧面板内容宽度应随拖动变宽: %v -> %v", beforeRowW, row2.W)
	}
	edAfter, ok := tt.Find(locales.TopEditor())
	if !ok || edAfter.W >= edBefore.W {
		t.Fatalf("编辑区宽度应随拖动变窄: %v -> %v", edBefore.W, edAfter.W)
	}
	// 停手后延迟落盘。
	tt.Advance(tabPanelWidthSaveDelay + 100*time.Millisecond)
	tt.Advance(tabPanelWidthSaveDelay + 100*time.Millisecond)
	prefs, warn := app.LoadConsolePrefs(a.settings.ConsolePrefsPath)
	if warn != "" || prefs.TabPanelWidth != a.settings.ConsolePrefs.TabPanelWidth {
		t.Fatalf("分隔线位置应落盘: %v want %v warn=%q", prefs.TabPanelWidth, a.settings.ConsolePrefs.TabPanelWidth, warn)
	}
}

// dragTabCtrlVertical 按住 Ctrl 把一行拖到另一行的下半部分（插到后面）。
func dragTabCtrlVertical(tt *testRootTester, from, to ui.Rect) {
	tt.HoldModifiers(ui.Ctrl)
	tt.Frame()
	sx, sy := from.X+from.W/2, from.Y+from.H/2
	tx, ty := to.X+to.W/2, to.Y+to.H-2
	tt.Press(sx, sy)
	tt.HoldModifiers(ui.Ctrl)
	tt.Frame()
	for k := 1; k <= 4; k++ {
		f := float32(k) / 4
		tt.Move(sx+(tx-sx)*f, sy+(ty-sy)*f)
	}
	tt.Release(tx, ty)
	tt.Frame()
	tt.HoldModifiers(0)
	tt.Frame()
}
