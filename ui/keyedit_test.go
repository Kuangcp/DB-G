package ui

import (
	"testing"

	"db-g/engine"
	"db-g/locales"
)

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
