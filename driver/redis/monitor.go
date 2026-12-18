package redis

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"db-g/engine"
)

// MonitorSnapshot 用 INFO 组装监控卡片与趋势图数据。
func (s *session) MonitorSnapshot(ctx context.Context) (*engine.MonitorSnapshot, error) {
	client, _, err := s.dbClient("")
	if err != nil {
		return nil, err
	}
	info, err := client.Info(ctx).Result()
	if err != nil {
		return nil, err
	}
	snap := redisSnapshotFromInfo(info, time.Now())
	if s.protocol == "cluster" {
		snap.Warnings = append(snap.Warnings, "cluster mode: INFO and keyspace are collected from one node")
	}
	return snap, nil
}

// slowlogLimit 是监控页展示的最近慢日志条数。
const slowlogLimit = 50

// MonitorDetail 返回 INFO 分节、按 DB 的键空间统计与最近慢日志。
func (s *session) MonitorDetail(ctx context.Context) (*engine.MonitorDetail, error) {
	client, _, err := s.dbClient("")
	if err != nil {
		return nil, err
	}
	info, err := client.Info(ctx).Result()
	if err != nil {
		return nil, err
	}
	detail := redisDetailFromInfo(info)
	if entries, err := client.SlowLogGet(ctx, slowlogLimit).Result(); err != nil {
		detail.Warnings = append(detail.Warnings, "slowlog: "+err.Error())
	} else {
		detail.Slowlog = slowlogFromEntries(entries)
	}
	if s.protocol == "cluster" {
		detail.Warnings = append(detail.Warnings, "cluster mode: slowlog is collected from one node")
	}
	return detail, nil
}

// KeyspaceStats 只取 INFO 的 keyspace 分节，供侧栏 DB 节点显示基础统计。
func (s *session) KeyspaceStats(ctx context.Context) ([]engine.KeyspaceStat, error) {
	client, _, err := s.dbClient("")
	if err != nil {
		return nil, err
	}
	info, err := client.Info(ctx).Result()
	if err != nil {
		return nil, err
	}
	return redisKeyspaces(parseRedisInfo(info)), nil
}

func slowlogFromEntries(entries []redis.SlowLog) []engine.SlowlogEntry {
	out := make([]engine.SlowlogEntry, 0, len(entries))
	for _, e := range entries {
		client := e.ClientAddr
		if client == "" {
			client = e.ClientName
		} else if e.ClientName != "" && e.ClientName != e.ClientAddr {
			client = e.ClientName + " (" + e.ClientAddr + ")"
		}
		out = append(out, engine.SlowlogEntry{
			ID: e.ID, At: e.Time, Duration: e.Duration,
			Args: append([]string(nil), e.Args...), Client: client,
		})
	}
	return out
}

// parseRedisInfo 把 INFO 文本拆成有序分节。
func parseRedisInfo(text string) []engine.InfoSection {
	var out []engine.InfoSection
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			out = append(out, engine.InfoSection{Name: strings.TrimSpace(line[1:])})
			continue
		}
		if len(out) == 0 {
			continue
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		cur := &out[len(out)-1]
		cur.Values = append(cur.Values, engine.RawValue{
			Name: strings.TrimSpace(name), Value: strings.TrimSpace(value),
		})
	}
	return out
}

func redisInfoSection(sections []engine.InfoSection, name string) *engine.InfoSection {
	for i := range sections {
		if strings.EqualFold(sections[i].Name, name) {
			return &sections[i]
		}
	}
	return nil
}

func redisInfoValue(sections []engine.InfoSection, section, key string) (string, bool) {
	sec := redisInfoSection(sections, section)
	if sec == nil {
		return "", false
	}
	for _, v := range sec.Values {
		if v.Name == key {
			return v.Value, true
		}
	}
	return "", false
}

func redisInfoInt(sections []engine.InfoSection, section, key string) int64 {
	v, ok := redisInfoValue(sections, section, key)
	if !ok {
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

// redisKeyspaces 解析 INFO 的 Keyspace 分节：db0:keys=1,expires=0,avg_ttl=0。
func redisKeyspaces(sections []engine.InfoSection) []engine.KeyspaceStat {
	sec := redisInfoSection(sections, "keyspace")
	if sec == nil {
		return nil
	}
	out := make([]engine.KeyspaceStat, 0, len(sec.Values))
	for _, row := range sec.Values {
		st := engine.KeyspaceStat{Database: row.Name}
		for _, part := range strings.Split(row.Value, ",") {
			key, val, ok := strings.Cut(strings.TrimSpace(part), "=")
			if !ok {
				continue
			}
			n, _ := strconv.ParseInt(strings.TrimSpace(val), 10, 64)
			switch key {
			case "keys":
				st.Keys = n
			case "expires":
				st.Expires = n
			case "avg_ttl":
				st.AvgTTL = time.Duration(n) * time.Millisecond
			}
		}
		out = append(out, st)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return redisDBNumber(out[i].Database) < redisDBNumber(out[j].Database)
	})
	return out
}

func redisDBNumber(name string) int {
	n, err := strconv.Atoi(strings.TrimPrefix(strings.ToLower(name), "db"))
	if err != nil {
		return 1 << 30
	}
	return n
}

func redisSnapshotFromInfo(text string, at time.Time) *engine.MonitorSnapshot {
	sections := parseRedisInfo(text)
	snap := &engine.MonitorSnapshot{CapturedAt: at}
	snap.Version, _ = redisInfoValue(sections, "server", "redis_version")
	if secs := redisInfoInt(sections, "server", "uptime_in_seconds"); secs > 0 {
		d := time.Duration(secs) * time.Second
		snap.Uptime = &d
	}
	clients := redisInfoInt(sections, "clients", "connected_clients")
	maxClients := redisInfoInt(sections, "clients", "maxclients")
	if clients > 0 || maxClients > 0 {
		snap.Connections = &engine.ConnStat{Total: int(clients), Max: int(maxClients)}
	}
	used := redisInfoInt(sections, "memory", "used_memory")
	total := redisInfoInt(sections, "memory", "total_system_memory")
	if total == 0 {
		total = redisInfoInt(sections, "memory", "maxmemory")
	}
	if used > 0 || total > 0 {
		snap.Memory = &engine.MemStat{Used: used, Total: total, Source: "server"}
	}

	addCounter := func(key, label, name string) {
		v := redisInfoInt(sections, "stats", name)
		if v != 0 {
			snap.Extra = append(snap.Extra, engine.Metric{
				Key: key, Label: label, Value: float64(v), Unit: "count", Counter: true,
			})
		}
	}
	addCounter("queries", "Commands", "total_commands_processed")
	addCounter("keyspace_hits", "Keyspace hits", "keyspace_hits")
	addCounter("keyspace_misses", "Keyspace misses", "keyspace_misses")
	addCounter("expired_keys", "Expired keys", "expired_keys")
	addCounter("evicted_keys", "Evicted keys", "evicted_keys")
	if ops := redisInfoInt(sections, "stats", "instantaneous_ops_per_sec"); ops != 0 {
		snap.Extra = append(snap.Extra, engine.Metric{
			Key: "ops", Label: "Ops/sec", Value: float64(ops), Unit: "count",
		})
	}
	hits := redisInfoInt(sections, "stats", "keyspace_hits")
	misses := redisInfoInt(sections, "stats", "keyspace_misses")
	if hits+misses > 0 {
		snap.Extra = append(snap.Extra, engine.Metric{
			Key: "cache_hit", Label: "Cache hit",
			Value: 100 * float64(hits) / float64(hits+misses), Unit: "percent",
		})
	}
	keyspaces := redisKeyspaces(sections)
	var keys int64
	for _, ks := range keyspaces {
		keys += ks.Keys
	}
	if len(keyspaces) > 0 {
		snap.Extra = append(snap.Extra, engine.Metric{
			Key: "keys_total", Label: "Keys", Value: float64(keys), Unit: "count",
		})
	}
	return snap
}

func redisDetailFromInfo(text string) *engine.MonitorDetail {
	sections := parseRedisInfo(text)
	return &engine.MonitorDetail{Info: sections, Keyspaces: redisKeyspaces(sections)}
}
