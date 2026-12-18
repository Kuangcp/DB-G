package ui

import (
	"testing"

	"db-g/app"
	"db-g/engine"
)

// 视图构建只读模型：没收到展开事件时不能偷偷发查询。
func TestTreeRenderDoesNotLoadWithoutOpenEvent(t *testing.T) {
	a := newSidebarRoot(t)
	p := app.ConnProfile{Name: "big", Kind: "sqlite", Path: seedConnFile(t)}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	stored := a.store.List()[0]
	sess := &pagedFakeSession{total: 10}
	a.testSetSession(stored.ID, sess)

	// 只改状态、不经过展开事件：渲染必须保持零查询。
	a.tree.setConnExpanded(stored.ID, true)
	a.tree.setOpen(objectGroupKey(objectTreeKey(stored.ID, ""), engine.ObjectTable), true)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if sess.countCalls != 0 || sess.pageCalls != 0 || sess.objectsCall != 0 {
		t.Fatalf("render must not load: counts=%d pages=%d full=%d", sess.countCalls, sess.pageCalls, sess.objectsCall)
	}

	// 用户展开连接/分组走事件入口，才真正加载。
	openTreeConnForTest(t, a, stored)
	openTreeKindForTest(t, a, stored, "", engine.ObjectTable)
	if sess.countCalls != 1 || sess.pageCalls != 1 {
		t.Fatalf("open handlers must load: counts=%d pages=%d", sess.countCalls, sess.pageCalls)
	}
	tt.Frame()
	if !tt.HasText("table_00000") {
		t.Fatalf("loaded rows missing: %q", tt.Texts())
	}
}

// 顶部重载只重建视图：已展开的连接/分组直接用磁盘缓存铺回去，不再发查询。
func TestTreeReloadReloadsExpandedNodes(t *testing.T) {
	a := newSidebarRoot(t)
	p := app.ConnProfile{Name: "big", Kind: "sqlite", Path: seedConnFile(t)}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	stored := a.store.List()[0]
	sess := &pagedFakeSession{total: 10}
	a.testSetSession(stored.ID, sess)
	openTreeConnForTest(t, a, stored)
	openTreeKindForTest(t, a, stored, "", engine.ObjectTable)
	if got := len(a.tree.data()[stored.ID][engine.ObjectTable]); got == 0 {
		t.Fatal("setup: objects not loaded")
	}

	a.reloadTree()
	if got := len(a.tree.data()[stored.ID][engine.ObjectTable]); got != 10 {
		t.Fatalf("reload must refill expanded group: got %d, want 10", got)
	}
	if sess.pageCalls != 1 {
		t.Fatalf("reload must reuse the disk cache, page calls=%d", sess.pageCalls)
	}
}
