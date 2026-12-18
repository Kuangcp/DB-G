package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"db-g/engine"
	"db-g/locales"
)

func TestKeyspaceLoadMoreScansMultipleRounds(t *testing.T) {
	sess := &fakeKeySession{
		count: 2,
		pages: []engine.KeyScan{
			{Keys: []engine.KeyInfo{{Key: "a", Type: "string"}}, Cursor: "c1"},
			{Cursor: "c2"},
			{Cursor: "c3"},
			{Keys: []engine.KeyInfo{{Key: "b", Type: "string"}}, Done: true},
		},
	}
	a, p := redisTestRoot(t, sess)
	a.tree.Schemas[p.ID] = []string{"db0"}
	tt := newTester(t, func() { a.keyspaceBody(p, "db0", 1) }, 500, 600)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("a") || !tt.HasText("加载更多键") {
		t.Fatalf("initial page missing: %v", tt.Texts())
	}
	if err := tt.Click("加载更多键"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if sess.scanCall != 4 {
		t.Fatalf("one click should scan 3 more rounds, scanCall=%d", sess.scanCall)
	}
	if !tt.HasText("b") {
		t.Fatalf("key found after scanning multiple rounds missing: %v", tt.Texts())
	}
}

func TestKeyspaceRoundStopsAfterTenScans(t *testing.T) {
	pages := []engine.KeyScan{{Keys: []engine.KeyInfo{{Key: "a", Type: "string"}}, Cursor: "c0"}}
	for i := range 12 {
		pages = append(pages, engine.KeyScan{Cursor: "c" + string(rune('1'+i))})
	}
	sess := &fakeKeySession{count: 1, pages: pages}
	a, p := redisTestRoot(t, sess)
	a.tree.Schemas[p.ID] = []string{"db0"}
	tt := newTester(t, func() { a.keyspaceBody(p, "db0", 1) }, 600, 600)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("加载更多键"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if sess.scanCall != 1+keyspaceScanMaxRounds {
		t.Fatalf("one click must stop after %d scans, got %d", keyspaceScanMaxRounds, sess.scanCall)
	}
	if !tt.HasText(locales.KeyspaceRoundEmpty(keyspaceScanMaxRounds)) {
		t.Fatalf("round-empty hint missing: %v", tt.Texts())
	}
	if !tt.HasText("加载更多键") {
		t.Fatalf("load more must remain available: %v", tt.Texts())
	}
}

func TestKeyValueGridSelectCopyPasteAndPreview(t *testing.T) {
	sess := &fakeKeySession{values: []engine.KeyValue{
		{Type: "list", Columns: []string{"index", "value"},
			Rows:  [][]any{{int64(0), "a"}, {int64(1), "b"}},
			Total: 2, Done: true, Fingerprint: "fp"},
		{Type: "list", Columns: []string{"index", "value"},
			Rows:  [][]any{{int64(0), "A2"}, {int64(1), "b"}},
			Total: 2, Done: true, Fingerprint: "fp2"},
	}}
	a, p := redisTestRoot(t, sess)
	a.openKeyTab(p, "db0", "list")
	tb := a.activeKeyTab()
	tt := newRootTester(t, a, 1000, 650)
	tt.Frame()

	// 单击选中 + Ctrl+C 复制单个元素。
	if err := tt.Click("a"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyC)
	tt.Frame()
	if got := tt.Clipboard(); got != "a" {
		t.Fatalf("copy selected cell = %q", got)
	}

	// 双击元素弹出完整内容查看器。
	rect, ok := tt.Find("a")
	if !ok {
		t.Fatalf("cell missing: %v", tt.Texts())
	}
	tt.ClickAt(rect.X+2, rect.Y+2)
	tt.ClickAt(rect.X+2, rect.Y+2)
	tt.Frame()
	tt.Frame()
	if !a.cellView.Open || !tt.HasText("a") || !tt.HasText("复制原文") {
		t.Fatalf("preview missing: open=%v texts=%v", a.cellView.Open, tt.Texts())
	}
	if a.cellView.Title != "value" {
		t.Fatalf("preview title = %q", a.cellView.Title)
	}
	a.setDialogFlag(&a.cellView.Open, false)
	tt.Frame()

	// Ctrl+V 把粘贴内容写回列表元素。
	if err := tt.Click("a"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.SetClipboard("A2")
	tt.Key(ui.Ctrl, ui.KeyV)
	tt.Frame()
	if len(sess.mutated) != 1 {
		t.Fatalf("mutations = %+v", sess.mutated)
	}
	edit := sess.mutated[0]
	if edit.Op != engine.KeyListApply || len(edit.Sets) != 1 ||
		edit.Sets[0].Index != 0 || edit.Sets[0].Value != "A2" {
		t.Fatalf("paste edit = %+v", edit)
	}
	if tb.value == nil || !tt.HasText("A2") {
		t.Fatalf("reloaded list missing A2: texts=%v", tt.Texts())
	}
}

func TestBuildKeyPasteEditAllTypes(t *testing.T) {
	cases := []struct {
		name string
		kv   engine.KeyValue
		rows []int
		cols []int
		grid [][]string
		op   engine.KeyEditOp
		norm func(t *testing.T, e engine.KeyEdit)
	}{
		{
			name: "list",
			kv: engine.KeyValue{Type: "list", Columns: []string{"index", "value"},
				Rows: [][]any{{int64(0), "a"}, {int64(1), "b"}}},
			rows: []int{0, 1}, cols: []int{1}, grid: [][]string{{"a2"}, {"b2"}},
			op: engine.KeyListApply,
			norm: func(t *testing.T, e engine.KeyEdit) {
				if len(e.Sets) != 2 || e.Sets[0].Index != 0 || e.Sets[1].Index != 1 ||
					e.Sets[0].Value != "a2" || e.Sets[1].Value != "b2" {
					t.Fatalf("list sets = %+v", e.Sets)
				}
			},
		},
		{
			name: "hash",
			kv: engine.KeyValue{Type: "hash", Columns: []string{"field", "value"},
				Rows: [][]any{{"f1", "v1"}}},
			rows: []int{0}, cols: []int{1}, grid: [][]string{{"v1x"}},
			op: engine.KeySetEntries,
			norm: func(t *testing.T, e engine.KeyEdit) {
				if len(e.Entries) != 1 || e.Entries[0] != (engine.KeyEntry{Field: "f1", Orig: "f1", Value: "v1x"}) {
					t.Fatalf("hash entries = %+v", e.Entries)
				}
			},
		},
		{
			name: "set",
			kv: engine.KeyValue{Type: "set", Columns: []string{"member"},
				Rows: [][]any{{"m1"}}},
			rows: []int{0}, cols: []int{0}, grid: [][]string{{"m2"}},
			op: engine.KeySetEntries,
			norm: func(t *testing.T, e engine.KeyEdit) {
				if len(e.Entries) != 1 || e.Entries[0] != (engine.KeyEntry{Field: "m2", Orig: "m1"}) {
					t.Fatalf("set entries = %+v", e.Entries)
				}
			},
		},
		{
			name: "zset",
			kv: engine.KeyValue{Type: "zset", Columns: []string{"score", "member"},
				Rows: [][]any{{"1.5", "m1"}}},
			rows: []int{0}, cols: []int{0, 1}, grid: [][]string{{"2.5", "m2"}},
			op: engine.KeySetEntries,
			norm: func(t *testing.T, e engine.KeyEdit) {
				if len(e.Entries) != 1 || e.Entries[0] != (engine.KeyEntry{Field: "m2", Orig: "m1", Score: 2.5}) {
					t.Fatalf("zset entries = %+v", e.Entries)
				}
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			edit, err := buildKeyPasteEdit(&c.kv, c.rows, c.cols, c.grid)
			if err != nil {
				t.Fatal(err)
			}
			if edit.Op != c.op {
				t.Fatalf("op = %v, want %v", edit.Op, c.op)
			}
			c.norm(t, edit)
		})
	}
	// 非法分数与空字段/成员要给出可读错误。
	if _, err := buildKeyPasteEdit(&engine.KeyValue{Type: "zset", Columns: []string{"score", "member"},
		Rows: [][]any{{"1", "m"}}}, []int{0}, []int{0}, [][]string{{"abc"}}); err == nil ||
		!strings.Contains(err.Error(), locales.KeyPasteScoreInvalid("abc")) {
		t.Fatalf("invalid score err = %v", err)
	}
	if _, err := buildKeyPasteEdit(&engine.KeyValue{Type: "hash", Columns: []string{"field", "value"},
		Rows: [][]any{{"f", "v"}}}, []int{0}, []int{0}, [][]string{{""}}); err == nil {
		t.Fatal("empty hash field must fail")
	}
}

func TestKeyValueGridMultiRowCopyPaste(t *testing.T) {
	sess := &fakeKeySession{values: []engine.KeyValue{
		{Type: "list", Columns: []string{"index", "value"},
			Rows:  [][]any{{int64(0), "a"}, {int64(1), "b"}},
			Total: 2, Done: true, Fingerprint: "fp"},
		{Type: "list", Columns: []string{"index", "value"},
			Rows:  [][]any{{int64(0), "x"}, {int64(1), "y"}},
			Total: 2, Done: true, Fingerprint: "fp2"},
	}}
	a, p := redisTestRoot(t, sess)
	a.openKeyTab(p, "db0", "list")
	tt := newRootTester(t, a, 1000, 650)
	tt.Frame()
	if err := tt.Click("a"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ClickWith(ui.Shift, "b"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyC)
	tt.Frame()
	if got := tt.Clipboard(); got != "a\nb" {
		t.Fatalf("multi-row copy = %q", got)
	}
	tt.SetClipboard("x\ny")
	tt.Key(ui.Ctrl, ui.KeyV)
	tt.Frame()
	if len(sess.mutated) != 1 || len(sess.mutated[0].Sets) != 2 {
		t.Fatalf("multi-row paste edit = %+v", sess.mutated)
	}
	if !tt.HasText("x") || !tt.HasText("y") {
		t.Fatalf("reloaded multi-row paste missing: %v", tt.Texts())
	}
}
