package redis

import (
	"context"
	"testing"

	"github.com/redis/go-redis/v9"

	"db-g/engine"
)

func TestScanKeysPagingAndMatch(t *testing.T) {
	s := testSession(t)
	run(t, s, "SET user:1 a")
	run(t, s, "SET user:2 b")
	run(t, s, "SET other c")
	scanner := s
	cursor := ""
	var keys []engine.KeyInfo
	for i := 0; i < 10; i++ {
		page, err := scanner.ScanKeys(context.Background(), "db0", cursor, "user:*", 1)
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, page.Keys...)
		if page.Done {
			break
		}
		cursor = page.Cursor
	}
	if len(keys) != 2 {
		t.Fatalf("keys = %+v", keys)
	}
	names := map[string]bool{}
	for _, k := range keys {
		names[k.Key] = true
		if k.Type != "string" {
			t.Fatalf("type = %q", k.Type)
		}
	}
	if !names["user:1"] || !names["user:2"] || names["other"] {
		t.Fatalf("matched keys = %v", names)
	}
}

// sparseScanClient 只替换 SCAN：其余命令走真实（miniredis）客户端，
// 用来模拟服务端 MATCH 过滤导致连续空页的稀疏键空间。
type sparseScanClient struct {
	redis.UniversalClient
	calls int
	next  func(cursor uint64) ([]string, uint64)
}

func (f *sparseScanClient) Scan(_ context.Context, cursor uint64, _ string, _ int64) *redis.ScanCmd {
	f.calls++
	keys, next := f.next(cursor)
	return redis.NewScanCmdResult(keys, next, nil)
}

func TestScanKeysKeepsScanningThroughEmptyPages(t *testing.T) {
	s := testSession(t)
	run(t, s, "SET drug-mcp:quota:qa:used v")
	client := &sparseScanClient{
		UniversalClient: s.client(),
		next: func(cursor uint64) ([]string, uint64) {
			// 真实 Redis 的 SCAN 每页按桶取样，MATCH 稀疏时会先返回大量空页。
			if cursor < 50 {
				return nil, cursor + 1
			}
			return []string{"drug-mcp:quota:qa:used"}, 0
		},
	}
	page, err := scanOneClient(context.Background(), client, "", "drug-mcp:*", 200)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Keys) != 1 || page.Keys[0].Key != "drug-mcp:quota:qa:used" || page.Keys[0].Type != "string" {
		t.Fatalf("keys = %+v", page.Keys)
	}
	if client.calls != 51 {
		t.Fatalf("scanned %d pages, want 51", client.calls)
	}
}

func TestScanKeysStopsAtKeyspaceEnd(t *testing.T) {
	s := testSession(t)
	client := &sparseScanClient{
		UniversalClient: s.client(),
		next: func(cursor uint64) ([]string, uint64) {
			if cursor < 3 {
				return nil, cursor + 1
			}
			return nil, 0
		},
	}
	page, err := scanOneClient(context.Background(), client, "2", "drug-mcp:*", 200)
	if err != nil {
		t.Fatal(err)
	}
	if !page.Done || len(page.Keys) != 0 {
		t.Fatalf("page = %+v", page)
	}
}

func TestScanKeysResumesWhenBudgetRunsOut(t *testing.T) {
	s := testSession(t)
	client := &sparseScanClient{
		UniversalClient: s.client(),
		next:            func(cursor uint64) ([]string, uint64) { return nil, cursor + 1 },
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	page, err := scanOneClient(ctx, client, "7", "*", 200)
	if err != nil {
		t.Fatal(err)
	}
	if page.Done || len(page.Keys) != 0 || page.Cursor != "7" || client.calls != 0 {
		t.Fatalf("page = %+v calls=%d", page, client.calls)
	}
}

func TestKeyCount(t *testing.T) {
	s := testSession(t)
	run(t, s, "SET a 1")
	run(t, s, "SET b 2")
	n, err := s.KeyCount(context.Background(), "db0")
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("count = %d", n)
	}
}

func TestReadKeyTypes(t *testing.T) {
	s := testSession(t)
	scanner := s
	ctx := context.Background()

	run(t, s, `SET str "hello"`)
	kv, err := scanner.ReadKey(ctx, "db0", "str", "", "", "", 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	if kv.Type != "string" || len(kv.Rows) != 1 || kv.Rows[0][0] != "hello" || !kv.Done {
		t.Fatalf("string = %+v", kv)
	}

	run(t, s, "HSET hash f1 v1 f2 v2")
	kv, err = scanner.ReadKey(ctx, "db0", "hash", "", "", "", 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	if kv.Type != "hash" || len(kv.Columns) != 2 || len(kv.Rows) != 2 || kv.Total != 2 {
		t.Fatalf("hash = %+v", kv)
	}

	run(t, s, "RPUSH list a b c")
	kv, err = scanner.ReadKey(ctx, "db0", "list", "", "", "", 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	if kv.Type != "list" || len(kv.Rows) != 2 || kv.Done || kv.Total != 3 {
		t.Fatalf("list page 1 = %+v", kv)
	}
	kv, err = scanner.ReadKey(ctx, "db0", "list", "", "", "", 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(kv.Rows) != 1 || !kv.Done || kv.Rows[0][0] != int64(2) {
		t.Fatalf("list page 2 = %+v", kv)
	}

	run(t, s, "SADD set a b c")
	kv, err = scanner.ReadKey(ctx, "db0", "set", "", "", "", 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	if kv.Type != "set" || len(kv.Rows) != 3 || kv.Total != 3 {
		t.Fatalf("set = %+v", kv)
	}

	run(t, s, "ZADD zset 1 alice 2.5 bob")
	kv, err = scanner.ReadKey(ctx, "db0", "zset", "", "", "", 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	if kv.Type != "zset" || len(kv.Rows) != 2 || kv.Columns[0] != "score" || kv.Total != 2 {
		t.Fatalf("zset = %+v", kv)
	}
	if kv.Rows[0][1] != "alice" || kv.Rows[1][0] != "2.5" {
		t.Fatalf("zset rows = %+v", kv.Rows)
	}

	run(t, s, "XADD stream * field value")
	kv, err = scanner.ReadKey(ctx, "db0", "stream", "", "", "", 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	if kv.Type != "stream" || len(kv.Rows) != 1 || len(kv.Columns) != 3 {
		t.Fatalf("stream = %+v", kv)
	}
}

func TestReadKeyMissing(t *testing.T) {
	s := testSession(t)
	kv, err := s.ReadKey(context.Background(), "db0", "nope", "", "", "", 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	if kv.Type != "none" || !kv.Done || len(kv.Rows) != 0 {
		t.Fatalf("missing key = %+v", kv)
	}
}

func TestScanTokenRoundTrip(t *testing.T) {
	tok := encodeScanToken(2, 42, "abcd1234")
	idx, cur, restarted := decodeScanToken(tok, "abcd1234", 4)
	if idx != 2 || cur != 42 || restarted {
		t.Fatalf("decode = %d %d %v", idx, cur, restarted)
	}
	idx, cur, restarted = decodeScanToken(tok, "ffffffff", 4)
	if idx != 0 || cur != 0 || !restarted {
		t.Fatalf("topology change = %d %d %v", idx, cur, restarted)
	}
	if idx, cur, restarted := decodeScanToken("", "abcd1234", 4); idx != 0 || cur != 0 || restarted {
		t.Fatalf("empty token = %d %d %v", idx, cur, restarted)
	}
}

func TestReadStreamBackward(t *testing.T) {
	s := testSession(t)
	for _, v := range []string{"0", "1", "2", "3", "4"} {
		run(t, s, "XADD st * f "+v)
	}
	ctx := context.Background()

	first, err := s.ReadKey(ctx, "db0", "st", "", "", "", 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Rows) != 2 || first.HasBefore || first.Done || first.After == "" || first.Before == "" {
		t.Fatalf("first page = %+v", first)
	}
	second, err := s.ReadKey(ctx, "db0", "st", "", first.After, "", 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Rows) != 2 || !second.HasBefore || second.Done {
		t.Fatalf("second page = %+v", second)
	}
	back, err := s.ReadKey(ctx, "db0", "st", "", "", second.Before, 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(back.Rows) != 2 || back.HasBefore {
		t.Fatalf("back page = %+v", back)
	}
	if back.Rows[0][0] != first.Rows[0][0] || back.Rows[1][0] != first.Rows[1][0] {
		t.Fatalf("back ids = %+v, want %+v", back.Rows, first.Rows)
	}
	if got := run(t, s, "XLEN st").Rows[0][0]; got != int64(5) {
		t.Fatalf("xlen = %v", got)
	}
}

func TestStreamGroupsAndPending(t *testing.T) {
	s := testSession(t)
	ctx := context.Background()
	run(t, s, "XADD st * f v")
	run(t, s, "XGROUP CREATE st g 0")
	run(t, s, "XREADGROUP GROUP g c COUNT 1 STREAMS st >")

	groups, err := s.StreamGroups(ctx, "db0", "st")
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || groups[0].Name != "g" || groups[0].Pending != 1 || groups[0].Consumers != 1 {
		t.Fatalf("groups = %+v", groups)
	}
	if groups[0].LastDeliveredID == "" {
		t.Fatalf("last delivered id missing: %+v", groups[0])
	}

	p, err := s.StreamPending(ctx, "db0", "st", "g")
	if err != nil {
		t.Fatal(err)
	}
	if p.Count != 1 || p.MinID == "" || p.MaxID == "" {
		t.Fatalf("pending = %+v", p)
	}
	if len(p.Consumers) != 1 || p.Consumers[0].Name != "c" || p.Consumers[0].Pending != 1 {
		t.Fatalf("pending consumers = %+v", p.Consumers)
	}
}
