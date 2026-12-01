package ui

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
)

type fakeKeySession struct {
	pages    []engine.KeyScan
	count    int64
	values   []engine.KeyValue
	scanCall int
	readCall int
	lastRead struct {
		key    string
		cursor string
		after  string
		offset int
	}
	mutated []engine.KeyEdit
	deleted []string
	renamed [][2]string
	editErr error
}

func (f *fakeKeySession) Open(context.Context) error { return nil }
func (f *fakeKeySession) Close() error               { return nil }
func (f *fakeKeySession) Caps() engine.Capabilities {
	return engine.CapKeys | engine.CapKeyEdit
}
func (f *fakeKeySession) RunStatement(context.Context, string) (*engine.QueryResult, error) {
	return &engine.QueryResult{IsQuery: true, Columns: []string{"value"}, Rows: [][]any{{"OK"}}}, nil
}

func (f *fakeKeySession) ScanKeys(_ context.Context, _ string, cursor, match string, count int) (engine.KeyScan, error) {
	if f.scanCall >= len(f.pages) {
		return engine.KeyScan{Done: true}, nil
	}
	page := f.pages[f.scanCall]
	f.scanCall++
	return page, nil
}

func (f *fakeKeySession) KeyCount(context.Context, string) (int64, error) { return f.count, nil }

func (f *fakeKeySession) ReadKey(_ context.Context, _ string, key, cursor, after string, offset, limit int) (*engine.KeyValue, error) {
	f.lastRead.key, f.lastRead.cursor, f.lastRead.after, f.lastRead.offset = key, cursor, after, offset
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
	a.tree.Expand[p.ID] = true
	a.tree.Schemas[p.ID] = []string{"db0"}
	tt := ui.NewTester(rootView(a), 1200, 700)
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
	tt := ui.NewTester(func(c *ui.Context) { a.keyspaceBody(c, p, "db0", 1) }, 500, 600)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("user/") || !tt.HasText("other") {
		t.Fatalf("keyspace rows missing: %v", tt.Texts())
	}
	if !tt.HasText("约 3 个键") {
		t.Fatalf("key count missing: %v", tt.Texts())
	}
	if err := tt.Click("user/"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("1") || !tt.HasText("2") {
		t.Fatalf("expanded folder keys missing: %v", tt.Texts())
	}
	if len(a.tree.Keyspace[p.ID+"|db0"].keys) != 3 {
		t.Fatalf("keys = %+v", a.tree.Keyspace[p.ID+"|db0"].keys)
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
	tt := ui.NewTester(func(c *ui.Context) { a.keyspaceBody(c, p, "db0", 1) }, 500, 600)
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
	tt := ui.NewTester(rootView(a), 900, 600)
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
	tt := ui.NewTester(rootView(a), 900, 600)
	tt.Frame()
	if err := tt.Click("编辑"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tb.edit == nil {
		t.Fatal("edit mode not entered")
	}
	tb.edit.value = "new"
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
	tt := ui.NewTester(rootView(a), 1100, 700)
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

func TestKeyTTLAndRenameUI(t *testing.T) {
	sess := &fakeKeySession{values: []engine.KeyValue{
		{Type: "string", Columns: []string{"value"}, Rows: [][]any{{"v"}}, Total: 1, Done: true, Fingerprint: "fp"},
		{Type: "string", Columns: []string{"value"}, Rows: [][]any{{"v"}}, Total: 1, Done: true, Fingerprint: "fp2"},
		{Type: "string", Columns: []string{"value"}, Rows: [][]any{{"v"}}, Total: 1, Done: true, Fingerprint: "fp3"},
	}}
	a, p := redisTestRoot(t, sess)
	a.openKeyTab(p, "db0", "k")
	tb := a.activeKeyTab()
	tt := ui.NewTester(rootView(a), 900, 600)
	tt.Frame()
	if err := tt.Click("TTL"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tb.ttlText = "60"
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
	tb.renameText = "k2"
	if err := tt.Click("应用"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(sess.renamed) != 1 || sess.renamed[0][1] != "k2" {
		t.Fatalf("renamed = %+v", sess.renamed)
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
	tt := ui.NewTester(rootView(a), 900, 600)
	tt.Frame()
	if err := tt.Click("编辑"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tb.edit.value = "new"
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
	tt := ui.NewTester(rootView(a), 900, 600)
	tt.Frame()
	if !tt.HasText("greeting") || !tt.HasText("string") {
		t.Fatalf("string key header missing: %v", tt.Texts())
	}
	if tb == nil || tb.stringView == nil || tb.stringView.Buffer.String() != "hello" {
		t.Fatalf("string value = %+v", tb)
	}
}
