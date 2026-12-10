package ui

import (
	"testing"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

func cacheTestProfile(t *testing.T, a *root) app.ConnProfile {
	t.Helper()
	p := app.ConnProfile{Name: "cached", Kind: "sqlite", Path: seedConnFile(t)}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	return a.store.List()[0]
}

func cachePayload(name string, n int) app.MetaCachePayload {
	return app.MetaCachePayload{
		Counts: map[string]map[engine.ObjectKind]int{
			"": {engine.ObjectTable: n},
		},
		Objects: map[string]map[engine.ObjectKind][]engine.DBObject{
			"": {
				engine.ObjectTable: {{Kind: engine.ObjectTable, Name: name}},
			},
		},
	}
}

func TestMetaCacheRendersTreeWithoutSession(t *testing.T) {
	a := newSidebarRoot(t)
	p := cacheTestProfile(t, a)
	if err := a.tree.MetaCache.Save(p, cachePayload("cached_table", 1)); err != nil {
		t.Fatal(err)
	}
	a.tree.setConnExpanded(p.ID, true)
	a.ensureConnTree(p)
	a.tree.setOpen(p.ID+"|"+kindKey(engine.ObjectTable), true)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if !tt.HasText("表 (1)") || !tt.HasText("cached_table") {
		t.Fatalf("cached tree missing: %q", tt.Texts())
	}
	if a.connected(p.ID) {
		t.Fatal("cache must render without opening a session")
	}
}

// 新连接没有磁盘缓存时，后台读缓存结束也必须重绘侧栏，否则会一直停在「加载元数据…」。
func TestMetaCacheMissClearsLoadingRow(t *testing.T) {
	a := newSidebarRoot(t)
	p := cacheTestProfile(t, a)
	a.testSetSession(p.ID, &pagedFakeSession{total: 1})
	var queued []func()
	a.session.BgRun = func(work, done func()) {
		queued = append(queued, func() { work(); done() })
	}
	openTreeConnForTest(t, a, p)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if !tt.HasText(locales.TreeLoadingMeta()) {
		t.Fatalf("metadata loading row missing: %q", tt.Texts())
	}
	if len(queued) == 0 {
		t.Fatal("expected background metadata load")
	}
	queued[0]()
	tt.Frame()
	if tt.HasText(locales.TreeLoadingMeta()) {
		t.Fatalf("metadata loading row must clear on cache miss: %q", tt.Texts())
	}
}

func TestMetaCacheStaleRefreshesCountsAndPage(t *testing.T) {
	a := newSidebarRoot(t)
	p := cacheTestProfile(t, a)
	a.tree.MetaCache = app.NewMetaCacheWithTTL(a.tree.MetaCache.MetaCachePath(p), 0) // 目录不对，下面重设
	// 用独立目录和 0 TTL，保证读到即过期。
	a.tree.MetaCache = app.NewMetaCacheWithTTL(t.TempDir(), 0)
	if err := a.tree.MetaCache.Save(p, cachePayload("cached_old", 1)); err != nil {
		t.Fatal(err)
	}
	sess := &pagedFakeSession{total: 2}
	a.testSetSession(p.ID, sess)
	a.loadMetaCache(p)
	openTreeConnForTest(t, a, p)
	openTreeKindForTest(t, a, p, "", engine.ObjectTable)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if tt.HasText("cached_old") {
		t.Fatalf("stale cached rows must be replaced: %q", tt.Texts())
	}
	if !tt.HasText("表 (2)") || !tt.HasText("table_00000") {
		t.Fatalf("refreshed tree missing: %q", tt.Texts())
	}
	if sess.objectsCall != 0 {
		t.Fatal("stale refresh must not fall back to full Objects")
	}
	got, hit, _ := a.tree.MetaCache.Load(p)
	if !hit || got.Counts[""][engine.ObjectTable] != 2 {
		t.Fatalf("refreshed cache: hit=%v %+v", hit, got.Counts)
	}
	if objs := got.Objects[""][engine.ObjectTable]; len(objs) != 2 {
		t.Fatalf("refreshed cache objects: %+v", objs)
	}
}

func TestReloadKeepsCacheButRemoveClearsIt(t *testing.T) {
	a := newSidebarRoot(t)
	p := cacheTestProfile(t, a)
	if err := a.tree.MetaCache.Save(p, cachePayload("t", 1)); err != nil {
		t.Fatal(err)
	}
	// 顶部「重载对象树」只重建内存视图，不再废弃磁盘缓存。
	a.reloadTree()
	if _, hit, _ := a.tree.MetaCache.Load(p); !hit {
		t.Fatal("reloadTree must keep the disk cache")
	}
	a.removeConn(p.ID)
	if _, hit, _ := a.tree.MetaCache.Load(p); hit {
		t.Fatal("removing a connection must clear its cache")
	}
}

func TestMetaCacheRendersCachedSchemaTree(t *testing.T) {
	a := newSidebarRoot(t)
	p := cacheTestProfile(t, a)
	payload := app.MetaCachePayload{
		Schemas: []string{"db1"},
		Counts: map[string]map[engine.ObjectKind]int{
			"db1": {engine.ObjectTable: 1},
		},
		Objects: map[string]map[engine.ObjectKind][]engine.DBObject{
			"db1": {engine.ObjectTable: {{Kind: engine.ObjectTable, Name: "cached_schema_table", Schema: "db1"}}},
		},
	}
	if err := a.tree.MetaCache.Save(p, payload); err != nil {
		t.Fatal(err)
	}
	a.loadMetaCache(p)
	a.tree.setConnExpanded(p.ID, true)
	a.tree.setOpen(p.ID+"|db1|schema", true)
	a.tree.setOpen(p.ID+"|db1|"+kindKey(engine.ObjectTable), true)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if !tt.HasText("db1") || !tt.HasText("表 (1)") || !tt.HasText("cached_schema_table") {
		t.Fatalf("cached schema tree missing: %q", tt.Texts())
	}
}

func TestMetaCacheSavedAfterMetadataLoad(t *testing.T) {
	a := newSidebarRoot(t)
	p := cacheTestProfile(t, a)
	a.testSetSession(p.ID, &pagedFakeSession{total: 3})
	a.loadGroupsIn(p, "")
	got, hit, _ := a.tree.MetaCache.Load(p)
	if !hit {
		t.Fatal("metadata load must write disk cache")
	}
	if got.Counts[""][engine.ObjectTable] != 3 {
		t.Fatalf("counts not cached: %+v", got.Counts)
	}
	if objs := got.Objects[""][engine.ObjectTable]; len(objs) != 3 {
		t.Fatalf("objects not cached: %+v", objs)
	}
}

func TestMetaCacheFreshHitAvoidsQueries(t *testing.T) {
	a := newSidebarRoot(t)
	p := cacheTestProfile(t, a)
	if err := a.tree.MetaCache.Save(p, cachePayload("cached_table", 1)); err != nil {
		t.Fatal(err)
	}
	sess := &pagedFakeSession{total: 1}
	a.testSetSession(p.ID, sess)
	a.loadMetaCache(p)
	a.tree.setConnExpanded(p.ID, true)
	a.tree.setOpen(p.ID+"|"+kindKey(engine.ObjectTable), true)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if !tt.HasText("cached_table") {
		t.Fatalf("cached tree missing: %q", tt.Texts())
	}
	if sess.countCalls != 0 || sess.pageCalls != 0 || sess.objectsCall != 0 {
		t.Fatalf("fresh cache must not query: counts=%d pages=%d full=%d",
			sess.countCalls, sess.pageCalls, sess.objectsCall)
	}
}

// 已展开表的字段/索引详情要落进元数据缓存，重启后展开零查询。
func TestMetaCachePersistsTableDetails(t *testing.T) {
	a := newSidebarRoot(t)
	p := cacheTestProfile(t, a)
	a.testSetSession(p.ID, tableDetailFakeSession{})
	openTreeConnForTest(t, a, p)
	openTreeKindForTest(t, a, p, "", engine.ObjectTable)
	obj := engine.DBObject{Kind: engine.ObjectTable, Name: "users"}
	if d := a.ensureTableDetail(p, "", obj); d == nil || d.loading {
		t.Fatal("detail should load synchronously in headless mode")
	}
	got, hit, _ := a.tree.MetaCache.Load(p)
	if !hit || len(got.Details) != 1 {
		t.Fatalf("table details not cached: hit=%v details=%+v", hit, got.Details)
	}
	if cols := got.Details[0].Columns; len(cols) != 2 || cols[0].Name != "id" {
		t.Fatalf("cached columns: %+v", cols)
	}

	b := newSidebarRoot(t)
	b.tree.MetaCache = a.tree.MetaCache
	b.loadMetaCache(p)
	key := tableDetailKey(objectTreeKey(p.ID, ""), obj)
	d := b.tree.TableDetails[key]
	if d == nil || d.loading || len(d.cols) != 2 {
		t.Fatalf("cached detail not restored: %+v", d)
	}
}

// 过期缓存里的表详情先用旧内容，展开时后台刷新成服务端当前结果。
func TestMetaCacheStaleRefreshesTableDetails(t *testing.T) {
	a := newSidebarRoot(t)
	p := cacheTestProfile(t, a)
	a.tree.MetaCache = app.NewMetaCacheWithTTL(t.TempDir(), 0)
	payload := cachePayload("users", 1)
	payload.Details = []app.MetaTableDetail{{
		Kind:    engine.ObjectTable,
		Name:    "users",
		Columns: []engine.Column{{Name: "old_col", Type: "text"}},
	}}
	if err := a.tree.MetaCache.Save(p, payload); err != nil {
		t.Fatal(err)
	}
	a.testSetSession(p.ID, tableDetailFakeSession{})
	a.loadMetaCache(p)
	obj := engine.DBObject{Kind: engine.ObjectTable, Name: "users"}
	d := a.ensureTableDetail(p, "", obj)
	if d == nil {
		t.Fatal("stale detail missing")
	}
	if len(d.cols) == 0 || d.cols[0].Name != "id" {
		t.Fatalf("stale detail not refreshed: %+v", d.cols)
	}
	if a.tree.TableDetailStale[tableDetailKey(objectTreeKey(p.ID, ""), obj)] {
		t.Fatal("stale flag must clear after refresh")
	}
}

// 手动刷新元数据：清目录、树与磁盘缓存，但保留当前 schema 选择。
func TestRefreshConnMetaClearsCaches(t *testing.T) {
	a := newSidebarRoot(t)
	p := seedConsoleConn(t, a, "本地")
	a.tree.ConnSchema[p.ID] = "main"
	a.tree.setDataAt(p.ID, map[engine.ObjectKind][]engine.DBObject{
		engine.ObjectTable: {{Kind: engine.ObjectTable, Name: "t"}},
	})
	a.tree.setCountsAt(p.ID, map[engine.ObjectKind]int{engine.ObjectTable: 1})
	key, _ := a.completionScope(p.ID)
	a.session.Catalog.finishColumns(key, "t", []engine.Column{{Name: "id", PrimaryKey: true}}, p.Kind)
	if _, ok := a.session.Catalog.getColumns(key, "t"); !ok {
		t.Fatal("precondition: columns should be cached")
	}

	a.refreshConnMeta(p.ID)

	if _, ok := a.session.Catalog.getColumns(key, "t"); ok {
		t.Fatal("刷新后补全列缓存应失效")
	}
	if len(a.tree.data()) != 0 || len(a.tree.counts()) != 0 {
		t.Fatalf("刷新后对象树缓存应清空: data=%d counts=%d", len(a.tree.data()), len(a.tree.counts()))
	}
	if got := a.tree.ConnSchema[p.ID]; got != "main" {
		t.Fatalf("刷新不应丢掉当前 schema: %q", got)
	}
}
