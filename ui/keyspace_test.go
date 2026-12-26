package ui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

type fakeKeySession struct {
	pages     []engine.KeyScan
	stats     []engine.KeyspaceStat
	count     int64
	values    []engine.KeyValue
	scanCall  int
	lastMatch string
	readCall  int
	lastRead  struct {
		key    string
		cursor string
		after  string
		before string
		offset int
	}
	mutated []engine.KeyEdit
	deleted []string
	renamed [][2]string
	editErr error

	groups     []engine.StreamGroup
	groupsErr  error
	pending    engine.StreamPending
	pendingErr error

	createdKey string
	created    []engine.KeyCreate
	createErr  error

	runResult *engine.QueryResult
	runErr    error
	runCalls  []string
}

func (f *fakeKeySession) Open(context.Context) error { return nil }
func (f *fakeKeySession) Close() error               { return nil }
func (f *fakeKeySession) Caps() engine.Capabilities {
	return engine.CapKeys | engine.CapKeyEdit
}
func (f *fakeKeySession) RunStatement(_ context.Context, cmd string) (*engine.QueryResult, error) {
	f.runCalls = append(f.runCalls, cmd)
	if f.runErr != nil {
		return nil, f.runErr
	}
	if f.runResult != nil {
		return f.runResult, nil
	}
	return &engine.QueryResult{IsQuery: true, Columns: []string{"value"}, Rows: [][]any{{"OK"}}}, nil
}

func (f *fakeKeySession) ScanKeys(_ context.Context, _ string, cursor, match string, count int) (engine.KeyScan, error) {
	f.lastMatch = match
	if f.scanCall >= len(f.pages) {
		return engine.KeyScan{Done: true}, nil
	}
	page := f.pages[f.scanCall]
	f.scanCall++
	return page, nil
}

func (f *fakeKeySession) KeyCount(context.Context, string) (int64, error) { return f.count, nil }

func (f *fakeKeySession) KeyspaceStats(context.Context) ([]engine.KeyspaceStat, error) {
	return f.stats, nil
}

func (f *fakeKeySession) Commands(context.Context) []engine.CommandSpec {
	return []engine.CommandSpec{
		{Name: "GET"}, {Name: "GETDEL"}, {Name: "GETEX"}, {Name: "PING"}, {Name: "SET"},
		{Name: "CONFIG", Subcommands: []engine.CommandSpec{{Name: "GET"}, {Name: "SET"}}},
	}
}

func (f *fakeKeySession) CreateKey(_ context.Context, _ string, key string, create engine.KeyCreate) error {
	if f.createErr != nil {
		return f.createErr
	}
	f.createdKey = key
	f.created = append(f.created, create)
	return nil
}

func (f *fakeKeySession) StreamGroups(context.Context, string, string) ([]engine.StreamGroup, error) {
	return f.groups, f.groupsErr
}

func (f *fakeKeySession) StreamPending(context.Context, string, string, string) (engine.StreamPending, error) {
	return f.pending, f.pendingErr
}

func (f *fakeKeySession) ReadKey(_ context.Context, _ string, key, cursor, after, before string, offset, limit int) (*engine.KeyValue, error) {
	f.lastRead.key, f.lastRead.cursor, f.lastRead.after, f.lastRead.before = key, cursor, after, before
	f.lastRead.offset = offset
	if f.readCall >= len(f.values) {
		return &engine.KeyValue{Type: "none", Done: true}, nil
	}
	v := f.values[f.readCall]
	f.readCall++
	return &v, nil
}

func (f *fakeKeySession) EditKey(_ context.Context, _ string, _ string, edit engine.KeyEdit) error {
	f.mutated = append(f.mutated, edit)
	return f.editErr
}

func (f *fakeKeySession) DeleteKey(_ context.Context, _ string, key, _ string, _ bool) error {
	f.deleted = append(f.deleted, key)
	return nil
}

func (f *fakeKeySession) RenameKey(_ context.Context, _ string, key, newKey, _ string, _ bool) error {
	f.renamed = append(f.renamed, [2]string{key, newKey})
	return nil
}

func redisTestRoot(t *testing.T, sess engine.Session) (*root, app.ConnProfile) {
	t.Helper()
	a := newSidebarRoot(t)
	p := app.ConnProfile{Name: "R", Kind: "redis", Host: "127.0.0.1", Port: 6379, Protocol: "standalone"}
	added, err := a.store.AddProfile(p)
	if err != nil {
		t.Fatal(err)
	}
	if a.session.Sessions == nil {
		a.session.Sessions = map[string]engine.Session{}
	}
	a.session.Sessions[added.ID] = sess
	return a, added
}

func TestDBTabFromSidebar(t *testing.T) {
	sess := &fakeKeySession{
		count: 2,
		pages: []engine.KeyScan{{
			Keys: []engine.KeyInfo{{Key: "user:1", Type: "string"}, {Key: "other", Type: "string"}},
			Done: true,
		}},
	}
	a, p := redisTestRoot(t, sess)
	a.tree.setConnExpanded(p.ID, true)
	a.tree.Schemas[p.ID] = []string{"db0"}
	tt := newRootTester(t, a, 1200, 700)
	tt.Frame()
	if tt.HasText("该数据源不支持对象树") {
		t.Fatalf("redis tree must not fall back to object tree: %v", tt.Texts())
	}
	rect, ok := tt.Find("db0")
	if !ok {
		t.Fatalf("db0 missing: %v", tt.Texts())
	}
	tt.ClickAt(rect.X+2, rect.Y+rect.H/2)
	tt.Frame()
	tt.ClickAt(rect.X+2, rect.Y+rect.H/2)
	tt.ClickAt(rect.X+2, rect.Y+rect.H/2)
	tt.Frame()
	tb := a.activeDBTab()
	if tb == nil || tb.db != "db0" {
		t.Fatalf("db tab = %+v", tb)
	}
	tt.Frame()
	if !tt.HasText("user/") || !tt.HasText("other") {
		t.Fatalf("db tab keyspace missing: %v", tt.Texts())
	}
}

// 双击 DB 名称（标签文字）也要打开键浏览器：我的事件按点击目标派发，
// 标签文字自己带 OnClick 时会成为按压目标，行上的 OnPointer 收不到双击。
func TestDBTabOpensOnLabelDoubleClick(t *testing.T) {
	sess := &fakeKeySession{count: 1}
	a, p := redisTestRoot(t, sess)
	a.tree.setConnExpanded(p.ID, true)
	a.tree.Schemas[p.ID] = []string{"db0"}
	tt := newRootTester(t, a, 1200, 700)
	tt.Frame()
	rect, ok := tt.Find("db0")
	if !ok {
		t.Fatalf("db0 missing: %v", tt.Texts())
	}
	pt := ui.Point{X: rect.X + 50, Y: rect.Y + rect.H/2}
	// 真实双击只有两次按下：Clicks=1 后 Clicks=2。
	tt.ClickCount(pt, 1)
	tt.ClickCount(pt, 2)
	tt.Frame()
	if tb := a.activeDBTab(); tb == nil || tb.db != "db0" {
		t.Fatalf("label double click did not open db tab: %+v", tb)
	}
}

// DB 展开后显示 INFO keyspace 的基础统计，不再插入双击提示行。
// 双击提示放在 DB 行的悬浮提示里，并且要停留后才出现：扫过行不弹提示。
func TestDBRowHintWaitsForHoverRest(t *testing.T) {
	a, p := redisTestRoot(t, &fakeKeySession{})
	a.tree.setConnExpanded(p.ID, true)
	a.tree.Schemas[p.ID] = []string{"db0", "db1"}
	tt := newRootTester(t, a, 1200, 700)
	tt.Frame()
	if err := tt.Hover("db0"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	if err := tt.Hover("db1"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	if tt.HasText(locales.DbOpenTabHint()) {
		t.Fatalf("hint showed while sweeping rows: %v", tt.Texts())
	}
	tt.Advance(400 * time.Millisecond)
	if !tt.HasText(locales.DbOpenTabHint()) {
		t.Fatalf("hint missing after the pointer rested: %v", tt.Texts())
	}
}

func TestSchemaTreeShowsRedisKeyspaceStats(t *testing.T) {
	sess := &fakeKeySession{stats: []engine.KeyspaceStat{
		{Database: "db0", Keys: 3, Expires: 1, AvgTTL: time.Second},
	}}
	a, p := redisTestRoot(t, sess)
	a.tree.setConnExpanded(p.ID, true)
	a.tree.Schemas[p.ID] = []string{"db0", "db1"}
	a.tree.setOpen(schemaNodeKey(p.ID, "db0"), true)
	tt := newRootTester(t, a, 1200, 700)
	tt.Frame()
	tt.Frame()
	want := locales.KeyspaceStats(3, 1, "1.0s")
	if !tt.HasText(want) {
		t.Fatalf("keyspace stats %q missing: %v", want, tt.Texts())
	}
	if tt.HasText(locales.DbOpenTabHint()) {
		t.Fatalf("inline double-click hint must be gone: %v", tt.Texts())
	}
}

func TestKeyspaceVirtualFoldersAndPaging(t *testing.T) {
	sess := &fakeKeySession{
		count: 3,
		pages: []engine.KeyScan{{
			Keys: []engine.KeyInfo{
				{Key: "user:1", Type: "string"},
				{Key: "user:2", Type: "string"},
				{Key: "other", Type: "string"},
			},
			Done: true,
		}},
	}
	a, p := redisTestRoot(t, sess)
	a.tree.Schemas[p.ID] = []string{"db0"}
	tt := newTester(t, func() { a.keyspaceBody(p, "db0", 1) }, 500, 600)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("user/") || !tt.HasText("other") {
		t.Fatalf("keyspace rows missing: %v", tt.Texts())
	}
	if !tt.HasText("约 3 个键") {
		t.Fatalf("key count missing: %v", tt.Texts())
	}
	// 只有 3 个键：整棵树默认展开，键直接可见，不用点文件夹。
	if !tt.HasText("1") || !tt.HasText("2") {
		t.Fatalf("small result set must be fully expanded: %v", tt.Texts())
	}
	if len(a.tree.Keyspace[p.ID+"|db0"].keys) != 3 {
		t.Fatalf("keys = %+v", a.tree.Keyspace[p.ID+"|db0"].keys)
	}
}

// 稀疏前缀命中一个键时默认整棵展开：drug-mcp:quota:qa:used 直接出现在树里。
func TestKeyspaceSingleMatchFullyExpanded(t *testing.T) {
	sess := &fakeKeySession{
		count: 1,
		pages: []engine.KeyScan{{
			Keys: []engine.KeyInfo{{Key: "drug-mcp:quota:qa:used", Type: "string"}},
			Done: true,
		}},
	}
	a, p := redisTestRoot(t, sess)
	a.tree.Schemas[p.ID] = []string{"db3"}
	tt := newTester(t, func() { a.keyspaceBody(p, "db3", 1) }, 500, 600)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("drug-mcp:quota:qa:used") {
		t.Fatalf("single match must be expanded down to the key: %v", tt.Texts())
	}
}

// 命中超过 10 个：默认只展开前两级文件夹，键仍然要再点一次，
// 但不至于只剩 root 层级。
func TestKeyspaceManyMatchesExpandsTwoLevels(t *testing.T) {
	keys := make([]engine.KeyInfo, 0, 12)
	for i := range 12 {
		keys = append(keys, engine.KeyInfo{Key: fmt.Sprintf("drug-mcp:quota:qa:%d", i), Type: "string"})
	}
	sess := &fakeKeySession{
		count: int64(len(keys)),
		pages: []engine.KeyScan{{Keys: keys, Done: true}},
	}
	a, p := redisTestRoot(t, sess)
	a.tree.Schemas[p.ID] = []string{"db3"}
	tt := newTester(t, func() { a.keyspaceBody(p, "db3", 1) }, 500, 600)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("qa/") {
		t.Fatalf("third-level folder must be visible: %v", tt.Texts())
	}
	if tt.HasText("drug-mcp:quota:qa:0") {
		t.Fatalf("keys must stay collapsed beyond two levels: %v", tt.Texts())
	}
	if err := tt.Click("qa/"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("0") {
		t.Fatalf("expanding the third level must reveal keys: %v", tt.Texts())
	}
}

func TestKeyspaceLoadMore(t *testing.T) {
	sess := &fakeKeySession{
		count: 1,
		pages: []engine.KeyScan{
			{Keys: []engine.KeyInfo{{Key: "a", Type: "string"}}, Cursor: "next"},
			{Keys: []engine.KeyInfo{{Key: "b", Type: "string"}}, Done: true},
		},
	}
	a, p := redisTestRoot(t, sess)
	a.tree.Schemas[p.ID] = []string{"db0"}
	tt := newTester(t, func() { a.keyspaceBody(p, "db0", 1) }, 500, 600)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("加载更多键") {
		t.Fatalf("load more missing: %v", tt.Texts())
	}
	if err := tt.Click("加载更多键"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("b") {
		t.Fatalf("second page missing: %v", tt.Texts())
	}
}

func TestKeyViewsNestInDBTab(t *testing.T) {
	sess := &fakeKeySession{values: []engine.KeyValue{
		{Type: "string", Columns: []string{"value"}, Rows: [][]any{{"a"}}, Done: true},
		{Type: "string", Columns: []string{"value"}, Rows: [][]any{{"b"}}, Done: true},
		{Type: "string", Columns: []string{"value"}, Rows: [][]any{{"c"}}, Done: true},
	}}
	a, p := redisTestRoot(t, sess)
	a.openKeyTab(p, "db0", "a")
	a.openKeyTab(p, "db0", "b")
	if len(a.tabs.TempOrder) != 1 || a.tabs.ActiveTemp != dbTabID(p.ID, "db0") {
		t.Fatalf("键不应成为全局标签: order=%v active=%q", a.tabs.TempOrder, a.tabs.ActiveTemp)
	}
	parent := a.activeDBTab()
	if parent == nil || len(parent.keys) != 2 || parent.activeKey != "b" {
		t.Fatalf("db tab = %+v", parent)
	}
	if k := a.activeKeyTab(); k == nil || k.key != "b" {
		t.Fatalf("active key = %+v", k)
	}
	tt := newRootTester(t, a, 900, 600)
	tt.Frame()
	if !tt.HasText("b") || !tt.HasText("string") || !tt.HasText("编辑") {
		t.Fatalf("key detail missing: %v", tt.Texts())
	}

	// 关当前键回退到相邻键，再关到空态。
	a.activateKeyView(parent, parent.keys["a"])
	a.closeKeyTab(parent.keys["a"])
	if parent.activeKey != "b" || len(parent.order) != 1 {
		t.Fatalf("close fallback: active=%q order=%v", parent.activeKey, parent.order)
	}
	a.closeKeyTab(parent.keys["b"])
	if parent.activeKey != "" || len(parent.keys) != 0 || a.activeKeyTab() != nil {
		t.Fatalf("close all: active=%q keys=%d", parent.activeKey, len(parent.keys))
	}
	tt.Frame()
	if !tt.HasText("从左侧选择一个键查看") {
		t.Fatalf("empty state missing: %v", tt.Texts())
	}

	// 关 DB 页签级联丢弃键视图。
	a.openKeyTab(p, "db0", "c")
	child := a.activeKeyTab()
	a.closeDBTab(dbTabID(p.ID, "db0"))
	if !child.closed || a.activeKeyTab() != nil || len(a.tabs.TempTabs) != 0 {
		t.Fatalf("db close must drop key views: child=%+v tabs=%d", child, len(a.tabs.TempTabs))
	}
}

func TestFormatTTL(t *testing.T) {
	cases := []struct {
		in   time.Duration
		want string
	}{
		{0, "0s"},
		{-time.Second, "0s"},
		{500 * time.Millisecond, "1s"},
		{45 * time.Second, "45s"},
		{59 * time.Second, "59s"},
		{90 * time.Second, "1m"},
		{59*time.Minute + 59*time.Second, "59m"},
		{2 * time.Hour, "2h"},
		{23*time.Hour + 59*time.Minute, "23h"},
		{24 * time.Hour, "1d"},
		{3*24*time.Hour + 5*time.Hour, "3d"},
	}
	for _, c := range cases {
		if got := formatTTL(c.in); got != c.want {
			t.Fatalf("formatTTL(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

// 键树与键详情都用人类可读的 TTL（3d / 2h），悬浮提示保留精确秒数。
func TestKeyTTLHumanReadable(t *testing.T) {
	sess := &fakeKeySession{
		count: 1,
		pages: []engine.KeyScan{{
			Keys: []engine.KeyInfo{{Key: "k", Type: "string", TTL: 3*24*time.Hour + 5*time.Hour}},
			Done: true,
		}},
		values: []engine.KeyValue{
			{Type: "string", Columns: []string{"value"}, Rows: [][]any{{"v"}}, Done: true, TTL: 2 * time.Hour},
		},
	}
	a, p := redisTestRoot(t, sess)
	a.tree.Schemas[p.ID] = []string{"db0"}
	a.openDBTab(p, "db0")
	a.openKeyTab(p, "db0", "k")
	tt := newRootTester(t, a, 1000, 650)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("TTL 2h") {
		t.Fatalf("key detail TTL not human readable: %v", tt.Texts())
	}
	if !tt.HasText("3d") {
		t.Fatalf("tree TTL not human readable: %v", tt.Texts())
	}
}

// 键详情头部的刷新只重读当前键（TTL/内容），不动键树；
// 和键树/DB 头的「刷新键列表」必须是不同按钮，标签也不能一样。
func TestKeyPaneRefreshReloadsKeyData(t *testing.T) {
	sess := &fakeKeySession{
		count: 2,
		pages: []engine.KeyScan{{
			Keys: []engine.KeyInfo{
				{Key: "k", Type: "string", TTL: time.Minute},
				{Key: "k2", Type: "string"},
			},
			Done: true,
		}},
		values: []engine.KeyValue{
			{Type: "string", Columns: []string{"value"}, Rows: [][]any{{"a"}}, Done: true, TTL: time.Minute},
			{Type: "string", Columns: []string{"value"}, Rows: [][]any{{"a"}}, Done: true, TTL: 2 * time.Minute},
		},
	}
	a, p := redisTestRoot(t, sess)
	a.tree.Schemas[p.ID] = []string{"db0"}
	a.openDBTab(p, "db0")
	dt := a.activeDBTab()
	a.openKeyTab(p, "db0", "k")
	tt := newTester(t, func() { a.dbTabPane(dt) }, 1000, 400)
	tt.Frame()
	tt.Frame()
	tb := a.activeKeyTab()
	if tb == nil || tb.value == nil || tb.value.TTL != time.Minute {
		t.Fatalf("initial key state = %+v", tb.value)
	}
	if locales.KeyReload() == locales.KeyspaceRefresh() {
		t.Fatalf("key reload and key list refresh must not share a label: %q", locales.KeyReload())
	}
	seq := a.keyspaceFor(p.ID, "db0").seq
	if err := tt.Click(locales.KeyReload()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tb.value.TTL != 2*time.Minute {
		t.Fatalf("key refresh did not reload the value: ttl=%v", tb.value.TTL)
	}
	if got := a.keyspaceFor(p.ID, "db0").seq; got != seq {
		t.Fatalf("key refresh must not reload the key tree: seq %d -> %d", seq, got)
	}
}

func TestKeyTabReorder(t *testing.T) {
	a, p := redisTestRoot(t, &fakeKeySession{})
	a.openKeyTab(p, "db0", "a")
	a.openKeyTab(p, "db0", "b")
	a.openKeyTab(p, "db0", "c")
	parent := a.activeDBTab()
	if parent == nil {
		t.Fatal("db tab missing")
	}
	order := func() string { return strings.Join(parent.order, ",") }
	a.applyKeyTabDrop(keyTabDrag{connID: p.ID, db: "db0", key: "c"}, parent, "a", dropBefore)
	if got := order(); got != "c,a,b" {
		t.Fatalf("move c before a = %s", got)
	}
	a.applyKeyTabDrop(keyTabDrag{connID: p.ID, db: "db0", key: "c"}, parent, "b", dropAfter)
	if got := order(); got != "a,b,c" {
		t.Fatalf("move c after b = %s", got)
	}
	if parent.activeKey != "c" {
		t.Fatalf("reorder must keep active key: %q", parent.activeKey)
	}
	// 跨 DB 的拖拽不生效。
	a.applyKeyTabDrop(keyTabDrag{connID: p.ID, db: "db1", key: "c"}, parent, "a", dropBefore)
	if got := order(); got != "a,b,c" {
		t.Fatalf("cross-db move must be ignored: %s", got)
	}
}

func TestKeyTabsScrollHorizontally(t *testing.T) {
	a, p := redisTestRoot(t, &fakeKeySession{})
	for i := range 12 {
		a.openKeyTab(p, "db0", fmt.Sprintf("very:long:key:name:%02d", i))
	}
	parent := a.activeDBTab()
	tt := newRootTester(t, a, 900, 600)
	tt.Frame()
	tt.Frame()
	if parent.tabScroll.MaxX() <= 0 {
		t.Fatalf("key tab strip should overflow: maxX=%v", parent.tabScroll.MaxX())
	}
}

func TestKeyTabListPaging(t *testing.T) {
	sess := &fakeKeySession{values: []engine.KeyValue{
		{Type: "list", Columns: []string{"index", "value"}, Rows: [][]any{{int64(0), "a"}, {int64(1), "b"}}, Total: 3, Done: false},
		{Type: "list", Columns: []string{"index", "value"}, Rows: [][]any{{int64(2), "c"}}, Total: 3, Done: true},
	}}
	a, p := redisTestRoot(t, sess)
	a.openKeyTab(p, "db0", "list")
	tb := a.activeKeyTab()
	if tb == nil || tb.value == nil || tb.value.Type != "list" {
		t.Fatalf("key tab = %+v", tb)
	}
	tt := newRootTester(t, a, 900, 600)
	tt.Frame()
	if !tt.HasText("list") || !tt.HasText("a") || !tt.HasText("b") {
		t.Fatalf("key table missing: %v", tt.Texts())
	}
	tb.pageSize = 2
	if err := tt.Click("下一页"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("c") {
		t.Fatalf("next page missing: %v", tt.Texts())
	}
	if tb.offset != 2 {
		t.Fatalf("offset = %d", tb.offset)
	}
}

func TestKeyEditStringUI(t *testing.T) {
	sess := &fakeKeySession{values: []engine.KeyValue{{
		Type: "string", Columns: []string{"value"}, Rows: [][]any{{"old"}}, Total: 3, Done: true, Fingerprint: "fp",
	}}}
	a, p := redisTestRoot(t, sess)
	a.openKeyTab(p, "db0", "k")
	tb := a.activeKeyTab()
	tt := newRootTester(t, a, 900, 600)
	tt.Frame()
	if err := tt.Click("编辑"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tb.edit == nil {
		t.Fatal("edit mode not entered")
	}
	tb.edit.value.Set("new")
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(sess.mutated) != 1 || sess.mutated[0].Op != engine.KeyReplaceValue || sess.mutated[0].Value != "new" {
		t.Fatalf("mutated = %+v", sess.mutated)
	}
}

func TestKeyEditHashAndDelete(t *testing.T) {
	sess := &fakeKeySession{values: []engine.KeyValue{
		{Type: "hash", Columns: []string{"field", "value"},
			Rows: [][]any{{"f1", "v1"}, {"f2", "v2"}}, Total: 2, Done: true, Fingerprint: "fp"},
		{Type: "hash", Columns: []string{"field", "value"},
			Rows: [][]any{{"f1", "v1x"}}, Total: 1, Done: true, Fingerprint: "fp2"},
	}}
	a, p := redisTestRoot(t, sess)
	a.openKeyTab(p, "db0", "h")
	tb := a.activeKeyTab()
	tt := newRootTester(t, a, 1100, 700)
	tt.Frame()
	if err := tt.Click("编辑"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tb.edit.rows[0].value = "v1x"
	tb.edit.rows[1].deleted = true
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(sess.mutated) != 1 {
		t.Fatalf("mutated = %+v", sess.mutated)
	}
	entries := sess.mutated[0].Entries
	if len(entries) != 2 {
		t.Fatalf("entries = %+v", entries)
	}
	if entries[0].Field != "f1" || entries[0].Value != "v1x" || !entries[1].Deleted {
		t.Fatalf("entries = %+v", entries)
	}

	if err := tt.Click("删除键"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("删除"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(sess.deleted) != 1 || sess.deleted[0] != "h" {
		t.Fatalf("deleted = %+v", sess.deleted)
	}
}

func TestKeyDeleteConfirmCancelClears(t *testing.T) {
	sess := &fakeKeySession{values: []engine.KeyValue{
		{Type: "string", Columns: []string{"value"}, Rows: [][]any{{"v"}}, Total: 1, Done: true, Fingerprint: "fp"},
	}}
	a, p := redisTestRoot(t, sess)
	a.openKeyTab(p, "db0", "k")
	tt := newRootTester(t, a, 900, 600)
	tt.Frame()
	if err := tt.Click(locales.KeyDelete()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(locales.KeyDeleteConfirm()) {
		t.Fatalf("delete confirm missing: %v", tt.Texts())
	}
	if err := tt.Click(locales.KeyCancel()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText(locales.KeyDeleteConfirm()) {
		t.Fatalf("delete confirm stayed after cancel: %v", tt.Texts())
	}
	if len(sess.deleted) != 0 {
		t.Fatalf("cancel must not delete: %+v", sess.deleted)
	}
}

func TestKeyTTLAndRenameUI(t *testing.T) {
	sess := &fakeKeySession{values: []engine.KeyValue{
		{Type: "string", Columns: []string{"value"}, Rows: [][]any{{"v"}}, Total: 1, Done: true, Fingerprint: "fp"},
		{Type: "string", Columns: []string{"value"}, Rows: [][]any{{"v"}}, Total: 1, Done: true, Fingerprint: "fp2"},
		{Type: "string", Columns: []string{"value"}, Rows: [][]any{{"v"}}, Total: 1, Done: true, Fingerprint: "fp3"},
	}}
	a, p := redisTestRoot(t, sess)
	a.openKeyTab(p, "db0", "k")
	tb := a.activeKeyTab()
	tt := newRootTester(t, a, 900, 600)
	tt.Frame()
	if err := tt.Click("TTL"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tb.ttlText.Set("60")
	if err := tt.Click("应用"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(sess.mutated) != 1 || sess.mutated[0].Op != engine.KeyExpire || sess.mutated[0].TTL <= 0 {
		t.Fatalf("ttl mutations = %+v", sess.mutated)
	}
	if err := tt.Click("重命名"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tb.renameText.Set("k2")
	if err := tt.Click("应用"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(sess.renamed) != 1 || sess.renamed[0][1] != "k2" {
		t.Fatalf("renamed = %+v", sess.renamed)
	}
	if tb.key != "k2" || tb.parent == nil || tb.parent.keys["k2"] != tb || tb.parent.activeKey != "k2" {
		t.Fatalf("rename must rekey the nested view: %+v", tb)
	}
	if _, old := tb.parent.keys["k"]; old {
		t.Fatalf("old key still registered: %v", tb.parent.order)
	}
}

func TestKeyEditConflictForce(t *testing.T) {
	sess := &fakeKeySession{values: []engine.KeyValue{
		{Type: "string", Columns: []string{"value"}, Rows: [][]any{{"old"}}, Total: 3, Done: true, Fingerprint: "fp"},
		{Type: "string", Columns: []string{"value"}, Rows: [][]any{{"new"}}, Total: 3, Done: true, Fingerprint: "fp2"},
	}}
	a, p := redisTestRoot(t, sess)
	a.openKeyTab(p, "db0", "k")
	tb := a.activeKeyTab()
	tt := newRootTester(t, a, 900, 600)
	tt.Frame()
	if err := tt.Click("编辑"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tb.edit.value.Set("new")
	sess.editErr = engine.ErrKeyChanged
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tb.conflict || !tt.HasText("键已被其他客户端修改。") {
		t.Fatalf("conflict not shown: %+v", tb)
	}
	sess.editErr = nil
	if err := tt.Click("仍然覆盖"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tb.conflict {
		t.Fatal("conflict not cleared")
	}
	if len(sess.mutated) != 2 || !sess.mutated[1].Force {
		t.Fatalf("force mutation = %+v", sess.mutated)
	}
}

func TestKeyTabString(t *testing.T) {
	sess := &fakeKeySession{values: []engine.KeyValue{{
		Type: "string", Columns: []string{"value"}, Rows: [][]any{{"hello"}}, Total: 5, Done: true,
	}}}
	a, p := redisTestRoot(t, sess)
	a.openKeyTab(p, "db0", "greeting")
	tb := a.activeKeyTab()
	tt := newRootTester(t, a, 900, 600)
	tt.Frame()
	if !tt.HasText("greeting") || !tt.HasText("string") {
		t.Fatalf("string key header missing: %v", tt.Texts())
	}
	if tb == nil || tb.stringView == nil || tb.stringView.Buffer.String() != "hello" {
		t.Fatalf("string value = %+v", tb)
	}
}

func TestStreamKeyUI(t *testing.T) {
	sess := &fakeKeySession{values: []engine.KeyValue{
		{Type: "stream", Columns: []string{"id", "field", "value"},
			Rows:  [][]any{{"1-1", "f", "v"}},
			Total: 1, Done: true, Fingerprint: "fp", StreamLastID: "1-1", StreamGroups: 2},
		{Type: "stream", Columns: []string{"id", "field", "value"},
			Rows:  [][]any{{"1-1", "f", "v"}, {"2-1", "f2", "v2"}},
			Total: 2, Done: false, Fingerprint: "fp2", StreamLastID: "2-1",
			After: "2-1", Before: "1-1", HasBefore: true},
		{Type: "stream", Columns: []string{"id", "field", "value"},
			Rows:  [][]any{{"1-1", "f", "v"}},
			Total: 1, Done: true, Fingerprint: "fp3", StreamLastID: "2-1"},
	}}
	a, p := redisTestRoot(t, sess)
	a.openKeyTab(p, "db0", "events")
	tb := a.activeKeyTab()
	tt := newRootTester(t, a, 1000, 650)
	tt.Frame()
	if !tt.HasText("最后 ID 1-1") || !tt.HasText("消费组 2") {
		t.Fatalf("stream metadata missing: %v", tt.Texts())
	}

	a.keyStreamBeginAdd(tb)
	tb.streamRows = []keyEditRow{{field: "f2", value: "v2"}}
	a.keyStreamAdd(tb, false)
	if len(sess.mutated) != 1 || sess.mutated[0].Op != engine.KeyStreamAdd ||
		len(sess.mutated[0].Entries) != 1 || sess.mutated[0].Entries[0].Field != "f2" {
		t.Fatalf("stream add = %+v", sess.mutated)
	}
	tt.Frame()
	if !tt.HasText("上一页") {
		t.Fatalf("stream previous page button missing: %v", tt.Texts())
	}
	a.keyPrev(tb)
	if sess.lastRead.before != "1-1" {
		t.Fatalf("stream backward read before = %q", sess.lastRead.before)
	}
	a.keyStreamDelete(tb, "1-1", false)
	if len(sess.mutated) != 2 || sess.mutated[1].Op != engine.KeyStreamDelete ||
		len(sess.mutated[1].IDs) != 1 || sess.mutated[1].IDs[0] != "1-1" {
		t.Fatalf("stream delete = %+v", sess.mutated)
	}
}

func TestBinaryStringEscaped(t *testing.T) {
	sess := &fakeKeySession{values: []engine.KeyValue{{
		Type: "string", Columns: []string{"value"},
		Rows: [][]any{{"\xff\x00a\n"}}, Total: 4, Done: true, Fingerprint: "fp",
	}}}
	a, p := redisTestRoot(t, sess)
	a.openKeyTab(p, "db0", "bin")
	tb := a.activeKeyTab()
	if !tb.binary {
		t.Fatal("binary string not detected")
	}
	if got := tb.stringView.Buffer.String(); got != `\xff\x00a\n` {
		t.Fatalf("escaped value = %q", got)
	}
	tt := newRootTester(t, a, 900, 600)
	tt.Frame()
	if !tt.HasText("二进制值以转义形式显示，不支持直接编辑") {
		t.Fatalf("binary hint missing: %v", tt.Texts())
	}
	a.keyBeginEdit(tb)
	if tb.edit != nil {
		t.Fatal("binary string must not enter edit mode")
	}
}

func TestUnsupportedKeyTypeUI(t *testing.T) {
	sess := &fakeKeySession{values: []engine.KeyValue{{
		Type: "ReJSON-RL", Unsupported: true, Done: true,
	}}}
	a, p := redisTestRoot(t, sess)
	a.openKeyTab(p, "db0", "doc")
	tt := newRootTester(t, a, 900, 600)
	tt.Frame()
	if !tt.HasText("暂不支持查看 ReJSON-RL 类型的键") {
		t.Fatalf("unsupported hint missing: %v", tt.Texts())
	}
	if keyTypeLabel("ReJSON-RL") != "ReJSON-RL" {
		t.Fatalf("unknown type must keep its name: %q", keyTypeLabel("ReJSON-RL"))
	}
	if keyTypeLabel("") != "none" {
		t.Fatalf("empty type = %q", keyTypeLabel(""))
	}
}

func TestBinaryCollectionFields(t *testing.T) {
	sess := &fakeKeySession{values: []engine.KeyValue{{
		Type: "hash", Columns: []string{"field", "value"},
		Rows:  [][]any{{"ok", "v"}, {"bin", "\xff\x00"}},
		Total: 2, Done: true, Fingerprint: "fp",
	}}}
	a, p := redisTestRoot(t, sess)
	a.openKeyTab(p, "db0", "h")
	tb := a.activeKeyTab()
	if !tb.binaryFields {
		t.Fatal("binary hash value not detected")
	}
	tt := newRootTester(t, a, 900, 600)
	tt.Frame()
	if !tt.HasText("二进制字段以转义形式显示，不能直接修改") {
		t.Fatalf("binary fields hint missing: %v", tt.Texts())
	}
	if !tt.HasText(`\xff\x00`) {
		t.Fatalf("binary value not escaped in table: %v", tt.Texts())
	}

	a.keyBeginEdit(tb)
	if tb.edit == nil {
		t.Fatal("collections with binary fields must stay editable")
	}
	if tb.edit.rows[0].valueBinary || !tb.edit.rows[1].valueBinary {
		t.Fatalf("row binary flags = %+v", tb.edit.rows)
	}
	tb.edit.rows[0].value = "v2"
	a.keySave(tb, false)
	if len(sess.mutated) != 1 || len(sess.mutated[0].Entries) != 1 {
		t.Fatalf("mutated = %+v", sess.mutated)
	}
	e := sess.mutated[0].Entries[0]
	if e.Field != "ok" || e.Value != "v2" {
		t.Fatalf("entry = %+v", e)
	}
}

func TestListDeleteInsertUI(t *testing.T) {
	sess := &fakeKeySession{values: []engine.KeyValue{
		{Type: "list", Columns: []string{"index", "value"},
			Rows:  [][]any{{int64(0), "a"}, {int64(1), "b"}, {int64(2), "c"}},
			Total: 3, Done: true, Fingerprint: "fp"},
		{Type: "list", Columns: []string{"index", "value"},
			Rows:  [][]any{{int64(0), "a"}, {int64(1), "x"}, {int64(2), "b"}, {int64(3), "c"}},
			Total: 4, Done: true, Fingerprint: "fp2"},
		{Type: "list", Columns: []string{"index", "value"},
			Rows:  [][]any{{int64(0), "a"}, {int64(1), "b"}, {int64(2), "c"}},
			Total: 3, Done: true, Fingerprint: "fp3"},
	}}
	a, p := redisTestRoot(t, sess)
	a.openKeyTab(p, "db0", "l")
	tb := a.activeKeyTab()
	tt := newRootTester(t, a, 900, 600)
	tt.Frame()
	if !tt.HasText("插入元素") {
		t.Fatalf("list insert button missing: %v", tt.Texts())
	}

	a.keyListBeginInsert(tb)
	tb.listInsertIndex.Set("1")
	tb.listInsertValue.Set("x")
	tb.listInsertMode.Set(0)
	a.keyListInsert(tb, false)
	if len(sess.mutated) != 1 || sess.mutated[0].Op != engine.KeyListInsert ||
		sess.mutated[0].After || sess.mutated[0].Entries[0].Index != 1 {
		t.Fatalf("list insert = %+v", sess.mutated)
	}
	a.keyListDelete(tb, 1, false)
	if len(sess.mutated) != 2 || sess.mutated[1].Op != engine.KeyListDelete ||
		sess.mutated[1].Entries[0].Index != 1 {
		t.Fatalf("list delete = %+v", sess.mutated)
	}

	tb.listDelOpen, tb.listDelIndex = true, 1
	a.tabsChanged()
	tt.Frame()
	if !tt.HasText("删除索引 1 的元素？") {
		t.Fatalf("list delete confirm missing: %v", tt.Texts())
	}

	a.keyListBeginInsert(tb)
	tb.listInsertIndex.Set("99")
	a.keyListInsert(tb, false)
	if len(sess.mutated) != 2 || tb.err != "索引必须是列表范围内的非负整数" {
		t.Fatalf("invalid insert accepted: %+v err=%q", sess.mutated, tb.err)
	}
}

func TestListEditBatchUI(t *testing.T) {
	sess := &fakeKeySession{values: []engine.KeyValue{{
		Type: "list", Columns: []string{"index", "value"},
		Rows:  [][]any{{int64(0), "a"}, {int64(1), "b"}, {int64(2), "c"}},
		Total: 3, Done: true, Fingerprint: "fp",
	}}}
	a, p := redisTestRoot(t, sess)
	a.openKeyTab(p, "db0", "l")
	tb := a.activeKeyTab()
	tt := newRootTester(t, a, 900, 600)
	a.keyBeginEdit(tb)
	if tb.edit == nil {
		t.Fatal("edit mode not entered")
	}
	tt.Frame()
	a.keyToggleDelete(tb, 1)

	// 插到已删除元素旁边要报错。
	a.keyListBeginInsert(tb)
	tb.listInsertIndex.Set("1")
	tb.listInsertValue.Set("bad")
	a.keyListAddPendingInsert(tb)
	if len(tb.edit.inserts) != 0 || tb.err != "不能插入到已标记删除的元素旁边" {
		t.Fatalf("deleted target accepted: %+v err=%q", tb.edit.inserts, tb.err)
	}

	tb.err = ""
	tb.listInsertIndex.Set("2")
	tb.listInsertValue.Set("x")
	tb.listInsertMode.Set(0)
	a.keyListAddPendingInsert(tb)
	if len(tb.edit.inserts) != 1 {
		t.Fatalf("pending inserts = %+v", tb.edit.inserts)
	}
	tt.Frame()
	if !tt.HasText("插入元素 2 之前 → x") {
		t.Fatalf("pending insert row missing: %v", tt.Texts())
	}
	tb.edit.rows[0].value = "A"
	a.keySave(tb, false)
	if len(sess.mutated) != 1 {
		t.Fatalf("mutated = %+v", sess.mutated)
	}
	edit := sess.mutated[0]
	if edit.Op != engine.KeyListApply {
		t.Fatalf("op = %v", edit.Op)
	}
	if len(edit.Sets) != 1 || edit.Sets[0].Index != 0 || edit.Sets[0].Value != "A" {
		t.Fatalf("sets = %+v", edit.Sets)
	}
	if len(edit.Deletes) != 1 || edit.Deletes[0] != 1 {
		t.Fatalf("deletes = %+v", edit.Deletes)
	}
	if len(edit.Inserts) != 1 || edit.Inserts[0].Index != 2 ||
		edit.Inserts[0].Value != "x" || edit.Inserts[0].After {
		t.Fatalf("inserts = %+v", edit.Inserts)
	}
}

func TestStreamGroupsPendingUI(t *testing.T) {
	sess := &fakeKeySession{
		values: []engine.KeyValue{{
			Type: "stream", Columns: []string{"id", "field", "value"},
			Rows: [][]any{{"1-1", "f", "v"}}, Total: 1, Done: true, Fingerprint: "fp",
			StreamLastID: "1-1", StreamGroups: 1,
		}},
		groups: []engine.StreamGroup{{
			Name: "g1", Consumers: 2, Pending: 2, LastDeliveredID: "1-1", Lag: 0,
		}},
		pending: engine.StreamPending{
			Count: 2, MinID: "1-1", MaxID: "1-2",
			Consumers: []engine.StreamPendingConsumer{{Name: "c1", Pending: 2}},
		},
	}
	a, p := redisTestRoot(t, sess)
	a.openKeyTab(p, "db0", "events")
	tb := a.activeKeyTab()
	tt := newRootTester(t, a, 1000, 700)
	tt.Frame()
	if !tt.HasText("g1") || !tt.HasText("消费者 2") || !tt.HasText("待处理 2") {
		t.Fatalf("group row missing: %v", tt.Texts())
	}
	a.keyStreamLoadPending(tb, "g1")
	tt.Frame()
	if !tt.HasText("待处理 2 条（1-1 – 1-2）") || !tt.HasText("c1 · 2") {
		t.Fatalf("pending detail missing: %v", tt.Texts())
	}
}

func TestCreateKeyUI(t *testing.T) {
	sess := &fakeKeySession{}
	a, p := redisTestRoot(t, sess)
	a.openDBTab(p, "db0")
	tb := a.activeDBTab()
	if tb == nil {
		t.Fatal("db tab missing")
	}
	tt := newRootTester(t, a, 1000, 650)
	a.keyCreateBegin(tb)
	tt.Frame()
	if !tt.HasText("创建") {
		t.Fatalf("create form missing: %v", tt.Texts())
	}

	tb.newKey.Set("h1")
	tb.newType.Set("hash")
	tb.newField.Set("f")
	tb.newValue.Set("v")
	a.keyCreateSubmit(tb, p)
	if sess.createdKey != "h1" || len(sess.created) != 1 ||
		sess.created[0].Type != "hash" || sess.created[0].Field != "f" || sess.created[0].Value != "v" {
		t.Fatalf("created = %q %+v", sess.createdKey, sess.created)
	}
	if tb.newOpen {
		t.Fatal("form should close after create")
	}
	if k := a.activeKeyTab(); k == nil || k.key != "h1" {
		t.Fatalf("created key not opened: %+v", k)
	}

	a.keyCreateBegin(tb)
	tb.newKey.Set("z1")
	tb.newType.Set("zset")
	tb.newField.Set("m")
	tb.newScore.Set("1.5")
	a.keyCreateSubmit(tb, p)
	if len(sess.created) != 2 || sess.created[1].Score != 1.5 {
		t.Fatalf("zset create = %+v", sess.created)
	}

	a.keyCreateBegin(tb)
	a.keyCreateSubmit(tb, p)
	if tb.newErr != "键名不能为空" {
		t.Fatalf("empty name err = %q", tb.newErr)
	}

	sess.createErr = engine.ErrKeyExists
	a.keyCreateBegin(tb)
	tb.newKey.Set("dup")
	tb.newType.Set("string")
	tb.newValue.Set("x")
	a.keyCreateSubmit(tb, p)
	if tb.newErr != "键已存在" {
		t.Fatalf("exists err = %q", tb.newErr)
	}
}

func TestRedisRepl(t *testing.T) {
	sess := &fakeKeySession{}
	a, p := redisTestRoot(t, sess)
	a.openDBTab(p, "db0")
	tb := a.activeDBTab()
	tb.replOpen, tb.replActive = true, true
	tt := newRootTester(t, a, 900, 650)
	tt.Frame()
	if !tt.HasText("Redis 控制台") || !tt.HasText(locales.ReplTab()) {
		t.Fatalf("repl pane missing: %v", tt.Texts())
	}

	tb.replInput = "PING"
	a.replRun(tb, p)
	if len(sess.runCalls) != 1 || sess.runCalls[0] != "PING" {
		t.Fatalf("run calls = %+v", sess.runCalls)
	}
	if len(tb.replLines) != 2 || tb.replLines[0].text != "> PING" || tb.replLines[1].text != `"OK"` {
		t.Fatalf("repl lines = %+v", tb.replLines)
	}

	sess.runResult = &engine.QueryResult{IsQuery: true, Columns: []string{"value"}, Rows: [][]any{{int64(7)}}}
	tb.replInput = "INCR k"
	a.replRun(tb, p)
	if got := tb.replLines[len(tb.replLines)-1].text; got != "(integer) 7" {
		t.Fatalf("integer reply = %q", got)
	}

	sess.runResult = nil
	sess.runErr = errors.New("ERR boom")
	tb.replInput = "BAD"
	a.replRun(tb, p)
	if last := tb.replLines[len(tb.replLines)-1]; last.kind != replError || !strings.Contains(last.text, "ERR boom") {
		t.Fatalf("error line = %+v", last)
	}

	tt.Frame()
	if !tt.HasText("> PING") || !tt.HasText(`"OK"`) {
		t.Fatalf("repl output not rendered: %v", tt.Texts())
	}
}

// 多行 bulk string（INFO memory、CLIENT LIST 等）按真实换行渲染，不再显示成一行 \r\n 转义。
func TestRedisReplMultilineOutput(t *testing.T) {
	sess := &fakeKeySession{runResult: &engine.QueryResult{
		IsQuery: true, Columns: []string{"value"},
		Rows: [][]any{{"# Memory\r\nused_memory:1024\r\nused_memory_human:1.00K\r\nmaxmemory:0\r\n"}},
	}}
	a, p := redisTestRoot(t, sess)
	a.openDBTab(p, "db0")
	tb := a.activeDBTab()
	tb.replOpen, tb.replActive = true, true
	tb.replInput = "INFO memory"
	a.replRun(tb, p)

	want := []string{"> INFO memory", "# Memory", "used_memory:1024", "used_memory_human:1.00K", "maxmemory:0"}
	var got []string
	for _, ln := range tb.replLines {
		got = append(got, ln.text)
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("multiline output = %q, want %q", got, want)
	}
	tt := newRootTester(t, a, 900, 650)
	tt.Frame()
	for _, line := range want[1:] {
		if !tt.HasText(line) {
			t.Fatalf("line %q not rendered: %v", line, tt.Texts())
		}
	}

	// 单行字符串仍是 redis-cli 的引号风格。
	sess.runResult = nil
	tb.replInput = "PING"
	a.replRun(tb, p)
	if last := tb.replLines[len(tb.replLines)-1].text; last != `"OK"` {
		t.Fatalf("single-line reply = %q, want quoted OK", last)
	}
}

// REPL 是 DB 页签里的页内标签，不是弹窗：终端按钮打开标签，键标签与 REPL 标签可来回切。
func TestReplTabSwitch(t *testing.T) {
	sess := &fakeKeySession{values: []engine.KeyValue{
		{Type: "string", Columns: []string{"value"}, Rows: [][]any{{"v"}}, Done: true},
	}}
	a, p := redisTestRoot(t, sess)
	a.tree.Schemas[p.ID] = []string{"db0"}
	a.openDBTab(p, "db0")
	a.openKeyTab(p, "db0", "k")
	tb := a.activeDBTab()
	if tb == nil || tb.activeKey != "k" || tb.replOpen {
		t.Fatalf("key tab state = %+v", tb)
	}
	tt := newRootTester(t, a, 900, 650)
	tt.Frame()
	if tt.HasText(locales.ReplTitle()) {
		t.Fatalf("REPL must stay closed until requested: %v", tt.Texts())
	}

	// DB 头的终端按钮打开 REPL 页内标签并切过去。
	if err := tt.Click(locales.ReplOpen()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tb.replOpen || !tb.replActive {
		t.Fatalf("repl tab did not open: open=%v active=%v", tb.replOpen, tb.replActive)
	}
	if !tt.HasText(locales.ReplTitle()) || !tt.HasText(locales.ReplTab()) {
		t.Fatalf("repl pane missing: %v", tt.Texts())
	}

	// 点键标签切回键详情，再点 REPL 标签切回来。
	if err := tt.Click("k"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tb.replActive || tb.activeKey != "k" || !tt.HasText("编辑") {
		t.Fatalf("key tab not activated: replActive=%v activeKey=%q", tb.replActive, tb.activeKey)
	}
	if err := tt.Click(locales.ReplTab()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tb.replActive {
		t.Fatal("REPL tab click did not activate the repl view")
	}

	// 关掉 REPL 标签，右侧回落到键详情。
	if err := tt.Click(locales.KeyTabClose(locales.ReplTab())); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tb.replOpen || tb.replActive {
		t.Fatalf("repl tab did not close: open=%v active=%v", tb.replOpen, tb.replActive)
	}
	if !tt.HasText("编辑") {
		t.Fatalf("key detail must return after closing the repl tab: %v", tt.Texts())
	}
}

func TestRedisReplHistory(t *testing.T) {
	sess := &fakeKeySession{}
	a, p := redisTestRoot(t, sess)
	a.openDBTab(p, "db0")
	tb := a.activeDBTab()
	tb.replOpen, tb.replActive = true, true
	tt := newRootTester(t, a, 900, 650)
	for _, cmd := range []string{"PING", "GET k", "SET k v"} {
		tb.replInput = cmd
		a.replRun(tb, p)
	}
	if len(tb.replHistory) != 3 {
		t.Fatalf("history = %+v", tb.replHistory)
	}

	tt.Frame()
	tt.KeyDown(ui.KeyUp)
	if tb.replInput != "SET k v" {
		t.Fatalf("up 1 = %q", tb.replInput)
	}
	tt.KeyDown(ui.KeyUp)
	tt.KeyDown(ui.KeyUp)
	tt.KeyDown(ui.KeyUp)
	if tb.replInput != "PING" {
		t.Fatalf("up clamp = %q", tb.replInput)
	}
	tt.KeyDown(ui.KeyDown)
	if tb.replInput != "GET k" {
		t.Fatalf("down 1 = %q", tb.replInput)
	}
	tt.KeyDown(ui.KeyDown)
	tt.KeyDown(ui.KeyDown)
	if tb.replInput != "" {
		t.Fatalf("down to draft = %q", tb.replInput)
	}

	// 草稿没有历史前缀匹配：↑ 不跳（shell 的 history-search 语义）。
	tb.replInput = "draft"
	a.replHistoryPrev(tb)
	if tb.replInput != "draft" {
		t.Fatalf("no-match up = %q", tb.replInput)
	}

	tb.replInput = "SET k v"
	a.replRun(tb, p)
	if len(tb.replHistory) != 3 {
		t.Fatalf("consecutive duplicate recorded: %+v", tb.replHistory)
	}
}

func TestRedisReplCompletion(t *testing.T) {
	sess := &fakeKeySession{}
	a, p := redisTestRoot(t, sess)
	a.openDBTab(p, "db0")
	tb := a.activeDBTab()
	tb.replOpen, tb.replActive = true, true
	tt := newRootTester(t, a, 900, 650)
	tt.Frame()

	tb.replInput = "ge"
	tt.KeyDown(ui.KeyTab)
	if tb.replInput != "GET" {
		t.Fatalf("tab 1 = %q", tb.replInput)
	}
	tt.KeyDown(ui.KeyTab)
	if tb.replInput != "GETDEL" {
		t.Fatalf("tab cycle 2 = %q", tb.replInput)
	}
	tt.KeyDown(ui.KeyTab)
	if tb.replInput != "GETEX" {
		t.Fatalf("tab cycle 3 = %q", tb.replInput)
	}
	tt.KeyDown(ui.KeyTab)
	if tb.replInput != "GET" {
		t.Fatalf("tab cycle wrap = %q", tb.replInput)
	}

	tb.replInput = "pi"
	tt.KeyDown(ui.KeyTab)
	if tb.replInput != "PING " {
		t.Fatalf("unique completion = %q", tb.replInput)
	}

	tb.replInput = "config "
	tt.KeyDown(ui.KeyTab)
	if tb.replInput != "CONFIG GET" {
		t.Fatalf("subcommand 1 = %q", tb.replInput)
	}
	tt.KeyDown(ui.KeyTab)
	if tb.replInput != "CONFIG SET" {
		t.Fatalf("subcommand 2 = %q", tb.replInput)
	}
	tt.KeyDown(ui.KeyTab)
	if tb.replInput != "CONFIG GET" {
		t.Fatalf("subcommand wrap = %q", tb.replInput)
	}

	a.setReplInput(tb, "ge")
	tt.Frame()
	if !tt.HasText("Tab： GET  GETDEL  GETEX") {
		t.Fatalf("completion hints missing: %v", tt.Texts())
	}

	tb.replInput = `get "x`
	tt.KeyDown(ui.KeyTab)
	if tb.replInput != `get "x` {
		t.Fatalf("quoted input must not complete: %q", tb.replInput)
	}
}

func TestRedisReplKeyCompletion(t *testing.T) {
	sess := &fakeKeySession{}
	a, p := redisTestRoot(t, sess)
	a.openDBTab(p, "db0")
	tb := a.activeDBTab()
	tb.replOpen, tb.replActive = true, true
	st := a.keyspaceFor(p.ID, "db0")
	for _, key := range []string{"user:1", "user:2", "session:x", "bad key"} {
		st.add(engine.KeyInfo{Key: key, Type: "string"}, ":")
	}
	tt := newRootTester(t, a, 900, 650)
	tt.Frame()

	tb.replInput = "get us"
	tt.KeyDown(ui.KeyTab)
	if tb.replInput != "get user:1" {
		t.Fatalf("key completion = %q", tb.replInput)
	}
	tt.KeyDown(ui.KeyTab)
	if tb.replInput != "get user:2" {
		t.Fatalf("key cycle = %q", tb.replInput)
	}

	tb.replInput = "GET "
	tt.KeyDown(ui.KeyTab)
	if tb.replInput != "GET session:x" {
		t.Fatalf("key completion after space = %q", tb.replInput)
	}

	a.setReplInput(tb, "get us")
	tt.Frame()
	if !tt.HasText("键： user:1  user:2") {
		t.Fatalf("key hints missing: %v", tt.Texts())
	}

	// 带空白的键名不插入补全，避免改变命令行切词。
	tb.replInput = "get bad"
	tt.KeyDown(ui.KeyTab)
	if tb.replInput != "get bad" {
		t.Fatalf("unsafe key completed: %q", tb.replInput)
	}
}

func TestRedisReplHistoryPersist(t *testing.T) {
	sess := &fakeKeySession{}
	a, p := redisTestRoot(t, sess)
	a.replHistory = app.OpenReplHistory(filepath.Join(t.TempDir(), "repl.json"))
	a.openDBTab(p, "db0")
	tb := a.activeDBTab()
	tb.replOpen, tb.replActive = true, true
	for _, cmd := range []string{"PING", "GET k"} {
		tb.replInput = cmd
		a.replRun(tb, p)
	}
	if got := a.replHistory.Load(p.ID, "db0"); len(got) != 2 || got[0] != "PING" {
		t.Fatalf("persisted = %v", got)
	}

	a.closeDBTab(dbTabID(p.ID, "db0"))
	a.openDBTab(p, "db0")
	tb = a.activeDBTab()
	if len(tb.replHistory) != 2 {
		t.Fatalf("reloaded history = %v", tb.replHistory)
	}
	tb.replOpen, tb.replActive = true, true
	tt := newRootTester(t, a, 900, 650)
	tt.Frame()
	tt.KeyDown(ui.KeyUp)
	if tb.replInput != "GET k" {
		t.Fatalf("history after reload = %q", tb.replInput)
	}
}

// REPL 历史像 shell 的 history-search：↑ 只翻以当前输入为前缀的命令，
// 没有匹配就留在原输入，↓ 回到浏览前的草稿；下方显示位置提示。
func TestRedisReplHistoryPrefix(t *testing.T) {
	sess := &fakeKeySession{}
	a, p := redisTestRoot(t, sess)
	a.openDBTab(p, "db0")
	tb := a.activeDBTab()
	tb.replOpen, tb.replActive = true, true
	tt := newRootTester(t, a, 900, 650)
	for _, cmd := range []string{"PING", "GET a", "SET b 1", "get c"} {
		tb.replInput = cmd
		a.replRun(tb, p)
	}
	tt.Frame()

	// 前缀不区分大小写：GE 命中 GET a / get c。
	tb.replInput = "GE"
	tt.KeyDown(ui.KeyUp)
	if tb.replInput != "get c" {
		t.Fatalf("prefix up 1 = %q", tb.replInput)
	}
	tt.KeyDown(ui.KeyUp)
	if tb.replInput != "GET a" {
		t.Fatalf("prefix up 2 = %q", tb.replInput)
	}
	tt.KeyDown(ui.KeyUp)
	if tb.replInput != "GET a" {
		t.Fatalf("prefix up clamp = %q", tb.replInput)
	}
	tt.Frame()
	if !tt.HasText(locales.ReplHistoryHint(1, 2, "GE")) {
		t.Fatalf("history hint missing: %v", tt.Texts())
	}

	// ↓ 回到浏览前的草稿，提示消失。
	tt.KeyDown(ui.KeyDown)
	if tb.replInput != "get c" {
		t.Fatalf("prefix down 1 = %q", tb.replInput)
	}
	tt.KeyDown(ui.KeyDown)
	if tb.replInput != "GE" {
		t.Fatalf("prefix down to draft = %q", tb.replInput)
	}
	tt.Frame()
	if tt.HasText(locales.ReplHistoryHintAll(1, 2)) {
		t.Fatalf("history hint must clear after leaving browsing")
	}

	// 空前缀 = 全量历史，保留原来的线性行为。
	tb.replInput = ""
	tt.KeyDown(ui.KeyUp)
	if tb.replInput != "get c" {
		t.Fatalf("all history up = %q", tb.replInput)
	}

	// 真实打字（信号变化）也要参与前缀过滤：OnChange 把输入同步到 t.replInput。
	a.setReplInput(tb, "")
	tt.Type("GE")
	if tb.replInput != "GE" {
		t.Fatalf("typed input not synced: %q", tb.replInput)
	}
	tt.KeyDown(ui.KeyUp)
	if tb.replInput != "get c" {
		t.Fatalf("typed prefix up = %q", tb.replInput)
	}
}

func TestKeyspaceMatchPattern(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"   ", ""},
		{"aaa", "*aaa*"},
		{"aaa:", "*aaa:*"},
		{"mcp", "*mcp*"},
		{"aaa:*", "aaa:*"},
		{"mcp*", "mcp*"},
		{"*mcp", "*mcp"},
		{" aaa: ", "*aaa:*"},
		{"*", "*"},
		{"a?", "*a?*"},
	}
	for _, c := range cases {
		if got := keyspaceMatchPattern(c.in); got != c.want {
			t.Fatalf("keyspaceMatchPattern(%q)=%q, want %q", c.in, got, c.want)
		}
	}
}

// 搜索输入不含 * 时，实际扫描用的 MATCH 前后都会补 *（包含匹配）；已写 * 的不变。
func TestReloadKeyspaceWrapsWildcard(t *testing.T) {
	sess := &fakeKeySession{}
	a, p := redisTestRoot(t, sess)
	st := a.keyspaceFor(p.ID, "0")
	st.match.Set("mcp")
	a.reloadKeyspace(p, "0")
	if st.applied != "*mcp*" {
		t.Fatalf("applied=%q, want *mcp*", st.applied)
	}
	if sess.lastMatch != "*mcp*" {
		t.Fatalf("scan match=%q, want *mcp*", sess.lastMatch)
	}

	st.match.Set("bbb:*")
	a.reloadKeyspace(p, "0")
	if st.applied != "bbb:*" || sess.lastMatch != "bbb:*" {
		t.Fatalf("显式 * 不应再补: applied=%q scan=%q", st.applied, sess.lastMatch)
	}
}

// 包含匹配搜中间的片段也要能看到深层键：输入 mcp 命中 drug-mcp:quota:qa:used，
// 虚拟文件夹按命中数整棵展开，键直接可见。
func TestKeyspaceContainsMatchRevealsNestedKey(t *testing.T) {
	sess := &fakeKeySession{
		count: 1,
		pages: []engine.KeyScan{{
			Keys: []engine.KeyInfo{{Key: "drug-mcp:quota:qa:used", Type: "string"}},
			Done: true,
		}},
	}
	a, p := redisTestRoot(t, sess)
	a.tree.Schemas[p.ID] = []string{"db3"}
	st := a.keyspaceFor(p.ID, "db3")
	st.match.Set("mcp")
	a.reloadKeyspace(p, "db3")
	if sess.lastMatch != "*mcp*" {
		t.Fatalf("scan match=%q, want *mcp*", sess.lastMatch)
	}
	tt := newTester(t, func() { a.keyspaceBody(p, "db3", 1) }, 500, 600)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("drug-mcp:quota:qa:used") {
		t.Fatalf("contains match must reveal the nested key: %v", tt.Texts())
	}
}

// Redis 键分隔符可配置：默认 ":"，也可按自定义字符拆多级树。
func TestKeyspaceCustomSeparator(t *testing.T) {
	st := newKeyspaceState()
	st.add(engine.KeyInfo{Key: "svc/users/1"}, "/")
	st.add(engine.KeyInfo{Key: "svc/users/2"}, "/")
	if _, ok := st.root.folders["svc"]; !ok {
		t.Fatalf("custom separator did not split: %+v", st.root.folders)
	}
	if len(st.root.folders["svc"].folders) != 1 || st.root.folders["svc"].folders["users"] == nil {
		t.Fatalf("nested folder missing: %+v", st.root.folders["svc"].folders)
	}
	st2 := newKeyspaceState()
	st2.add(engine.KeyInfo{Key: "user:1"}, "")
	if _, ok := st2.root.folders["user"]; !ok {
		t.Fatalf("empty separator should default to ':': %+v", st2.root.folders)
	}
}
