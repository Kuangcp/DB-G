package redis

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/redis/go-redis/v9"

	"db-g/engine"
)

const (
	keyPageSize       = 200
	maxKeyPageSize    = 1000
	maxKeyValueBytes  = 1 << 20
	maxKeyValueFull   = 64 << 20
	scanTokenNodesMax = 64
)

// ScanKeys 分页扫描键空间。Cluster 下游标编码「主节点下标 + 节点游标 + 拓扑指纹」。
func (s *session) ScanKeys(ctx context.Context, database, cursor, match string, count int) (engine.KeyScan, error) {
	client, _, err := s.dbClient(database)
	if err != nil {
		return engine.KeyScan{}, err
	}
	count = clampPage(count)
	if match == "" {
		match = "*"
	}
	if s.protocol != "cluster" {
		return scanOneClient(ctx, client, cursor, match, count)
	}
	cc, ok := client.(*redis.ClusterClient)
	if !ok {
		return engine.KeyScan{}, errors.New("redis: cluster client unavailable")
	}
	nodes, fp, err := clusterMasters(ctx, cc)
	if err != nil {
		return engine.KeyScan{}, err
	}
	idx, cur, restarted := decodeScanToken(cursor, fp, len(nodes))
	var keys []engine.KeyInfo
	for idx < len(nodes) {
		if ctx.Err() != nil {
			break
		}
		page, next, err := nodes[idx].Scan(ctx, cur, match, int64(count)).Result()
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			return engine.KeyScan{}, err
		}
		info, err := enrichKeys(ctx, nodes[idx], page)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			return engine.KeyScan{}, err
		}
		keys = append(keys, info...)
		if next == 0 {
			idx++
			cur = 0
		} else {
			cur = next
		}
		if len(keys) > 0 {
			break
		}
	}
	done := idx >= len(nodes)
	out := engine.KeyScan{Keys: keys, Done: done, Restarted: restarted}
	if !done {
		out.Cursor = encodeScanToken(idx, cur, fp)
	}
	return out, nil
}

func scanOneClient(ctx context.Context, client redis.UniversalClient, cursor, match string, count int) (engine.KeyScan, error) {
	cur, err := parseKeyCursor(cursor)
	if err != nil {
		return engine.KeyScan{}, err
	}
	// MATCH 由服务端过滤：稀疏模式（例如大 keyspace 里只有几个 aaa:* 键）会连续
	// 多页都不返回键。这里一直扫到拿到匹配键、游标回到 0，或调用方的时间预算用完，
	// 只扫固定几页就返回会让这类前缀「搜不到」。
	var keys []engine.KeyInfo
	done := false
	for {
		if ctx.Err() != nil {
			break
		}
		page, next, err := client.Scan(ctx, cur, match, int64(count)).Result()
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			return engine.KeyScan{}, err
		}
		info, err := enrichKeys(ctx, client, page)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			return engine.KeyScan{}, err
		}
		keys = append(keys, info...)
		cur = next
		done = cur == 0
		if done || len(keys) > 0 {
			break
		}
	}
	out := engine.KeyScan{Keys: keys, Done: done}
	if !done && cur != 0 {
		out.Cursor = strconv.FormatUint(cur, 10)
	}
	return out, nil
}

func enrichKeys(ctx context.Context, client redis.UniversalClient, keys []string) ([]engine.KeyInfo, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	pipe := client.Pipeline()
	types := make([]*redis.StatusCmd, len(keys))
	ttls := make([]*redis.DurationCmd, len(keys))
	for i, key := range keys {
		types[i] = pipe.Type(ctx, key)
		ttls[i] = pipe.TTL(ctx, key)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, err
	}
	out := make([]engine.KeyInfo, 0, len(keys))
	for i, key := range keys {
		typ := types[i].Val()
		if typ == "" || typ == "none" {
			continue
		}
		out = append(out, engine.KeyInfo{
			Key: key, Type: typ, TTL: ttls[i].Val(), Size: -1,
		})
	}
	return out, nil
}

// KeyCount 返回 DB 的键数量；Cluster 下各主节点 DBSIZE 求和。
func (s *session) KeyCount(ctx context.Context, database string) (int64, error) {
	client, _, err := s.dbClient(database)
	if err != nil {
		return 0, err
	}
	if s.protocol != "cluster" {
		return client.DBSize(ctx).Result()
	}
	cc, ok := client.(*redis.ClusterClient)
	if !ok {
		return 0, errors.New("redis: cluster client unavailable")
	}
	nodes, _, err := clusterMasters(ctx, cc)
	if err != nil {
		return 0, err
	}
	var total int64
	var failed int
	for _, node := range nodes {
		n, err := node.DBSize(ctx).Result()
		if err != nil {
			failed++
			continue
		}
		total += n
	}
	if failed == len(nodes) && failed > 0 {
		return 0, errors.New("redis: no cluster master reachable")
	}
	return total, nil
}

// ReadKey 读取单个键的一页内容。集合类按 cursor/offset/after 分页，string 按字节截断。
func (s *session) ReadKey(ctx context.Context, database, key, cursor, after, before string, offset, limit int) (*engine.KeyValue, error) {
	client, _, err := s.dbClient(database)
	if err != nil {
		return nil, err
	}
	typ, err := client.Type(ctx, key).Result()
	if err != nil {
		return nil, err
	}
	full := limit < 0
	maxBytes := maxKeyValueBytes
	if full {
		maxBytes = maxKeyValueFull
	}
	kv := &engine.KeyValue{Type: typ, Size: -1}
	if typ == "none" || typ == "" {
		kv.Done = true
		return kv, nil
	}
	kv.TTL = client.TTL(ctx, key).Val()
	if n, err := client.MemoryUsage(ctx, key).Result(); err == nil {
		kv.Size = n
	}
	if enc, err := client.ObjectEncoding(ctx, key).Result(); err == nil {
		kv.Encoding = enc
	}
	limit = clampPage(limit)
	if offset < 0 {
		offset = 0
	}
	switch typ {
	case "string":
		n, err := client.StrLen(ctx, key).Result()
		if err != nil {
			return nil, err
		}
		kv.Total = n
		value, err := client.GetRange(ctx, key, 0, int64(maxBytes-1)).Result()
		if err != nil {
			return nil, err
		}
		if len(value) > maxBytes {
			value = value[:maxBytes]
		}
		kv.Truncated = n > int64(len(value))
		kv.Columns = []string{"value"}
		kv.Rows = [][]any{{value}}
		kv.Done = true
	case "hash":
		total, err := client.HLen(ctx, key).Result()
		if err != nil {
			return nil, err
		}
		cur, err := parseKeyCursor(cursor)
		if err != nil {
			return nil, err
		}
		vals, next, err := client.HScan(ctx, key, cur, "", int64(limit)).Result()
		if err != nil {
			return nil, err
		}
		kv.Total = total
		kv.Columns = []string{"field", "value"}
		for i := 0; i+1 < len(vals); i += 2 {
			kv.Rows = append(kv.Rows, []any{vals[i], vals[i+1]})
		}
		kv.Done = next == 0
		if !kv.Done {
			kv.Cursor = strconv.FormatUint(next, 10)
		}
	case "list":
		total, err := client.LLen(ctx, key).Result()
		if err != nil {
			return nil, err
		}
		end := offset + limit - 1
		vals, err := client.LRange(ctx, key, int64(offset), int64(end)).Result()
		if err != nil {
			return nil, err
		}
		kv.Total = total
		kv.Columns = []string{"index", "value"}
		for i, v := range vals {
			kv.Rows = append(kv.Rows, []any{int64(offset + i), v})
		}
		kv.Done = int64(offset+len(vals)) >= total
	case "set":
		total, err := client.SCard(ctx, key).Result()
		if err != nil {
			return nil, err
		}
		cur, err := parseKeyCursor(cursor)
		if err != nil {
			return nil, err
		}
		vals, next, err := client.SScan(ctx, key, cur, "", int64(limit)).Result()
		if err != nil {
			return nil, err
		}
		kv.Total = total
		kv.Columns = []string{"member"}
		for _, v := range vals {
			kv.Rows = append(kv.Rows, []any{v})
		}
		kv.Done = next == 0
		if !kv.Done {
			kv.Cursor = strconv.FormatUint(next, 10)
		}
	case "zset":
		total, err := client.ZCard(ctx, key).Result()
		if err != nil {
			return nil, err
		}
		end := offset + limit - 1
		raw, err := client.Do(ctx, "ZRANGE", key, strconv.Itoa(offset), strconv.Itoa(end), "WITHSCORES").Result()
		if err != nil {
			return nil, err
		}
		items, _ := anySlice(raw)
		kv.Total = total
		kv.Columns = []string{"score", "member"}
		for i := 0; i+1 < len(items); i += 2 {
			kv.Rows = append(kv.Rows, []any{items[i+1], items[i]})
		}
		kv.Done = int64(offset+len(items)/2) >= total
	case "stream":
		total, err := client.XLen(ctx, key).Result()
		if err != nil {
			return nil, err
		}
		if info, err := client.XInfoStream(ctx, key).Result(); err == nil && info != nil {
			kv.StreamLastID = info.LastGeneratedID
			kv.StreamMaxDeletedID = info.MaxDeletedEntryID
			kv.StreamGroups = info.Groups
		}
		kv.Total = total
		kv.Columns = []string{"id", "field", "value"}
		if before != "" {
			// 回翻：XREVRANGE 从 before（不含）往前取一页，再反转为时间正序。
			msgs, err := client.XRevRangeN(ctx, key, "("+before, "-", int64(limit+1)).Result()
			if err != nil {
				return nil, err
			}
			more := len(msgs) > limit
			if more {
				msgs = msgs[:limit]
			}
			for i := len(msgs) - 1; i >= 0; i-- {
				appendStreamRows(kv, msgs[i])
			}
			if len(msgs) > 0 {
				kv.Before = msgs[len(msgs)-1].ID
				kv.After = msgs[0].ID
			}
			kv.HasBefore = more
			kv.Done = false
			break
		}
		start := "-"
		if after != "" {
			start = "(" + after
		}
		msgs, err := client.XRangeN(ctx, key, start, "+", int64(limit+1)).Result()
		if err != nil {
			return nil, err
		}
		more := len(msgs) > limit
		if more {
			msgs = msgs[:limit]
		}
		for _, msg := range msgs {
			appendStreamRows(kv, msg)
		}
		if len(msgs) > 0 {
			kv.After = msgs[len(msgs)-1].ID
			kv.Before = msgs[0].ID
		}
		// 从第二页起还能回翻；第一页没有更早的条目。
		kv.HasBefore = after != ""
		kv.Done = !more
	default:
		// 模块类型（RedisJSON/TimeSeries/…）或旧版本不认识的类型：保留原始类型名，
		// 交给 UI 显示“暂不支持”，不要整页报错。
		kv.Unsupported = true
		kv.Done = true
		return kv, nil
	}
	if fp, err := keyFingerprint(ctx, client, key); err == nil {
		kv.Fingerprint = fp
	}
	return kv, nil
}

// appendStreamRows 把一条 stream 条目按字段展开成 id/field/value 三列。
func appendStreamRows(kv *engine.KeyValue, msg redis.XMessage) {
	fields := make([]string, 0, len(msg.Values))
	for f := range msg.Values {
		fields = append(fields, f)
	}
	sort.Strings(fields)
	for _, f := range fields {
		kv.Rows = append(kv.Rows, []any{msg.ID, f, fmt.Sprint(msg.Values[f])})
	}
}

func (s *session) dbClient(database string) (redis.UniversalClient, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	db := s.active
	if strings.TrimSpace(database) != "" {
		n, err := parseDB(database)
		if err != nil {
			return nil, 0, err
		}
		db = n
	}
	if s.protocol == "cluster" && db != 0 {
		return nil, 0, engine.NewUserError(engine.ErrClusterDatabase, database)
	}
	return s.clientLocked(db), db, nil
}

func parseKeyCursor(cursor string) (uint64, error) {
	if strings.TrimSpace(cursor) == "" {
		return 0, nil
	}
	n, err := strconv.ParseUint(cursor, 10, 64)
	if err != nil {
		return 0, engine.NewUserError(engine.ErrCommandSyntax, "invalid key cursor")
	}
	return n, nil
}

func clampPage(limit int) int {
	if limit <= 0 {
		return keyPageSize
	}
	if limit > maxKeyPageSize {
		return maxKeyPageSize
	}
	return limit
}

// clusterMasters 返回按地址排序的主节点与拓扑指纹；排序保证跨请求游标稳定。
func clusterMasters(ctx context.Context, cc *redis.ClusterClient) ([]*redis.Client, string, error) {
	type node struct {
		addr string
		c    *redis.Client
	}
	var (
		mu    sync.Mutex
		nodes []node
	)
	err := cc.ForEachMaster(ctx, func(_ context.Context, c *redis.Client) error {
		mu.Lock()
		nodes = append(nodes, node{addr: c.Options().Addr, c: c})
		mu.Unlock()
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].addr < nodes[j].addr })
	if len(nodes) > scanTokenNodesMax {
		nodes = nodes[:scanTokenNodesMax]
	}
	addrs := make([]string, 0, len(nodes))
	out := make([]*redis.Client, 0, len(nodes))
	for _, n := range nodes {
		addrs = append(addrs, n.addr)
		out = append(out, n.c)
	}
	return out, topologyFingerprint(addrs), nil
}

func topologyFingerprint(addrs []string) string {
	h := fnv.New32a()
	for _, a := range addrs {
		_, _ = h.Write([]byte(a))
		_, _ = h.Write([]byte{0})
	}
	return fmt.Sprintf("%08x", h.Sum32())
}

func encodeScanToken(index int, cursor uint64, fp string) string {
	return fmt.Sprintf("%d:%d:%s", index, cursor, fp)
}

func decodeScanToken(token, fp string, nodes int) (int, uint64, bool) {
	if token == "" {
		return 0, 0, false
	}
	parts := strings.Split(token, ":")
	if len(parts) != 3 || parts[2] != fp {
		return 0, 0, true
	}
	idx, err1 := strconv.Atoi(parts[0])
	cur, err2 := strconv.ParseUint(parts[1], 10, 64)
	if err1 != nil || err2 != nil || idx < 0 || idx > nodes {
		return 0, 0, true
	}
	return idx, cur, false
}

// StreamGroups 返回流的消费组概要（XINFO GROUPS）。
func (s *session) StreamGroups(ctx context.Context, database, key string) ([]engine.StreamGroup, error) {
	client, _, err := s.dbClient(database)
	if err != nil {
		return nil, err
	}
	rows, err := client.XInfoGroups(ctx, key).Result()
	if err != nil {
		return nil, err
	}
	out := make([]engine.StreamGroup, 0, len(rows))
	for _, g := range rows {
		out = append(out, engine.StreamGroup{
			Name:            g.Name,
			Consumers:       g.Consumers,
			Pending:         g.Pending,
			LastDeliveredID: g.LastDeliveredID,
			Lag:             g.Lag,
		})
	}
	return out, nil
}

// StreamPending 返回消费组的 pending 摘要（XPENDING，不展开完整 PEL）。
func (s *session) StreamPending(ctx context.Context, database, key, group string) (engine.StreamPending, error) {
	client, _, err := s.dbClient(database)
	if err != nil {
		return engine.StreamPending{}, err
	}
	p, err := client.XPending(ctx, key, group).Result()
	if err != nil {
		return engine.StreamPending{}, err
	}
	out := engine.StreamPending{Count: p.Count, MinID: p.Lower, MaxID: p.Higher}
	names := make([]string, 0, len(p.Consumers))
	for name := range p.Consumers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		out.Consumers = append(out.Consumers, engine.StreamPendingConsumer{Name: name, Pending: p.Consumers[name]})
	}
	return out, nil
}
