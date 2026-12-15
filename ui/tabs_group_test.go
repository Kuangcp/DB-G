package ui

import (
	"path/filepath"
	"strings"
	"testing"

	"db-g/app"
	"db-g/locales"
)

// seedKindConn 在测试 root 里加一个指定类型的数据源。
func seedKindConn(t *testing.T, a *root, name, kind string) app.ConnProfile {
	t.Helper()
	p := app.ConnProfile{Name: name, Kind: kind}
	switch kind {
	case "sqlite":
		p.Path = seedConnFile(t)
	case "postgres":
		p.Host, p.Port = "127.0.0.1", 5432
	}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	list := a.store.List()
	return list[len(list)-1]
}

// twoKindTabs 准备 A（sqlite）两个控制台、B（postgres）一个，工作区顺序 A1、B1、A2。
func twoKindTabs(t *testing.T) (*root, []app.ConsoleRecord) {
	t.Helper()
	a := newConsoleRoot(t)
	a.settings.ConsolePrefsPath = filepath.Join(t.TempDir(), "console.json")
	pa := seedKindConn(t, a, "A", "sqlite")
	pb := seedKindConn(t, a, "B", "postgres")
	m := a.consoleMgr()
	var recs []app.ConsoleRecord
	for _, spec := range []struct{ conn, name string }{
		{pa.ID, "A1"}, {pb.ID, "B1"}, {pa.ID, "A2"},
	} {
		rec, err := m.Create(spec.conn, spec.name)
		if err != nil {
			t.Fatal(err)
		}
		recs = append(recs, rec)
	}
	return a, recs
}

// 分组纯逻辑：按类型把同类型标签聚在一起，组顺序取首次出现顺序。
func TestGroupTabItemsByKindAndConnection(t *testing.T) {
	a, recs := twoKindTabs(t)

	a.settings.ConsolePrefs.TabGroup = app.TabGroupKind
	groups := a.groupTabItems(a.collectTabItems())
	if len(groups) != 2 {
		t.Fatalf("kind groups = %d, want 2", len(groups))
	}
	if groups[0].Label != "SQLite" || groups[1].Label != "PostgreSQL" {
		t.Fatalf("kind group labels = %q, %q", groups[0].Label, groups[1].Label)
	}
	var got []string
	for _, g := range groups {
		for _, it := range g.Items {
			got = append(got, it.ID)
		}
	}
	want := []string{recs[0].ID, recs[2].ID, recs[1].ID}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("kind order = %v, want %v", got, want)
	}
	if !groups[0].Items[0].GroupStart || groups[0].Items[1].GroupStart {
		t.Fatal("只有组内第一个标签应标记 GroupStart")
	}
	if groups[0].Items[0].GroupKey == groups[1].Items[0].GroupKey {
		t.Fatal("不同类型应有不同分组键")
	}

	a.settings.ConsolePrefs.TabGroup = app.TabGroupConnection
	groups = a.groupTabItems(a.collectTabItems())
	if len(groups) != 2 || groups[0].Label != "A" || groups[1].Label != "B" {
		t.Fatalf("connection groups = %+v", groups)
	}
	if got := []string{groups[0].Items[0].ID, groups[0].Items[1].ID, groups[1].Items[0].ID}; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("connection order = %v, want %v", got, want)
	}
}

// 不分组时保持原顺序且没有组标题（删除分组头渲染的回归）。
func TestGroupTabItemsNoneKeepsOrder(t *testing.T) {
	a, recs := twoKindTabs(t)
	a.settings.ConsolePrefs.TabGroup = app.TabGroupNone
	groups := a.groupTabItems(a.collectTabItems())
	if len(groups) != 1 || groups[0].Label != "" {
		t.Fatalf("none groups = %+v", groups)
	}
	items := a.tabStripRows()
	if len(items) != len(recs) {
		t.Fatalf("rows = %d, want %d (no headers): %+v", len(items), len(recs), items)
	}
	for i, it := range items {
		if it.Kind == tabGroupHeader {
			t.Fatalf("不分组不应出现组头: %+v", it)
		}
		if it.ID != recs[i].ID {
			t.Fatalf("row %d = %q, want %q", i, it.ID, recs[i].ID)
		}
	}
}

// 设置菜单分两段：位置与分组；选分组后落盘并在标签条渲染组头。
func TestTabSettingsMenuGroupsAndPersists(t *testing.T) {
	a, _ := twoKindTabs(t)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if err := tt.Click(locales.TabSettings()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	menu := strings.Join(tt.Menu(), "|")
	for _, want := range []string{
		locales.TabMenuPositionSection(), locales.TabPositionTop(),
		locales.TabMenuGroupSection(), locales.TabGroupNone(),
		locales.TabGroupConnection(), locales.TabGroupKind(),
	} {
		if !strings.Contains(menu, want) {
			t.Fatalf("menu missing %q: %s", want, menu)
		}
	}
	if err := tt.ChooseMenuItem(locales.TabGroupKind()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := a.tabGroupMode(); got != app.TabGroupKind {
		t.Fatalf("group mode = %q", got)
	}
	prefs, warn := app.LoadConsolePrefs(a.settings.ConsolePrefsPath)
	if warn != "" || prefs.TabGroup != app.TabGroupKind {
		t.Fatalf("分组方式应落盘: %+v warn=%q", prefs, warn)
	}
	for _, label := range []string{"SQLite", "PostgreSQL"} {
		if !tt.HasText(label) {
			t.Fatalf("标签条缺少组头 %q: %v", label, tt.Texts())
		}
	}
}

// 上方标签条分组后仍能点击切换控制台（组头不能挡住标签命中区）。
func TestTabStripGroupedClickSwitches(t *testing.T) {
	a, recs := twoKindTabs(t)
	if _, err := a.consoleMgr().Create(recs[1].ConnectionID, "B2"); err != nil {
		t.Fatal(err)
	}
	a.settings.ConsolePrefs.TabGroup = app.TabGroupKind
	if !a.activateConsole(recs[0].ID) {
		t.Fatal("activate A1")
	}
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if err := tt.Click("B1"); err != nil {
		t.Fatalf("点击分组里的标签失败: %v (%v)", err, tt.Texts())
	}
	tt.Frame()
	tt.Frame()
	if a.tabs.ActiveConsole != recs[1].ID {
		t.Fatalf("点击后应切到 B1: %q", a.tabs.ActiveConsole)
	}
}

// 左侧面板分组：每组一条标题，搜索后空组不出现。
func TestTabPanelGroupHeadersAndFilter(t *testing.T) {
	a, _ := twoKindTabs(t)
	a.settings.ConsolePrefs.TabPosition = app.TabPositionLeft
	a.settings.ConsolePrefs.TabGroup = app.TabGroupKind
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	sqlite, ok := tt.Find("SQLite")
	if !ok {
		t.Fatalf("缺少 SQLite 组头: %v", tt.Texts())
	}
	pg, ok := tt.Find("PostgreSQL")
	if !ok {
		t.Fatalf("缺少 PostgreSQL 组头: %v", tt.Texts())
	}
	if sqlite.Y >= pg.Y {
		t.Fatalf("组头顺序错误: sqlite=%v pg=%v", sqlite, pg)
	}
	a.tabs.PanelFilter.Set("A2")
	tt.Frame()
	if _, ok := tt.Find("SQLite"); !ok {
		t.Fatalf("同组仍有命中时组头应保留: %v", tt.Texts())
	}
	if _, ok := tt.Find("PostgreSQL"); ok {
		t.Fatalf("无命中的组不该画组头: %v", tt.Texts())
	}
	if _, ok := tt.Find("A2"); !ok {
		t.Fatalf("命中的标签应保留: %v", tt.Texts())
	}
}

// 左侧面板的分组标题可点击折叠/展开，并落盘；搜索时忽略折叠。
func TestTabPanelGroupCollapsesAndPersists(t *testing.T) {
	a, recs := twoKindTabs(t)
	if _, err := a.consoleMgr().Create(recs[1].ConnectionID, "B2"); err != nil {
		t.Fatal(err)
	}
	a.settings.ConsolePrefs.TabPosition = app.TabPositionLeft
	a.settings.ConsolePrefs.TabGroup = app.TabGroupKind
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if err := tt.Click("SQLite"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.Find("A / A1"); ok {
		t.Fatalf("折叠后组内标签应隐藏: %v", tt.Texts())
	}
	if _, ok := tt.Find("B / B1"); !ok {
		t.Fatalf("其他组不受影响: %v", tt.Texts())
	}
	prefs, warn := app.LoadConsolePrefs(a.settings.ConsolePrefsPath)
	if warn != "" || len(prefs.TabCollapsedGroups) != 1 || prefs.TabCollapsedGroups[0] != "kind:sqlite" {
		t.Fatalf("折叠状态应落盘: %+v warn=%q", prefs, warn)
	}
	// 搜索时命中的标签必须露出来，即使所在组已折叠。
	a.tabs.PanelFilter.Set("A1")
	tt.Frame()
	if _, ok := tt.Find("A / A1"); !ok {
		t.Fatalf("搜索应忽略折叠: %v", tt.Texts())
	}
	a.tabs.PanelFilter.Set("")
	tt.Frame()
	if err := tt.Click("SQLite"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.Find("A / A1"); !ok {
		t.Fatalf("再次点击应展开分组: %v", tt.Texts())
	}
	prefs, _ = app.LoadConsolePrefs(a.settings.ConsolePrefsPath)
	if len(prefs.TabCollapsedGroups) != 0 {
		t.Fatalf("展开后应移除折叠状态: %+v", prefs.TabCollapsedGroups)
	}
}

// 分组开启时跨组拖拽不改变工作区顺序。
func TestTabPanelDragRejectsCrossGroup(t *testing.T) {
	a, recs := twoKindTabs(t)
	if _, err := a.consoleMgr().Create(recs[1].ConnectionID, "B2"); err != nil {
		t.Fatal(err)
	}
	a.settings.ConsolePrefs.TabPosition = app.TabPositionLeft
	a.settings.ConsolePrefs.TabGroup = app.TabGroupConnection
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	from, okFrom := tt.Find("A / A1")
	to, okTo := tt.Find("B / B1")
	if !okFrom || !okTo {
		t.Fatalf("缺少面板行: %v", tt.Texts())
	}
	dragTabCtrlVertical(tt, from, to)
	m := a.consoleMgr()
	ws := mustWorkspace(t, m)
	want := []string{recs[0].ID, recs[1].ID, recs[2].ID}
	for i := range want {
		if ws.Members[i] != want[i] {
			t.Fatalf("跨组拖拽不应改变顺序: %v", ws.Members)
		}
	}
}
