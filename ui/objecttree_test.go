package ui

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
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
	a.tree.Expand[stored.ID] = true
	tt := ui.NewTester(rootView(a), 1400, 800)
	tt.Frame()
	if sess.countCalls != 1 || sess.objectsCall != 0 || sess.pageCalls != 0 {
		t.Fatalf("connect must load counts only: counts=%d pages=%d full=%d", sess.countCalls, sess.pageCalls, sess.objectsCall)
	}
	if !tt.HasText("表 (60000)") {
		t.Fatalf("count label missing: %q", tt.Texts())
	}
	if len(a.tree.Data[stored.ID][engine.ObjectTable]) != 0 {
		t.Fatal("objects must load only when the group opens")
	}

	// 展开表分组：只拉第一页。
	*a.groupOpenPtr(stored.ID+"|"+kindKey(engine.ObjectTable), false) = true
	tt.Frame()
	objs := a.tree.Data[stored.ID][engine.ObjectTable]
	if len(objs) != objectPageSize {
		t.Fatalf("first page = %d, want %d", len(objs), objectPageSize)
	}
	if !tt.HasText("table_00000") {
		t.Fatalf("first page row missing: %q", tt.Texts())
	}
	if tt.HasText("table_01000") {
		t.Fatalf("second page must not load yet: %q", tt.Texts())
	}
	label := fmt.Sprintf("继续加载（已 %d / 共 60000）", objectPageSize)
	if _, ok := tt.Find(label); !ok {
		t.Fatalf("load-more row missing: %q", tt.Texts())
	}
	// 行在树底部、窗口外，直接走同一入口验证追加（点击路径由 Tester 的命中检查限制）。
	a.loadObjectPage(stored, "", engine.ObjectTable, false)
	tt.Frame()
	if got := len(a.tree.Data[stored.ID][engine.ObjectTable]); got != 2*objectPageSize {
		t.Fatalf("second page = %d, want %d", got, 2*objectPageSize)
	}
	if sess.objectsCall != 0 {
		t.Fatal("large schema must never call full Objects")
	}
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
	a.tree.Data[main] = map[engine.ObjectKind][]engine.DBObject{
		engine.ObjectTable: {
			{Kind: engine.ObjectTable, Name: "users"},
			{Kind: engine.ObjectTable, Name: "orders"},
		},
		engine.ObjectView: {{Kind: engine.ObjectView, Name: "user_stats"}},
	}
	a.tree.Data[store] = map[engine.ObjectKind][]engine.DBObject{
		engine.ObjectTable: {{Kind: engine.ObjectTable, Name: "inventory"}},
	}
	a.tree.Expand[main], a.tree.Expand[store] = true, true
	a.groupOpenPtr(main+"|"+kindKey(engine.ObjectTable), true)
	a.groupOpenPtr(main+"|"+kindKey(engine.ObjectView), true)
	a.groupOpenPtr(store+"|"+kindKey(engine.ObjectTable), true)
	tt := ui.NewTester(rootView(a), 1200, 800)
	tt.Frame()

	a.tree.ObjSearch = "user"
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
	a.tree.ObjSearch = "主"
	tt.Frame()
	if !tt.HasText("users") || !tt.HasText("orders") {
		t.Fatalf("connection name match should show all its loaded objects: %q", tt.Texts())
	}

	a.tree.ObjSearch = ""
	tt.Frame()
	for _, want := range []string{"orders", "inventory"} {
		if !tt.HasText(want) {
			t.Fatalf("clearing the search must restore the tree: %q", tt.Texts())
		}
	}
}

func TestObjectKindColorsDiffer(t *testing.T) {
	var colors map[engine.ObjectKind]ui.Color
	tt := ui.NewTester(func(c *ui.Context) {
		colors = map[engine.ObjectKind]ui.Color{}
		for _, d := range objectKindDefs {
			colors[d.kind] = objectKindColor(c, d.kind)
		}
	}, 200, 200)
	tt.Frame()
	seen := map[ui.Color]engine.ObjectKind{}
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

func TestObjectTableExpandsDetails(t *testing.T) {
	a := newSidebarRoot(t)
	p := app.ConnProfile{Name: "lib", Kind: "sqlite", Path: seedConnFile(t)}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	stored := a.store.List()[0]
	a.testSetSession(stored.ID, tableDetailFakeSession{})
	a.tree.Expand[stored.ID] = true
	a.groupOpenPtr(stored.ID+"|"+kindKey(engine.ObjectTable), true)
	tt := ui.NewTester(rootView(a), 1400, 900)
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
	if !a.modal.DDLOpen || !strings.Contains(a.modal.DDLText, "CREATE INDEX idx_users_name") {
		t.Fatalf("index DDL not opened: open=%v text=%q", a.modal.DDLOpen, a.modal.DDLText)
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
	a.tree.Expand[stored.ID] = true
	a.tree.Data[stored.ID] = map[engine.ObjectKind][]engine.DBObject{
		engine.ObjectView: {{Kind: engine.ObjectView, Name: "v_users"}},
	}
	a.groupOpenPtr(stored.ID+"|"+kindKey(engine.ObjectView), true)
	tt := ui.NewTester(rootView(a), 1400, 900)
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

func TestObjectTreeIndexGroupShowsMetadata(t *testing.T) {
	a := newSidebarRoot(t)
	p := app.ConnProfile{Name: "lib", Kind: "sqlite", Path: seedConnFile(t)}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	stored := a.store.List()[0]
	a.testSetSession(stored.ID, tableDetailFakeSession{})
	a.tree.Expand[stored.ID] = true
	a.groupOpenPtr(stored.ID+"|"+kindKey(engine.ObjectIndex), true)
	tt := ui.NewTester(rootView(a), 1400, 900)
	tt.Frame()
	if !tt.HasText("idx_users_name") || !tt.HasText("UNIQUE") || !tt.HasText("btree") {
		t.Fatalf("index metadata missing: %q", tt.Texts())
	}
	if err := tt.RightClick("idx_users_name"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.ChooseMenuItem("查看 DDL"); err != nil {
		t.Fatalf("index DDL menu: %v (%v)", err, tt.Menu())
	}
	tt.Frame()
	if !a.modal.DDLOpen || !strings.Contains(a.modal.DDLText, "CREATE INDEX idx_users_name") {
		t.Fatalf("index DDL not opened: open=%v text=%q", a.modal.DDLOpen, a.modal.DDLText)
	}
}
