package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"db-g/engine"
	"db-g/locales"
)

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
