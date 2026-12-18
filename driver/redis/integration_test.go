package redis

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"db-g/engine"
)

// 真实 Redis 集成测试默认不运行。手动执行：
//
//	DBG_REDIS_INTEGRATION=1 CGO_ENABLED=0 go test ./driver/redis \
//	  -run '^TestRedisStandaloneIntegration$' -count=1 -v
//
// 默认连接 127.0.0.1:6667 的 db2；可用环境变量覆盖：
//
//	DBG_REDIS_HOST     默认 127.0.0.1
//	DBG_REDIS_PORT     默认 6667
//	DBG_REDIS_PROTOCOL 默认 standalone
//	DBG_REDIS_DB       默认 2
//	DBG_REDIS_USER
//	DBG_REDIS_PASSWORD
//
// 测试只创建/清理 dbg:it:<时间戳>: 前缀下的键，不会 FLUSHDB。
const redisIntegrationGate = "DBG_REDIS_INTEGRATION"

func redisIntegrationProfile(t *testing.T) (engine.Profile, string) {
	t.Helper()
	if os.Getenv(redisIntegrationGate) != "1" {
		t.Skipf("set %s=1 with DBG_REDIS_* to run against a real Redis", redisIntegrationGate)
	}
	host := envText("DBG_REDIS_HOST", "127.0.0.1")
	port := 6667
	if v := strings.TrimSpace(os.Getenv("DBG_REDIS_PORT")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 || n > 65535 {
			t.Fatalf("DBG_REDIS_PORT = %q: want 1-65535", v)
		}
		port = n
	}
	db := strings.TrimPrefix(strings.ToLower(envText("DBG_REDIS_DB", "2")), "db")
	protocol := envText("DBG_REDIS_PROTOCOL", "standalone")
	profile := engine.Profile{
		Kind:     "redis",
		Name:     "redis-integration",
		Host:     host,
		Port:     port,
		User:     os.Getenv("DBG_REDIS_USER"),
		Password: os.Getenv("DBG_REDIS_PASSWORD"),
		Database: db,
		Protocol: protocol,
	}
	return profile, "db" + db
}

func envText(name, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return fallback
}

func openRedisIntegration(t *testing.T) (engine.Session, string) {
	t.Helper()
	profile, dbName := redisIntegrationProfile(t)
	sess, err := engine.Open(profile)
	if err != nil {
		t.Fatalf("open redis %s:%d: %v", profile.Host, profile.Port, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := sess.Open(ctx); err != nil {
		t.Fatalf("connect redis %s:%d: %v", profile.Host, profile.Port, err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	switcher, ok := sess.(engine.SchemaSwitcher)
	if !ok {
		t.Fatal("redis session does not support schema switching")
	}
	if err := switcher.UseSchema(ctx, dbName); err != nil {
		t.Fatalf("select %s: %v", dbName, err)
	}
	return sess, dbName
}

// scanIntegrationKeys 用与 UI 相同的方式分页收集匹配键。
func scanIntegrationKeys(ctx context.Context, scanner engine.KeyScanner, database, match string) ([]engine.KeyInfo, error) {
	var out []engine.KeyInfo
	cursor := ""
	for range 50 {
		page, err := scanner.ScanKeys(ctx, database, cursor, match, 200)
		if err != nil {
			return nil, err
		}
		out = append(out, page.Keys...)
		if page.Done {
			return out, nil
		}
		if page.Cursor == cursor && cursor != "" {
			return nil, fmt.Errorf("SCAN cursor did not advance: %q", cursor)
		}
		cursor = page.Cursor
	}
	return nil, errors.New("SCAN did not finish after 50 rounds")
}

func execIntegration(t *testing.T, sess engine.Session, command string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := sess.RunStatement(ctx, command); err != nil {
		t.Fatalf("%s: %v", command, err)
	}
}

func TestRedisStandaloneIntegration(t *testing.T) {
	sess, database := openRedisIntegration(t)
	scanner, ok := sess.(engine.KeyScanner)
	if !ok {
		t.Fatal("redis session does not implement engine.KeyScanner")
	}
	prefix := fmt.Sprintf("dbg:it:%d:", time.Now().UnixNano())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		found, err := scanIntegrationKeys(ctx, scanner, database, prefix+"*")
		if err != nil || len(found) == 0 {
			return
		}
		parts := []string{"DEL"}
		for _, k := range found {
			parts = append(parts, k.Key)
		}
		_, _ = sess.RunStatement(ctx, strings.Join(parts, " "))
	})

	keys := map[string]string{
		"string": prefix + "string",
		"hash":   prefix + "hash",
		"list":   prefix + "list",
		"set":    prefix + "set",
		"zset":   prefix + "zset",
		"stream": prefix + "stream",
	}
	commands := []string{
		`SET ` + keys["string"] + ` hello`,
		`HSET ` + keys["hash"] + ` f1 v1 f2 v2`,
		`RPUSH ` + keys["list"] + ` a b c`,
		`SADD ` + keys["set"] + ` m1 m2`,
		`ZADD ` + keys["zset"] + ` 1 one 2 two`,
		`XADD ` + keys["stream"] + ` * field1 value1`,
		`EXPIRE ` + keys["string"] + ` 600`,
	}
	for _, command := range commands {
		execIntegration(t, sess, command)
	}

	t.Run("scan", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		found, err := scanIntegrationKeys(ctx, scanner, database, prefix+"*")
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]string{}
		for _, k := range found {
			got[k.Key] = k.Type
		}
		for typ, key := range keys {
			if got[key] != typ {
				t.Errorf("%s type = %q, want %q (all keys: %v)", key, got[key], typ, got)
			}
		}
		if len(found) != len(keys) {
			t.Errorf("matched %d keys, want %d: %v", len(found), len(keys), got)
		}
	})

	t.Run("key count", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		n, err := scanner.KeyCount(ctx, database)
		if err != nil {
			t.Fatal(err)
		}
		if n < int64(len(keys)) {
			t.Fatalf("DBSIZE = %d, want at least %d", n, len(keys))
		}
	})

	cases := []struct {
		name    string
		key     string
		typ     string
		total   int64
		expires bool
	}{
		{name: "string", key: keys["string"], typ: "string", total: 5, expires: true},
		{name: "hash", key: keys["hash"], typ: "hash", total: 2},
		{name: "list", key: keys["list"], typ: "list", total: 3},
		{name: "set", key: keys["set"], typ: "set", total: 2},
		{name: "zset", key: keys["zset"], typ: "zset", total: 2},
		{name: "stream", key: keys["stream"], typ: "stream", total: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			kv, err := scanner.ReadKey(ctx, database, tc.key, "", "", "", 0, 200)
			if err != nil {
				t.Fatal(err)
			}
			if kv.Unsupported {
				t.Fatalf("%s reported unsupported", tc.typ)
			}
			if kv.Type != tc.typ {
				t.Fatalf("type = %q, want %q", kv.Type, tc.typ)
			}
			if kv.Total != tc.total {
				t.Fatalf("total = %d, want %d", kv.Total, tc.total)
			}
			if len(kv.Rows) == 0 {
				t.Fatalf("%s has no rows", tc.typ)
			}
			if tc.expires != (kv.TTL > 0) {
				t.Fatalf("TTL = %v, want expiring = %v", kv.TTL, tc.expires)
			}
		})
	}

	t.Run("keyspace stats", func(t *testing.T) {
		statter, ok := sess.(engine.KeyspaceStatter)
		if !ok {
			t.Fatal("redis session does not implement engine.KeyspaceStatter")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		stats, err := statter.KeyspaceStats(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var stat *engine.KeyspaceStat
		for i := range stats {
			if stats[i].Database == database {
				stat = &stats[i]
				break
			}
		}
		if stat == nil {
			t.Fatalf("%s missing from INFO keyspace: %+v", database, stats)
		}
		if stat.Keys < int64(len(keys)) {
			t.Fatalf("%s keys = %d, want at least %d", database, stat.Keys, len(keys))
		}
		if stat.Expires < 1 {
			t.Fatalf("%s expires = %d, want at least 1", database, stat.Expires)
		}
		// Redis 的 avg_ttl 是采样值，真实实例可能返回 0；TTL 本身由 ReadKey 用例验证。
	})
}
