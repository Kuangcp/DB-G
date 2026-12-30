package ui

import (
	"context"
	"fmt"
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
