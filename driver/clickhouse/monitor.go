package clickhouse

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"sort"
	"strconv"
	"time"

	"db-g/engine"
)

const monitorQueryLimit = 500

const chProcessListSQL = `
SELECT query_id,
       user,
       address,
       current_database,
       elapsed,
       memory_usage,
       client_name,
       query
FROM system.processes
WHERE is_initial_query
  AND query_id != '%s'
ORDER BY elapsed DESC
LIMIT 501
SETTINGS query_id = '%s'`

// chProcessListFallbackSQL 用于不支持 SETTINGS query_id 的版本：过滤掉查询
// system.processes 自身，避免把监控查询列进结果。
const chProcessListFallbackSQL = `
SELECT query_id,
       user,
       address,
       current_database,
       elapsed,
       memory_usage,
       client_name,
       query
FROM system.processes
WHERE is_initial_query
  AND query_id != ''
  AND query NOT LIKE '%system.processes%'
ORDER BY elapsed DESC
LIMIT 501`

// MonitorSnapshot 返回一次服务器状态采样。
//
// 它故意不锁 s.mu：监控会话是独立连接，不能和控制台语句的串行锁互相等待。
func (s *session) MonitorSnapshot(ctx context.Context) (*engine.MonitorSnapshot, error) {
	if s.db == nil {
		return nil, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	snap := &engine.MonitorSnapshot{CapturedAt: time.Now()}

	var version string
	if err := s.db.QueryRowContext(ctx, "SELECT version()").Scan(&version); err != nil {
		return nil, err
	}
	snap.Version = version

	metrics, err := s.chMetrics(ctx, "system.metrics")
	if err != nil {
		return nil, err
	}
	async, err := s.chMetrics(ctx, "system.asynchronous_metrics")
	if err != nil {
		snap.Warnings = append(snap.Warnings, fmt.Sprintf("async metrics: %v", err))
	}

	snap.Connections = chConnections(metrics)
	snap.CPU = chCPU(async)
	if used, ok := metrics["MemoryTracking"]; ok {
		snap.Memory = &engine.MemStat{Used: int64(used), Source: "server"}
	}
	if uptime, ok := metrics["Uptime"]; ok {
		d := time.Duration(uptime * float64(time.Second))
		snap.Uptime = &d
	}
	snap.Extra = chExtras(metrics, async)
	snap.Raw = chRaw(metrics, async)
	snap.Raw = append(snap.Raw, engine.RawValue{Name: "version", Value: version})

	queries, truncated, err := s.chQueries(ctx)
	if err != nil {
		return nil, err
	}
	snap.Queries, snap.QueriesTruncated = queries, truncated
	return snap, nil
}

// chScanAddress 兼容不同 clickhouse-go 版本：IPv6 列可能返回 net.IP、字符串或字节。
func chScanAddress(v any) string {
	switch a := v.(type) {
	case nil:
		return ""
	case net.IP:
		return a.String()
	case []byte:
		return string(a)
	default:
		return fmt.Sprint(a)
	}
}

func (s *session) chMetrics(ctx context.Context, table string) (map[string]float64, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT metric, value FROM "+table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]float64{}
	for rows.Next() {
		var (
			name  string
			value sql.NullFloat64
		)
		if err := rows.Scan(&name, &value); err != nil {
			return nil, err
		}
		if name != "" {
			out[name] = value.Float64
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *session) chQueries(ctx context.Context) ([]engine.QueryStat, bool, error) {
	queryID := fmt.Sprintf("dbg-monitor-%d", time.Now().UnixNano())
	query := fmt.Sprintf(chProcessListSQL, queryID, queryID)
	if s.monitorNoQueryID.Load() {
		query = chProcessListFallbackSQL
	}
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil && !s.monitorNoQueryID.Load() {
		s.monitorNoQueryID.Store(true)
		rows, err = s.db.QueryContext(ctx, chProcessListFallbackSQL)
	}
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()

	var out []engine.QueryStat
	for rows.Next() {
		var (
			id, user, database, clientName, queryText sql.NullString
			address                                   any
			elapsed                                   sql.NullFloat64
			memoryUsage                               sql.NullInt64
		)
		if err := rows.Scan(&id, &user, &address, &database, &elapsed, &memoryUsage, &clientName, &queryText); err != nil {
			return nil, false, err
		}
		out = append(out, engine.QueryStat{
			ID:        id.String,
			PID:       id.String,
			User:      user.String,
			Database:  database.String,
			Client:    chScanAddress(address),
			SQL:       queryText.String,
			StartedAt: time.Now().Add(-time.Duration(elapsed.Float64 * float64(time.Second))),
			Elapsed:   time.Duration(elapsed.Float64 * float64(time.Second)),
			MemBytes:  memoryUsage.Int64,
			Running:   true,
			Killable:  id.String != "",
		})
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	truncated := len(out) > monitorQueryLimit
	if truncated {
		out = out[:monitorQueryLimit]
	}
	return out, truncated, nil
}

// QueryKiller 取消一条仍在执行的查询，保留连接。
func (s *session) KillQuery(ctx context.Context, id string) error {
	if s.db == nil {
		return engine.NewUserError(engine.ErrSessionClosed, "")
	}
	id, err := chKillID(id)
	if err != nil {
		return fmt.Errorf("clickhouse: %w", err)
	}
	_, err = s.db.ExecContext(ctx, "KILL QUERY WHERE query_id = '"+id+"' SYNC")
	return err
}

func chConnections(metrics map[string]float64) *engine.ConnStat {
	keys := []string{
		"TCPConnection", "HTTPConnection", "MySQLConnection",
		"PostgreSQLConnection", "InterserverConnection",
	}
	total, found := 0.0, false
	for _, key := range keys {
		if v, ok := metrics[key]; ok {
			total += v
			found = true
		}
	}
	if !found {
		return nil
	}
	return &engine.ConnStat{Total: int(total), Active: int(metrics["Query"])}
}

func chCPU(async map[string]float64) *engine.CPUStat {
	user, hasUser := async["OSUserTimeNormalized"]
	system, hasSystem := async["OSSystemTimeNormalized"]
	if hasUser || hasSystem {
		percent := user + system
		if percent < 0 {
			percent = 0
		}
		if percent > 100 {
			percent = 100
		}
		return &engine.CPUStat{Percent: percent}
	}
	if load, ok := async["LoadAverage1"]; ok {
		return &engine.CPUStat{Load1: load, HasLoad: true}
	}
	return nil
}

func chExtras(metrics, async map[string]float64) []engine.Metric {
	var out []engine.Metric
	add := func(key, label, unit string, values map[string]float64, name string) {
		if v, ok := values[name]; ok {
			out = append(out, engine.Metric{Key: key, Label: label, Value: v, Unit: unit})
		}
	}
	add("merge", "Merges in progress", "count", metrics, "Merge")
	add("background_pool_task", "Background pool tasks", "count", metrics, "BackgroundPoolTask")
	add("readonly_replica", "Read-only replica", "count", metrics, "ReadonlyReplica")

	if total, ok := async["OSMemoryTotal"]; ok {
		out = append(out, engine.Metric{Key: "os_memory_total", Label: "OS memory total", Value: total, Unit: "bytes"})
		if available, ok := async["OSMemoryAvailable"]; ok {
			out = append(out, engine.Metric{Key: "os_memory_used", Label: "OS memory used", Value: total - available, Unit: "bytes"})
		}
	}
	return out
}

func chRaw(metrics, async map[string]float64) []engine.RawValue {
	out := make([]engine.RawValue, 0, len(metrics)+len(async))
	appendMap := func(prefix string, values map[string]float64) {
		keys := make([]string, 0, len(values))
		for k := range values {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			out = append(out, engine.RawValue{
				Name:  prefix + k,
				Value: strconv.FormatFloat(values[k], 'f', -1, 64),
			})
		}
	}
	appendMap("metrics.", metrics)
	appendMap("async.", async)
	return out
}

func chKillID(id string) (string, error) {
	if len(id) == 0 || len(id) > 128 {
		return "", fmt.Errorf("invalid clickhouse query id length")
	}
	for _, r := range id {
		if r == '-' || r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			continue
		}
		return "", fmt.Errorf("invalid clickhouse query id %q", id)
	}
	return id, nil
}
