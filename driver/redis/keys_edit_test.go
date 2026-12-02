package redis

import (
	"context"
	"errors"
	"testing"
	"time"

	"db-g/engine"
)

func readKey(t *testing.T, s *session, key string) *engine.KeyValue {
	t.Helper()
	kv, err := s.ReadKey(context.Background(), "db0", key, "", "", "", 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	if kv.Fingerprint == "" {
		t.Fatalf("missing fingerprint for %q", key)
	}
	return kv
}

func TestEditStringKeepsTTLAndChecksFingerprint(t *testing.T) {
	s := testSession(t)
	run(t, s, "SET k old")
	run(t, s, "PEXPIRE k 60000")
	kv := readKey(t, s, "k")
	if err := s.EditKey(context.Background(), "db0", "k", engine.KeyEdit{
		Op: engine.KeyReplaceValue, Value: "new", Expect: kv.Fingerprint,
	}); err != nil {
		t.Fatal(err)
	}
	if got := run(t, s, "GET k").Rows[0][0]; got != "new" {
		t.Fatalf("value = %v", got)
	}
	if ttl := s.client().TTL(context.Background(), "k").Val(); ttl <= 0 {
		t.Fatalf("TTL not preserved: %v", ttl)
	}

	run(t, s, "SET k external")
	if err := s.EditKey(context.Background(), "db0", "k", engine.KeyEdit{
		Op: engine.KeyReplaceValue, Value: "mine", Expect: kv.Fingerprint,
	}); !errors.Is(err, engine.ErrKeyChanged) {
		t.Fatalf("expected key changed, got %v", err)
	}
	if err := s.EditKey(context.Background(), "db0", "k", engine.KeyEdit{
		Op: engine.KeyReplaceValue, Value: "mine", Expect: kv.Fingerprint, Force: true,
	}); err != nil {
		t.Fatal(err)
	}
	if got := run(t, s, "GET k").Rows[0][0]; got != "mine" {
		t.Fatalf("forced value = %v", got)
	}
}

func TestEditHashRenameAddDelete(t *testing.T) {
	s := testSession(t)
	run(t, s, "HSET h f1 v1 f2 v2")
	kv := readKey(t, s, "h")
	err := s.EditKey(context.Background(), "db0", "h", engine.KeyEdit{
		Op: engine.KeySetEntries,
		Entries: []engine.KeyEntry{
			{Orig: "f1", Field: "f1x", Value: "v1x"},
			{Field: "f3", Value: "v3"},
			{Orig: "f2", Field: "f2", Value: "v2b"},
		},
		Expect: kv.Fingerprint,
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.client().HGetAll(context.Background(), "h").Result()
	if err != nil {
		t.Fatal(err)
	}
	if got["f1x"] != "v1x" || got["f2"] != "v2b" || got["f3"] != "v3" {
		t.Fatalf("hash = %v", got)
	}
	if _, ok := got["f1"]; ok {
		t.Fatalf("old field still present: %v", got)
	}

	kv = readKey(t, s, "h")
	if err := s.EditKey(context.Background(), "db0", "h", engine.KeyEdit{
		Op: engine.KeyDeleteEntries, Entries: []engine.KeyEntry{{Field: "f3"}}, Expect: kv.Fingerprint,
	}); err != nil {
		t.Fatal(err)
	}
	if n := s.client().HLen(context.Background(), "h").Val(); n != 2 {
		t.Fatalf("hlen = %d", n)
	}
}

func TestEditSetZsetAndList(t *testing.T) {
	s := testSession(t)
	ctx := context.Background()

	run(t, s, "SADD st a b")
	kv := readKey(t, s, "st")
	if err := s.EditKey(ctx, "db0", "st", engine.KeyEdit{
		Op: engine.KeySetEntries,
		Entries: []engine.KeyEntry{
			{Orig: "a", Field: "a2"},
			{Field: "c"},
		},
		Expect: kv.Fingerprint,
	}); err != nil {
		t.Fatal(err)
	}
	if !s.client().SIsMember(ctx, "st", "a2").Val() || !s.client().SIsMember(ctx, "st", "c").Val() {
		t.Fatal("set edits missing")
	}
	kv = readKey(t, s, "st")
	if err := s.EditKey(ctx, "db0", "st", engine.KeyEdit{
		Op: engine.KeyDeleteEntries, Entries: []engine.KeyEntry{{Field: "b"}}, Expect: kv.Fingerprint,
	}); err != nil {
		t.Fatal(err)
	}
	if s.client().SIsMember(ctx, "st", "b").Val() {
		t.Fatal("set member not deleted")
	}

	run(t, s, "ZADD z 1 a 2 b")
	kv = readKey(t, s, "z")
	if err := s.EditKey(ctx, "db0", "z", engine.KeyEdit{
		Op: engine.KeySetEntries,
		Entries: []engine.KeyEntry{
			{Orig: "a", Field: "a2", Score: 1.5},
			{Field: "c", Score: 3},
		},
		Expect: kv.Fingerprint,
	}); err != nil {
		t.Fatal(err)
	}
	if score := s.client().ZScore(ctx, "z", "a2").Val(); score != 1.5 {
		t.Fatalf("zset score = %v", score)
	}

	run(t, s, "RPUSH l a b")
	kv = readKey(t, s, "l")
	if err := s.EditKey(ctx, "db0", "l", engine.KeyEdit{
		Op: engine.KeyListSet, Entries: []engine.KeyEntry{{Index: 1, Value: "B"}}, Expect: kv.Fingerprint,
	}); err != nil {
		t.Fatal(err)
	}
	if got := s.client().LIndex(ctx, "l", 1).Val(); got != "B" {
		t.Fatalf("list value = %v", got)
	}
	kv = readKey(t, s, "l")
	if err := s.EditKey(ctx, "db0", "l", engine.KeyEdit{
		Op: engine.KeyListPush, Entries: []engine.KeyEntry{{Value: "c"}}, Expect: kv.Fingerprint,
	}); err != nil {
		t.Fatal(err)
	}
	if got := s.client().LLen(ctx, "l").Val(); got != 3 {
		t.Fatalf("llen = %d", got)
	}
}

func TestEditTTLDeleteRename(t *testing.T) {
	s := testSession(t)
	ctx := context.Background()
	run(t, s, "SET k v")
	kv := readKey(t, s, "k")
	if err := s.EditKey(ctx, "db0", "k", engine.KeyEdit{
		Op: engine.KeyExpire, TTL: time.Minute, Expect: kv.Fingerprint,
	}); err != nil {
		t.Fatal(err)
	}
	if ttl := s.client().TTL(ctx, "k").Val(); ttl <= 0 {
		t.Fatalf("ttl = %v", ttl)
	}
	kv = readKey(t, s, "k")
	if err := s.EditKey(ctx, "db0", "k", engine.KeyEdit{
		Op: engine.KeyExpire, Expect: kv.Fingerprint,
	}); err != nil {
		t.Fatal(err)
	}
	if ttl := s.client().TTL(ctx, "k").Val(); ttl >= 0 {
		t.Fatalf("ttl after persist = %v", ttl)
	}

	kv = readKey(t, s, "k")
	if err := s.RenameKey(ctx, "db0", "k", "k2", kv.Fingerprint, false); err != nil {
		t.Fatal(err)
	}
	if got := run(t, s, "GET k2").Rows[0][0]; got != "v" {
		t.Fatalf("renamed value = %v", got)
	}
	kv2 := readKey(t, s, "k2")
	if err := s.DeleteKey(ctx, "db0", "k2", kv2.Fingerprint, false); err != nil {
		t.Fatal(err)
	}
	if got := run(t, s, "GET k2").Rows[0][0]; got != nil {
		t.Fatalf("deleted key value = %v", got)
	}
}

func TestEditStreamAddDelete(t *testing.T) {
	s := testSession(t)
	ctx := context.Background()
	run(t, s, "XADD stream * f1 v1")
	kv := readKey(t, s, "stream")
	if kv.Type != "stream" || kv.Total != 1 {
		t.Fatalf("initial stream = %+v", kv)
	}

	// 自动生成 ID 追加一条，字段顺序按 Entries。
	if err := s.EditKey(ctx, "db0", "stream", engine.KeyEdit{
		Op: engine.KeyStreamAdd,
		Entries: []engine.KeyEntry{
			{Field: "f2", Value: "v2"},
			{Field: "f3", Value: "v3"},
		},
		Expect: kv.Fingerprint,
	}); err != nil {
		t.Fatal(err)
	}
	msgs, err := s.client().XRange(ctx, "stream", "-", "+").Result()
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 2 || msgs[1].Values["f2"] != "v2" || msgs[1].Values["f3"] != "v3" {
		t.Fatalf("entries = %+v", msgs)
	}

	// 删除最后一条；指纹过期时提示冲突，强制删除成功。
	lastID := msgs[len(msgs)-1].ID
	kv = readKey(t, s, "stream")
	if err := s.EditKey(ctx, "db0", "stream", engine.KeyEdit{
		Op: engine.KeyStreamDelete, IDs: []string{lastID}, Expect: "stale",
	}); !errors.Is(err, engine.ErrKeyChanged) {
		t.Fatalf("expected key changed, got %v", err)
	}
	if err := s.EditKey(ctx, "db0", "stream", engine.KeyEdit{
		Op: engine.KeyStreamDelete, IDs: []string{lastID}, Expect: kv.Fingerprint,
	}); err != nil {
		t.Fatal(err)
	}
	kv = readKey(t, s, "stream")
	if kv.Total != 1 || len(kv.Rows) != 1 {
		t.Fatalf("after delete = %+v", kv)
	}
}

func TestEditListDeleteInsert(t *testing.T) {
	s := testSession(t)
	ctx := context.Background()
	run(t, s, "RPUSH l a b c")

	kv := readKey(t, s, "l")
	if err := s.EditKey(ctx, "db0", "l", engine.KeyEdit{
		Op: engine.KeyListDelete, Entries: []engine.KeyEntry{{Index: 1}}, Expect: kv.Fingerprint,
	}); err != nil {
		t.Fatal(err)
	}
	if got := s.client().LRange(ctx, "l", 0, -1).Val(); len(got) != 2 || got[0] != "a" || got[1] != "c" {
		t.Fatalf("after delete = %v", got)
	}

	kv = readKey(t, s, "l")
	if err := s.EditKey(ctx, "db0", "l", engine.KeyEdit{
		Op: engine.KeyListInsert, Entries: []engine.KeyEntry{{Index: 0, Value: "x"}}, Expect: kv.Fingerprint,
	}); err != nil {
		t.Fatal(err)
	}
	if got := s.client().LRange(ctx, "l", 0, -1).Val(); len(got) != 3 || got[0] != "x" || got[1] != "a" {
		t.Fatalf("after insert before = %v", got)
	}

	kv = readKey(t, s, "l")
	if err := s.EditKey(ctx, "db0", "l", engine.KeyEdit{
		Op: engine.KeyListInsert, After: true,
		Entries: []engine.KeyEntry{{Index: 2, Value: "y"}}, Expect: kv.Fingerprint,
	}); err != nil {
		t.Fatal(err)
	}
	if got := s.client().LRange(ctx, "l", 0, -1).Val(); len(got) != 4 || got[3] != "y" {
		t.Fatalf("after insert after = %v", got)
	}

	kv = readKey(t, s, "l")
	if err := s.EditKey(ctx, "db0", "l", engine.KeyEdit{
		Op: engine.KeyListDelete, Entries: []engine.KeyEntry{{Index: 99}}, Expect: kv.Fingerprint,
	}); err == nil {
		t.Fatal("out-of-range delete must fail")
	}
}

func TestEditListApplyBatch(t *testing.T) {
	s := testSession(t)
	ctx := context.Background()

	// 重复值：必须按索引定位，而不是 LINSERT 的第一个匹配值。
	run(t, s, "RPUSH dup a b b c")
	kv := readKey(t, s, "dup")
	if err := s.EditKey(ctx, "db0", "dup", engine.KeyEdit{
		Op: engine.KeyListInsert, Entries: []engine.KeyEntry{{Index: 2, Value: "x"}},
		Expect: kv.Fingerprint,
	}); err != nil {
		t.Fatal(err)
	}
	if got := s.client().LRange(ctx, "dup", 0, -1).Val(); len(got) != 5 || got[2] != "x" || got[3] != "b" {
		t.Fatalf("duplicate insert = %v", got)
	}

	run(t, s, "RPUSH l a b b c")
	kv = readKey(t, s, "l")
	if err := s.EditKey(ctx, "db0", "l", engine.KeyEdit{
		Op:      engine.KeyListApply,
		Sets:    []engine.ListSet{{Index: 0, Value: "A"}},
		Deletes: []int64{2},
		Inserts: []engine.ListInsertion{
			{Index: 3, Value: "x"},
			{Index: 1, Value: "y", After: true},
		},
		Expect: kv.Fingerprint,
	}); err != nil {
		t.Fatal(err)
	}
	if got := s.client().LRange(ctx, "l", 0, -1).Val(); len(got) != 5 ||
		got[0] != "A" || got[1] != "b" || got[2] != "y" || got[3] != "x" || got[4] != "c" {
		t.Fatalf("batch apply = %v", got)
	}

	// 同一位置的多条插入保持用户顺序。
	run(t, s, "RPUSH one p")
	kv = readKey(t, s, "one")
	if err := s.EditKey(ctx, "db0", "one", engine.KeyEdit{
		Op: engine.KeyListApply,
		Inserts: []engine.ListInsertion{
			{Index: 0, Value: "b1"},
			{Index: 0, Value: "b2"},
			{Index: 0, Value: "a1", After: true},
			{Index: 0, Value: "a2", After: true},
		},
		Expect: kv.Fingerprint,
	}); err != nil {
		t.Fatal(err)
	}
	if got := s.client().LRange(ctx, "one", 0, -1).Val(); len(got) != 5 ||
		got[0] != "b1" || got[1] != "b2" || got[2] != "p" || got[3] != "a1" || got[4] != "a2" {
		t.Fatalf("same-index inserts = %v", got)
	}

	kv = readKey(t, s, "one")
	if err := s.EditKey(ctx, "db0", "one", engine.KeyEdit{
		Op: engine.KeyListApply, Inserts: []engine.ListInsertion{{Index: 99, Value: "z"}},
		Expect: kv.Fingerprint,
	}); err == nil {
		t.Fatal("out-of-range batch insert must fail")
	}
}

func TestCreateKey(t *testing.T) {
	s := testSession(t)
	ctx := context.Background()
	cases := []struct {
		key    string
		create engine.KeyCreate
		typ    string
	}{
		{"s", engine.KeyCreate{Type: "string", Value: "v"}, "string"},
		{"h", engine.KeyCreate{Type: "hash", Field: "f", Value: "v"}, "hash"},
		{"l", engine.KeyCreate{Type: "list", Value: "v"}, "list"},
		{"set", engine.KeyCreate{Type: "set", Value: "m"}, "set"},
		{"z", engine.KeyCreate{Type: "zset", Field: "m", Score: 1.5}, "zset"},
		{"st", engine.KeyCreate{Type: "stream", Field: "f", Value: "v"}, "stream"},
	}
	for _, tc := range cases {
		if err := s.CreateKey(ctx, "db0", tc.key, tc.create); err != nil {
			t.Fatalf("create %s: %v", tc.key, err)
		}
		kv := readKey(t, s, tc.key)
		if kv.Type != tc.typ || len(kv.Rows) != 1 {
			t.Fatalf("created %s = %+v", tc.key, kv)
		}
	}

	if err := s.CreateKey(ctx, "db0", "s", engine.KeyCreate{Type: "string", Value: "x"}); !errors.Is(err, engine.ErrKeyExists) {
		t.Fatalf("duplicate create = %v", err)
	}
	if got := s.client().Get(ctx, "s").Val(); got != "v" {
		t.Fatalf("existing key overwritten: %q", got)
	}
}
