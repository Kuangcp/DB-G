package ui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

// pagedFakeSession 模拟有几万张表的大库：只实现计数 + 分页，全量 Objects 会报错，
// 用来确认树不会走全量加载。
type pagedFakeSession struct {
	total       int
	pageCalls   int
	countCalls  int
	objectsCall int
}

func (f *pagedFakeSession) Open(context.Context) error { return nil }
func (f *pagedFakeSession) Close() error               { return nil }
func (f *pagedFakeSession) Cancel() bool               { return false }
func (f *pagedFakeSession) Caps() engine.Capabilities  { return engine.CapObjects }
func (f *pagedFakeSession) RunStatement(context.Context, string) (*engine.QueryResult, error) {
	return &engine.QueryResult{}, nil
}
func (f *pagedFakeSession) ObjectsIn(context.Context, string, engine.ObjectKind) ([]engine.DBObject, error) {
	f.objectsCall++
	return nil, fmt.Errorf("full Objects must not be called")
}
func (f *pagedFakeSession) ObjectCounts(context.Context, string) (map[engine.ObjectKind]int, error) {
	f.countCalls++
	return map[engine.ObjectKind]int{engine.ObjectTable: f.total, engine.ObjectView: 0, engine.ObjectIndex: 0}, nil
}
func (f *pagedFakeSession) ObjectsPage(_ context.Context, _ string, kind engine.ObjectKind, offset, limit int) ([]engine.DBObject, error) {
	f.pageCalls++
	if kind != engine.ObjectTable {
		return nil, nil
	}
	if offset >= f.total {
		return nil, nil
	}
	end := offset + limit
	if limit <= 0 || end > f.total {
		end = f.total
	}
	out := make([]engine.DBObject, 0, end-offset)
	for i := offset; i < end; i++ {
		out = append(out, engine.DBObject{Kind: kind, Name: fmt.Sprintf("table_%05d", i)})
	}
	return out, nil
}

func TestObjectTreeLargeSchemaUsesCountsAndPages(t *testing.T) {
	a := newSidebarRoot(t)
	p := app.ConnProfile{Name: "big", Kind: "sqlite", Path: seedConnFile(t)}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	stored := a.store.List()[0]
	sess := &pagedFakeSession{total: 60000}
	a.testSetSession(stored.ID, sess)
	openTreeConnForTest(t, a, stored)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if sess.countCalls != 1 || sess.objectsCall != 0 || sess.pageCalls != 0 {
		t.Fatalf("connect must load counts only: counts=%d pages=%d full=%d", sess.countCalls, sess.pageCalls, sess.objectsCall)
	}
	if !tt.HasText("表 (60000)") {
		t.Fatalf("count label missing: %q", tt.Texts())
	}
	if len(a.tree.data()[stored.ID][engine.ObjectTable]) != 0 {
		t.Fatal("objects must load only when the group opens")
	}

	// 展开表分组：只拉第一页。
	openTreeKindForTest(t, a, stored, "", engine.ObjectTable)
	a.tabsChanged()
	tt.Frame()
	objs := a.tree.data()[stored.ID][engine.ObjectTable]
	if len(objs) != objectFirstPage {
		t.Fatalf("first page = %d, want %d", len(objs), objectFirstPage)
	}
	if !tt.HasText("table_00000") {
		t.Fatalf("first page row missing: %q", tt.Texts())
	}
	if tt.HasText("table_01000") {
		t.Fatalf("second page must not load yet: %q", tt.Texts())
	}
	label := fmt.Sprintf("继续加载（已 %d / 共 60000）", objectFirstPage)
	if _, ok := tt.Find(label); !ok {
		t.Fatalf("load-more row missing: %q", tt.Texts())
	}
	// 行在树底部、窗口外，直接走同一入口验证追加（点击路径由 Tester 的命中检查限制）。
	a.loadObjectPage(stored, "", engine.ObjectTable, false, true)
	tt.Frame()
	if got := len(a.tree.data()[stored.ID][engine.ObjectTable]); got != objectFirstPage+objectManualPage {
		t.Fatalf("second page = %d, want %d", got, objectFirstPage+objectManualPage)
	}
	if sess.objectsCall != 0 {
		t.Fatal("large schema must never call full Objects")
	}
}

// flakyPagedSession 让前 failures 次分页请求超时，用来验证自动重试与手动重试。
type flakyPagedSession struct {
	*pagedFakeSession
	failures int
}

func (f *flakyPagedSession) ObjectsPage(ctx context.Context, schema string, kind engine.ObjectKind, offset, limit int) ([]engine.DBObject, error) {
	if f.failures > 0 {
		f.failures--
		return nil, context.DeadlineExceeded
	}
	return f.pagedFakeSession.ObjectsPage(ctx, schema, kind, offset, limit)
}

// 滚到已加载尾部时自动续拉，但停在 objectAutoLoadCap；「继续加载」再按 1000 追加。
func TestObjectTreeAutoLoadsToCap(t *testing.T) {
	a := newSidebarRoot(t)
	p := app.ConnProfile{Name: "big", Kind: "sqlite", Path: seedConnFile(t)}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	stored := a.store.List()[0]
	sess := &pagedFakeSession{total: 60000}
	a.testSetSession(stored.ID, sess)
	openTreeConnForTest(t, a, stored)
	openTreeKindForTest(t, a, stored, "", engine.ObjectTable)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if got := len(a.tree.data()[stored.ID][engine.ObjectTable]); got != objectFirstPage {
		t.Fatalf("first page = %d, want %d", got, objectFirstPage)
	}
	groupKey := objectGroupKey(stored.ID, engine.ObjectTable)
	// 每滚到底一次再取一块；页面变大后滚动范围也随之变大。
	for i := 0; i < 12 && !a.tree.GroupDone[groupKey]; i++ {
		tt.Scroll(140, 500, 0, 30_000)
		tt.Frame()
	}
	if got := len(a.tree.data()[stored.ID][engine.ObjectTable]); got != objectAutoLoadCap {
		t.Fatalf("auto loaded = %d, want cap %d", got, objectAutoLoadCap)
	}
	if !a.tree.GroupDone[groupKey] {
		t.Fatal("auto load must stop at the cap")
	}
	a.loadObjectPage(stored, "", engine.ObjectTable, false, true)
	if got := len(a.tree.data()[stored.ID][engine.ObjectTable]); got != objectAutoLoadCap+objectManualPage {
		t.Fatalf("manual page = %d, want %d", got, objectAutoLoadCap+objectManualPage)
	}
}

// 分页失败不能清空已加载行；错误行带重试图标，点一下从原 offset 恢复。
func TestObjectTreeErrorKeepsRowsAndRetries(t *testing.T) {
	a := newSidebarRoot(t)
	p := app.ConnProfile{Name: "flaky", Kind: "sqlite", Path: seedConnFile(t)}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	stored := a.store.List()[0]
	base := objectTreeKey(stored.ID, "")
	a.tree.setDataAt(base, map[engine.ObjectKind][]engine.DBObject{
		engine.ObjectTable: {{Kind: engine.ObjectTable, Name: "cached_row"}},
	})
	sess := &flakyPagedSession{pagedFakeSession: &pagedFakeSession{total: 600}, failures: 2}
	a.testSetSession(stored.ID, sess)
	openTreeConnForTest(t, a, stored)
	openTreeKindForTest(t, a, stored, "", engine.ObjectTable)
	groupKey := objectGroupKey(base, engine.ObjectTable)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if a.tree.Err[groupKey] == "" {
		t.Fatal("page failure must be recorded for the group")
	}
	if !tt.HasText("cached_row") {
		t.Fatalf("loaded rows must survive an error: %q", tt.Texts())
	}
	if !tt.HasText(locales.TreeRetry()) {
		t.Fatalf("retry icon missing: %q", tt.Texts())
	}
	if err := tt.Click(locales.TreeRetry()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.tree.Err[groupKey] != "" {
		t.Fatalf("retry must clear the error: %q", a.tree.Err[groupKey])
	}
	if got := len(a.tree.data()[base][engine.ObjectTable]); got != 1+objectPageSize {
		t.Fatalf("retry loaded = %d, want %d", got, 1+objectPageSize)
	}
}

// 计数失败不阻塞分组正文；重试成功后标题恢复数量。
func TestObjectTreeCountsErrorRetries(t *testing.T) {
	a := newSidebarRoot(t)
	p := app.ConnProfile{Name: "counts", Kind: "sqlite", Path: seedConnFile(t)}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	stored := a.store.List()[0]
	sess := &flakyCountSession{pagedFakeSession: &pagedFakeSession{total: 3}, failures: 2}
	a.testSetSession(stored.ID, sess)
	openTreeConnForTest(t, a, stored)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if !tt.HasText(locales.TreeRetry()) {
		t.Fatalf("counts retry row missing: %q", tt.Texts())
	}
	if err := tt.Click(locales.TreeRetry()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("表 (3)") {
		t.Fatalf("counts not recovered: %q", tt.Texts())
	}
}

type flakyCountSession struct {
	*pagedFakeSession
	failures int
}

func (f *flakyCountSession) ObjectCounts(ctx context.Context, schema string) (map[engine.ObjectKind]int, error) {
	if f.failures > 0 {
		f.failures--
		return nil, context.DeadlineExceeded
	}
	return f.pagedFakeSession.ObjectCounts(ctx, schema)
}

func TestObjectsOfCapsCatalog(t *testing.T) {
	sess := &pagedFakeSession{total: 60000}
	tables, views, err := objectsOf(sess)
	if err != nil {
		t.Fatal(err)
	}
	if len(tables) != catalogObjectLimit || len(views) != 0 {
		t.Fatalf("catalog = %d tables / %d views", len(tables), len(views))
	}
	if sess.objectsCall != 0 {
		t.Fatal("paged catalog must not fall back to full Objects")
	}
}

// 侧栏搜索：按已加载对象过滤，自动展开命中；清空恢复原树。
func TestSidebarObjectSearch(t *testing.T) {
	a := newSidebarRoot(t)
	if err := a.store.Add(app.ConnProfile{Name: "主库", Kind: "sqlite", Path: seedConnFile(t)}); err != nil {
		t.Fatal(err)
	}
	if err := a.store.Add(app.ConnProfile{Name: "仓库", Kind: "sqlite", Path: seedConnFile(t)}); err != nil {
		t.Fatal(err)
	}
	list := a.store.List()
	main, store := list[0].ID, list[1].ID
	a.tree.update(func(st *treeState) {
		st.Data[main] = map[engine.ObjectKind][]engine.DBObject{
			engine.ObjectTable: {
				{Kind: engine.ObjectTable, Name: "users"},
				{Kind: engine.ObjectTable, Name: "orders"},
			},
			engine.ObjectView: {{Kind: engine.ObjectView, Name: "user_stats"}},
		}
		st.Data[store] = map[engine.ObjectKind][]engine.DBObject{
			engine.ObjectTable: {{Kind: engine.ObjectTable, Name: "inventory"}},
		}
	})
	a.tree.setConnExpanded(main, true)
	a.tree.setConnExpanded(store, true)
	a.tree.setOpen(main+"|"+kindKey(engine.ObjectTable), true)
	a.tree.setOpen(main+"|"+kindKey(engine.ObjectView), true)
	a.tree.setOpen(store+"|"+kindKey(engine.ObjectTable), true)
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()

	a.tree.ObjSearch.Set("user")
	a.tabsChanged()
	tt.Frame()
	if !tt.HasText("users") || !tt.HasText("user_stats") {
		t.Fatalf("matching objects should show: %q", tt.Texts())
	}
	if tt.HasText("orders") || tt.HasText("inventory") {
		t.Fatalf("non-matching objects should hide: %q", tt.Texts())
	}
	if tt.HasText("仓库") {
		t.Fatalf("connection without matches should hide: %q", tt.Texts())
	}

	// 数据源名命中：展示完整子树，不按对象名过滤。
	a.tree.ObjSearch.Set("主")
	a.tabsChanged()
	tt.Frame()
	if !tt.HasText("users") || !tt.HasText("orders") {
		t.Fatalf("connection name match should show all its loaded objects: %q", tt.Texts())
	}

	a.tree.ObjSearch.Set("")
	a.tabsChanged()
	tt.Frame()
	for _, want := range []string{"orders", "inventory"} {
		if !tt.HasText(want) {
			t.Fatalf("clearing the search must restore the tree: %q", tt.Texts())
		}
	}
}

// 搜索要覆盖还没展开过的分组：输入前缀后自动分页加载对象名，不再要求先手动展开。
func TestSidebarSearchLoadsUnloadedObjects(t *testing.T) {
	a := newSidebarRoot(t)
	p := app.ConnProfile{Name: "big", Kind: "sqlite", Path: seedConnFile(t)}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	stored := a.store.List()[0]
	sess := &pagedFakeSession{total: 60000}
	a.testSetSession(stored.ID, sess)
	openTreeConnForTest(t, a, stored) // 只取计数，分组正文还没加载
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if got := len(a.tree.data()[stored.ID][engine.ObjectTable]); got != 0 {
		t.Fatalf("table group must start unloaded, got %d rows", got)
	}

	if err := tt.Focus(locales.SidebarSearchObjects()); err != nil {
		t.Fatalf("focus search: %v", err)
	}
	tt.Type("table_00042")
	tt.Frame()
	if !tt.HasText("table_00042") {
		t.Fatalf("search must load objects from an unexpanded group: %q", tt.Texts())
	}
	if sess.objectsCall != 0 {
		t.Fatal("search must page objects, not load them all at once")
	}
}

func TestObjectKindColorsDiffer(t *testing.T) {
	var colors map[engine.ObjectKind]s.Color
	tt := newTester(t, func() {
		colors = map[engine.ObjectKind]s.Color{}
		for _, d := range objectKindDefs {
			colors[d.kind] = objectKindColor(d.kind)
		}
	}, 200, 200)
	tt.Frame()
	seen := map[s.Color]engine.ObjectKind{}
	for _, d := range objectKindDefs {
		col := colors[d.kind]
		if prev, ok := seen[col]; ok {
			t.Fatalf("%v and %v share the same color", prev, d.kind)
		}
		seen[col] = d.kind
	}
}

func TestObjectTooltip(t *testing.T) {
	got := objectTooltip(engine.DBObject{Kind: engine.ObjectTable, Schema: "public", Name: "foo", Comment: "用户表"})
	if want := "用户表"; got != want {
		t.Fatalf("tooltip = %q, want %q", got, want)
	}
	if got := objectTooltip(engine.DBObject{Kind: engine.ObjectView, Name: "v"}); got != "" {
		t.Fatalf("tooltip without comment = %q, want empty", got)
	}
}

func TestCommentTipTruncatesLongText(t *testing.T) {
	short := strings.Repeat("注", tooltipCommentLimit)
	if got := commentTip(short); got != short {
		t.Fatalf("short comment changed: %q", got)
	}
	long := strings.Repeat("注", tooltipCommentLimit+1)
	got := commentTip(long)
	if want := strings.Repeat("注", tooltipCommentLimit) + "…"; got != want {
		t.Fatalf("long comment = %q, want %q", got, want)
	}
}

// tableDetailFakeSession 提供表展开所需的字段/索引/外键/触发器元数据。
type tableDetailFakeSession struct {
	view bool
}

func (f tableDetailFakeSession) Open(context.Context) error { return nil }
func (f tableDetailFakeSession) Close() error               { return nil }
func (f tableDetailFakeSession) Cancel() bool               { return false }
func (f tableDetailFakeSession) Caps() engine.Capabilities {
	return engine.CapObjects | engine.CapColumns | engine.CapIndexes | engine.CapForeignKeys | engine.CapObjectDDL
}
func (f tableDetailFakeSession) RunStatement(context.Context, string) (*engine.QueryResult, error) {
	return &engine.QueryResult{}, nil
}
func (f tableDetailFakeSession) ObjectsIn(_ context.Context, _ string, kind engine.ObjectKind) ([]engine.DBObject, error) {
	owner := "users"
	if f.view {
		owner = "v_users"
	}
	switch kind {
	case engine.ObjectTable:
		return []engine.DBObject{{Kind: engine.ObjectTable, Name: "users"}}, nil
	case engine.ObjectView:
		return []engine.DBObject{{Kind: engine.ObjectView, Name: "v_users"}}, nil
	case engine.ObjectIndex:
		return []engine.DBObject{{Kind: engine.ObjectIndex, Name: "idx_users_name", Owner: "users"}}, nil
	case engine.ObjectTrigger:
		return []engine.DBObject{{Kind: engine.ObjectTrigger, Name: "trg_" + owner, Owner: owner}}, nil
	}
	return nil, nil
}
func (f tableDetailFakeSession) ColumnsIn(context.Context, string, string) ([]engine.Column, error) {
	return []engine.Column{
		{Name: "id", Type: "integer", PrimaryKey: true},
		{Name: "name", Type: "text", Nullable: true, Comment: "用户名"},
	}, nil
}
func (f tableDetailFakeSession) IndexesIn(context.Context, string, string) ([]engine.Index, error) {
	return []engine.Index{{Name: "idx_users_name", Columns: []string{"name"}, Unique: true, Type: "btree"}}, nil
}
func (f tableDetailFakeSession) ForeignKeys(context.Context, string, string) ([]engine.ForeignKey, error) {
	return []engine.ForeignKey{{Column: "group_id", RefSchema: "public", RefTable: "groups", RefColumn: "id"}}, nil
}
func (f tableDetailFakeSession) ObjectDDLIn(_ context.Context, _ string, o engine.DBObject) (string, error) {
	return "CREATE INDEX " + o.Name + " ON users (name);", nil
}

// 表详情加载完成必须触发侧栏重绘，否则会一直停在「字段 (…) / 加载中…」。
func TestTableDetailCompletionRepaints(t *testing.T) {
	a := newSidebarRoot(t)
	p := app.ConnProfile{Name: "detail", Kind: "sqlite", Path: seedConnFile(t)}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	stored := a.store.List()[0]
	a.testSetSession(stored.ID, tableDetailFakeSession{})
	before := a.session.ConnVersion.Get()
	d := a.ensureTableDetail(stored, "", engine.DBObject{Kind: engine.ObjectTable, Name: "users"})
	if d == nil || d.loading {
		t.Fatal("headless detail load should finish synchronously")
	}
	if a.session.ConnVersion.Get() == before {
		t.Fatal("table detail completion must repaint the sidebar")
	}
}

func TestObjectTableExpandsDetails(t *testing.T) {
	a := newSidebarRoot(t)
	p := app.ConnProfile{Name: "lib", Kind: "sqlite", Path: seedConnFile(t)}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	stored := a.store.List()[0]
	a.testSetSession(stored.ID, tableDetailFakeSession{})
	openTreeConnForTest(t, a, stored)
	openTreeKindForTest(t, a, stored, "", engine.ObjectTable)
	tt := newRootTester(t, a, 1400, 900)
	tt.Frame()
	if !tt.HasText("users") {
		t.Fatalf("table row missing: %q", tt.Texts())
	}
	if err := tt.Click("展开 users"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, label := range []string{"字段 (2)", "索引 (1)", "外键 (1)", "触发器 (1)"} {
		if !tt.HasText(label) {
			t.Fatalf("table group %q missing: %q", label, tt.Texts())
		}
	}
	if err := tt.Click("展开 字段 (2)"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("id") || !tt.HasText("name") || !tt.HasText("integer") {
		t.Fatalf("column rows missing: %q", tt.Texts())
	}
	if err := tt.Click("展开 索引 (1)"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("idx_users_name") || !tt.HasText("UNIQUE") {
		t.Fatalf("index row missing: %q", tt.Texts())
	}
	if err := tt.RightClick("idx_users_name"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.ChooseMenuItem("查看 DDL"); err != nil {
		t.Fatalf("index DDL menu: %v (%v)", err, tt.Menu())
	}
	tt.Frame()
	if !a.modal.DDLOpen.Get() || !strings.Contains(a.modal.DDLText, "CREATE INDEX idx_users_name") {
		t.Fatalf("index DDL not opened: open=%v text=%q", a.modal.DDLOpen.Get(), a.modal.DDLText)
	}
}

func TestObjectViewExpandsColumnsAndTriggers(t *testing.T) {
	a := newSidebarRoot(t)
	p := app.ConnProfile{Name: "lib", Kind: "sqlite", Path: seedConnFile(t)}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	stored := a.store.List()[0]
	a.testSetSession(stored.ID, tableDetailFakeSession{view: true})
	a.tree.setConnExpanded(stored.ID, true)
	a.tree.setDataAt(stored.ID, map[engine.ObjectKind][]engine.DBObject{
		engine.ObjectView: {{Kind: engine.ObjectView, Name: "v_users"}},
	})
	a.tree.setOpen(stored.ID+"|"+kindKey(engine.ObjectView), true)
	tt := newRootTester(t, a, 1400, 900)
	tt.Frame()
	if err := tt.Click("展开 v_users"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("字段 (2)") || !tt.HasText("触发器 (1)") {
		t.Fatalf("view groups missing: %q", tt.Texts())
	}
	if tt.HasText("索引 (0)") || tt.HasText("外键 (0)") {
		t.Fatalf("view must not show index/foreign-key groups: %q", tt.Texts())
	}
}

// virtualizationDetailSession 给大对象组提供字段能力，用来验证展开表详情时仍会窗口化。
type virtualizationDetailSession struct {
	*pagedFakeSession
}

func (s virtualizationDetailSession) Caps() engine.Capabilities {
	return engine.CapObjects | engine.CapColumns
}

// 展开一个 33 列的表详情后，滚动树仍只构建视口附近的行。
func TestObjectTreeVirtualizesWithDetailOpen(t *testing.T) {
	a := newSidebarRoot(t)
	p := app.ConnProfile{Name: "detail", Kind: "sqlite", Path: seedConnFile(t)}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	stored := a.store.List()[0]
	objs := make([]engine.DBObject, 1000)
	for i := range objs {
		objs[i] = engine.DBObject{Kind: engine.ObjectTable, Name: fmt.Sprintf("table_%05d", i)}
	}
	a.tree.setDataAt(stored.ID, map[engine.ObjectKind][]engine.DBObject{engine.ObjectTable: objs})
	a.tree.setCountsAt(stored.ID, map[engine.ObjectKind]int{engine.ObjectTable: len(objs)})
	a.tree.setConnExpanded(stored.ID, true)
	a.tree.setOpen(stored.ID+"|"+kindKey(engine.ObjectTable), true)
	a.testSetSession(stored.ID, virtualizationDetailSession{&pagedFakeSession{total: len(objs)}})
	cols := make([]engine.Column, 33)
	for i := range cols {
		cols[i] = engine.Column{Name: fmt.Sprintf("col_%02d", i), Type: "text"}
	}
	detailKey := tableDetailKey(stored.ID, objs[0])
	a.tree.TableDetails = map[string]*tableDetail{detailKey: {cols: cols}}
	a.tree.setOpen(detailKey, true)
	a.tree.setOpen(detailKey+"|"+strconv.Itoa(int(tableGroupColumns)), true)

	tt := newRootTester(t, a, 1400, 900)
	tt.Frame()
	if !tt.HasText("table_00000") || !tt.HasText("col_00") {
		t.Fatalf("expanded detail missing at top: %q", tt.Texts())
	}
	tt.Scroll(140, 500, 0, 30_000)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("table_00999") {
		t.Fatalf("last row must show after scrolling: %q", tt.Texts())
	}
	if tt.HasText("table_00000") || tt.HasText("col_00") {
		t.Fatal("rows outside the viewport must not be built when a detail is open")
	}
}

// 大对象组只构建视口附近的行；滚到底部仍能落到最后一行并响应点击。
func TestObjectTreeVirtualizesLargeGroups(t *testing.T) {
	a := newPerfTree(t, 1, 1000)
	tt := newRootTester(t, a, 1400, 900)
	tt.Frame()
	if !tt.HasText("table_00000") {
		t.Fatalf("first rows missing: %q", tt.Texts())
	}
	if tt.HasText("table_00999") {
		t.Fatal("far rows must not be built before scrolling")
	}

	tt.Scroll(140, 500, 0, 30_000)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("table_00999") {
		t.Fatalf("last row must show after scrolling to the end: %q", tt.Texts())
	}
	if tt.HasText("table_00000") {
		t.Fatal("top rows must not stay built after scrolling down")
	}
	if err := tt.Click("table_00998"); err != nil {
		t.Fatal(err)
	}
	if a.tree.Selected == "" {
		t.Fatal("virtualized row must still respond to clicks")
	}
}

// 块内滚动的机制已在 virtualization 测试里覆盖不到：树窗口按树行块量化，
// 块内滚动只平移已构建的行，不重建整棵树（否则大库里每一帧都要重造几百个节点）。
func TestObjectTreeScrollRebuildsOnlyOnBlock(t *testing.T) {
	a := newPerfTree(t, 1, 1000)
	tt := newRootTester(t, a, 1400, 900)
	tt.Frame()
	r, ok := tt.Find("table_00000")
	if !ok {
		t.Fatal("first row missing")
	}
	row := r.H

	// 半块滚动：节点全部复用。
	made := tt.Stats().Made
	tt.Scroll(140, 500, 0, treeWindowBlock*row/2)
	if d := tt.Stats().Made - made; d != 0 {
		t.Fatalf("scroll within a block made %d nodes, want 0", d)
	}
	top := int(treeWindowBlock / 2)
	if !tt.HasText(fmt.Sprintf("table_%05d", top)) {
		t.Fatalf("row %d must stay built while scrolling within a block: %q", top, tt.Texts())
	}

	// 跨块滚动后重建，视口内的行仍然齐全。
	tt.Scroll(140, 500, 0, treeWindowBlock*row*2)
	tt.Frame()
	top = int(treeWindowBlock * 2.5)
	if !tt.HasText(fmt.Sprintf("table_%05d", top)) {
		t.Fatalf("row %d missing after crossing a scroll block: %q", top, tt.Texts())
	}
	if tt.HasText("table_00999") {
		t.Fatal("far rows must not be built")
	}
}
