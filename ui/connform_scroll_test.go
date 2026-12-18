package ui

import (
	"testing"

	"db-g/app"
	"db-g/locales"
)

// 侧栏「新建连接」按钮左侧展示应用图标跟它同一行。
func TestSidebarShowsAppIconBeforeNewConn(t *testing.T) {
	a := newSidebarRoot(t)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	icon, ok := tt.Find(app.DisplayName)
	if !ok {
		t.Fatalf("app icon missing: %v", tt.Texts())
	}
	newConn, ok := tt.Find(locales.SidebarNewConn())
	if !ok {
		t.Fatalf("new connection button missing: %v", tt.Texts())
	}
	if icon.X >= newConn.X {
		t.Fatalf("app icon should sit left of new connection: icon=%v new=%v", icon, newConn)
	}
	if icon.X+icon.W > newConn.X {
		t.Fatalf("app icon overlaps new connection: icon=%v new=%v", icon, newConn)
	}
	iconMid := icon.Y + icon.H/2
	newMid := newConn.Y + newConn.H/2
	if diff := iconMid - newMid; diff < -2 || diff > 2 {
		t.Fatalf("app icon and new connection should share a row: icon=%v new=%v", icon, newConn)
	}
}

// 窗口较矮时数据源列表与右侧表单各自滚动，底栏按钮始终留在弹窗内。
func TestConnFormPanesScrollWhenContentOverflows(t *testing.T) {
	a := newSidebarRoot(t)
	tt := newRootTester(t, a, 900, 420)
	tt.Frame()
	if err := tt.Click(locales.SidebarNewConn()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	save, ok := tt.Find(locales.CommonSave())
	if !ok {
		t.Fatalf("save button missing: %v", tt.Texts())
	}
	if save.Y < 0 || save.Y+save.H > 420 {
		t.Fatalf("save button pushed out of window: %v", save)
	}

	if _, ok := tt.Find("SQLite"); !ok {
		t.Fatalf("first datasource row missing: %v", tt.Texts())
	}
	lastKindBefore, ok := tt.Find("Redis")
	if !ok {
		t.Fatalf("last datasource row missing: %v", tt.Texts())
	}
	tt.Scroll(100, 200, 0, 160)
	tt.Frame()
	lastKindAfter, ok := tt.Find("Redis")
	if !ok {
		t.Fatalf("last datasource row missing after scroll: %v", tt.Texts())
	}
	if lastKindAfter.Y >= lastKindBefore.Y {
		t.Fatalf("left datasource list did not scroll: before=%v after=%v", lastKindBefore, lastKindAfter)
	}

	if err := tt.Click("PostgreSQL"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tipBefore, ok := tt.Find(locales.ConnFormAIMaskColumnsTip())
	if !ok {
		t.Fatalf("last form hint missing: %v", tt.Texts())
	}
	tt.Scroll(820, 200, 0, 240)
	tt.Frame()
	tipAfter, ok := tt.Find(locales.ConnFormAIMaskColumnsTip())
	if !ok {
		t.Fatalf("last form hint missing after scroll: %v", tt.Texts())
	}
	if tipAfter.Y >= tipBefore.Y {
		t.Fatalf("right form did not scroll: before=%v after=%v", tipBefore, tipAfter)
	}
	if tipAfter.Y < 0 || tipAfter.Y+tipAfter.H > 420 {
		t.Fatalf("last form hint should be reachable inside window after scrolling: %v", tipAfter)
	}

	saveAfter, ok := tt.Find(locales.CommonSave())
	if !ok {
		t.Fatalf("save button missing after scroll: %v", tt.Texts())
	}
	if saveAfter.Y < 0 || saveAfter.Y+saveAfter.H > 420 {
		t.Fatalf("save button pushed out of window after scroll: %v", saveAfter)
	}
}
