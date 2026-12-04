package mysql

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"db-g/engine"
)

const monitorQueryLimit = 500

// MonitorSnapshot 返回一次服务器状态采样。
//
// 它故意不锁 s.mu：监控会话是独立连接，不能和控制台语句的串行锁互相等待。
func (s *session) MonitorSnapshot(ctx context.Context) (*engine.MonitorSnapshot, error) {
	if s.db == nil {
		return nil, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	snap := &engine.MonitorSnapshot{CapturedAt: time.Now()}

	var ownID int64
	if err := s.db.QueryRowContext(ctx, "SELECT CONNECTION_ID()").Scan(&ownID); err != nil {
		return nil, err
	}

	var version string
	var maxConns int
	if err := s.db.QueryRowContext(ctx, "SELECT VERSION(), @@max_connections").Scan(&version, &maxConns); err != nil {
		if s.kind != "tidb" {
			return nil, err
		}
		// TiDB 不保证暴露 @max_connections；拿不到连接上限时只展示版本与进程列表。
		if err := s.db.QueryRowContext(ctx, "SELECT VERSION()").Scan(&version); err != nil {
			return nil, err
		}
		maxConns = 0
	}
	snap.Version = version

	status, err := s.mysqlStatus(ctx)
	if err != nil {
		return nil, err
	}
	conn, uptime := parseMySQLStatus(status)
	conn.Max = maxConns

	ownIDs := s.mysqlOwnIDs(ctx)
	queries, truncated, err := s.mysqlQueries(ctx, ownID, ownIDs)
	if err != nil {
		return nil, err
	}
	// TiDB 不导出 Threads_connected/Threads_running，用进程列表兜底：
	// 列表里的会话 + 监控自己这一条，就是当前连接总数。
	if _, ok := status["Threads_connected"]; !ok || conn.Total <= 0 {
		conn.Total = len(queries) + 1
		conn.Active = 0
		for _, q := range queries {
			if q.Running {
				conn.Active++
			}
		}
	}
	snap.Connections = &conn
	snap.Uptime = uptime
	snap.Queries, snap.QueriesTruncated = queries, truncated

	s.mysqlExtras(status, snap)
	snap.Raw = append(snap.Raw,
		engine.RawValue{Name: "version", Value: version},
		engine.RawValue{Name: "max_connections", Value: strconv.Itoa(maxConns)},
	)
	s.mysqlMemory(ctx, snap)
	return snap, nil
}

func (s *session) mysqlStatus(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, "SHOW GLOBAL STATUS")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var name string
		var value sql.NullString
		if err := rows.Scan(&name, &value); err != nil {
			return nil, err
		}
		out[name] = value.String
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *session) mysqlOwnIDs(ctx context.Context) map[int64]bool {
	out := map[int64]bool{}
	rows, err := s.db.QueryContext(ctx, `
SELECT PROCESSLIST_ID
FROM performance_schema.session_connect_attrs
WHERE ATTR_NAME = 'program_name' AND ATTR_VALUE = 'db-g'`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err == nil {
			out[id] = true
		}
	}
	return out
}

func (s *session) mysqlQueries(ctx context.Context, ownID int64, ownIDs map[int64]bool) ([]engine.QueryStat, bool, error) {
	rows, err := s.db.QueryContext(ctx, "SHOW FULL PROCESSLIST")
	if err != nil && s.kind == "tidb" {
		// TiDB 的进程列表列结构与 MySQL 一致，但部分版本不接受 FULL。
		rows, err = s.db.QueryContext(ctx, "SHOW PROCESSLIST")
	}
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()

	var out []engine.QueryStat
	for rows.Next() {
		var (
			id, seconds   int64
			user, host    string
			command       string
			dbName, state sql.NullString
			info          sql.NullString
		)
		if err := rows.Scan(&id, &user, &host, &dbName, &command, &seconds, &state, &info); err != nil {
			return nil, false, err
		}
		out = append(out, mysqlQueryStat(id, user, host, dbName.String, command, state.String, info.String, seconds, ownIDs[id]))
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	out = mysqlRowsExcludingOwn(out, ownID)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Elapsed > out[j].Elapsed })
	truncated := len(out) > monitorQueryLimit
	if truncated {
		out = out[:monitorQueryLimit]
	}
	return out, truncated, nil
}

func (s *session) mysqlExtras(status map[string]string, snap *engine.MonitorSnapshot) {
	counter := func(key, statusKey, label string) {
		if v, ok := mysqlNumber(status, statusKey); ok {
			snap.Extra = append(snap.Extra, engine.Metric{
				Key: key, Label: label, Value: v, Unit: "count", Counter: true,
			})
		}
	}
	gauge := func(key, statusKey, label string) {
		if v, ok := mysqlNumber(status, statusKey); ok {
			snap.Extra = append(snap.Extra, engine.Metric{
				Key: key, Label: label, Value: v, Unit: "count",
			})
		}
	}

	queriesKey := "Queries"
	if _, ok := status[queriesKey]; !ok {
		queriesKey = "Questions"
	}
	counter("queries", queriesKey, "Queries")
	counter("bytes_received", "Bytes_received", "Bytes received")
	counter("bytes_sent", "Bytes_sent", "Bytes sent")
	counter("com_select", "Com_select", "SELECT statements")
	counter("com_insert", "Com_insert", "INSERT statements")
	counter("com_update", "Com_update", "UPDATE statements")
	counter("com_delete", "Com_delete", "DELETE statements")
	counter("slow_queries", "Slow_queries", "Slow queries")
	counter("innodb_read_requests", "Innodb_buffer_pool_read_requests", "InnoDB read requests")
	counter("innodb_reads", "Innodb_buffer_pool_reads", "InnoDB disk reads")
	gauge("threads_connected", "Threads_connected", "Threads connected")
	gauge("threads_running", "Threads_running", "Threads running")
	gauge("innodb_buffer_pool_bytes_data", "Innodb_buffer_pool_bytes_data", "InnoDB buffer data")

	requests, hasRequests := mysqlNumber(status, "Innodb_buffer_pool_read_requests")
	reads, hasReads := mysqlNumber(status, "Innodb_buffer_pool_reads")
	if hasRequests && hasReads && requests > 0 {
		ratio := 100 * (1 - reads/requests)
		if ratio < 0 {
			ratio = 0
		}
		snap.Extra = append(snap.Extra, engine.Metric{
			Key: "cache_hit", Label: "InnoDB buffer hit ratio", Value: ratio, Unit: "percent",
		})
	}

	keys := make([]string, 0, len(status))
	for k := range status {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		snap.Raw = append(snap.Raw, engine.RawValue{Name: k, Value: status[k]})
	}
}

func (s *session) mysqlMemory(ctx context.Context, snap *engine.MonitorSnapshot) {
	// TiDB 没有 sys/performance_schema 的内存汇总表，探测只会得到两条报错；
	// 直接跳过，让监控面板不显示内存卡片，也不刷警告。
	if s.kind == "tidb" {
		return
	}
	var used sql.NullFloat64
	err := s.db.QueryRowContext(ctx, "SELECT total_allocated FROM sys.memory_global_total").Scan(&used)
	if err != nil {
		err = s.db.QueryRowContext(ctx, `
SELECT COALESCE(SUM(CURRENT_NUMBER_OF_BYTES_USED), 0)
FROM performance_schema.memory_summary_global_by_event_name`).Scan(&used)
	}
	if err != nil {
		snap.Warnings = append(snap.Warnings, fmt.Sprintf("memory: %v", err))
		return
	}
	snap.Memory = &engine.MemStat{Used: int64(used.Float64), Source: "server"}
}

// QueryKiller 取消一条仍在执行的查询，保留连接。
func (s *session) KillQuery(ctx context.Context, id string) error {
	if s.db == nil {
		return engine.NewUserError(engine.ErrSessionClosed, "")
	}
	n, err := mysqlKillID(id)
	if err != nil {
		return fmt.Errorf("mysql: %w", err)
	}
	_, err = s.db.ExecContext(ctx, "KILL QUERY "+strconv.FormatInt(n, 10))
	return err
}

func parseMySQLStatus(rows map[string]string) (engine.ConnStat, *time.Duration) {
	number := func(key string) int {
		v, _ := strconv.Atoi(rows[key])
		return v
	}
	conn := engine.ConnStat{Total: number("Threads_connected"), Active: number("Threads_running")}
	if raw, ok := rows["Uptime"]; ok {
		if seconds, err := strconv.ParseInt(raw, 10, 64); err == nil {
			uptime := time.Duration(seconds) * time.Second
			return conn, &uptime
		}
	}
	return conn, nil
}

func mysqlQueryStat(id int64, user, host, db, command, state, info string, seconds int64, own bool) engine.QueryStat {
	running := !strings.EqualFold(command, "Sleep") && info != ""
	return engine.QueryStat{
		ID:       strconv.FormatInt(id, 10),
		PID:      strconv.FormatInt(id, 10),
		User:     user,
		Database: db,
		Client:   host,
		State:    state,
		Command:  command,
		SQL:      info,
		Elapsed:  time.Duration(seconds) * time.Second,
		Running:  running,
		Own:      own,
		Killable: running,
	}
}

func mysqlRowsExcludingOwn(rows []engine.QueryStat, ownID int64) []engine.QueryStat {
	own := strconv.FormatInt(ownID, 10)
	out := make([]engine.QueryStat, 0, len(rows))
	for _, row := range rows {
		if row.PID != own {
			out = append(out, row)
		}
	}
	return out
}

func mysqlKillID(id string) (int64, error) {
	n, err := strconv.ParseInt(strings.TrimSpace(id), 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("invalid mysql session id %q", id)
	}
	return n, nil
}

func mysqlNumber(status map[string]string, key string) (float64, bool) {
	raw, ok := status[key]
	if !ok {
		return 0, false
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}
