package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"db-g/engine"
)

const monitorQueryLimit = 500

const pgMonitorQueriesSQL = `
SELECT pid,
       usename,
       datname,
       coalesce(host(client_addr), 'local') AS client,
       application_name,
       state,
       coalesce(nullif(wait_event_type, '') || ':' || wait_event, wait_event_type, '') AS wait,
       coalesce(query_start, xact_start, backend_start) AS started,
       extract(epoch FROM (now() - coalesce(query_start, xact_start, backend_start))) AS elapsed_s,
       query
FROM pg_stat_activity
WHERE pid <> pg_backend_pid()
ORDER BY elapsed_s DESC NULLS LAST
LIMIT 501`

// pgMonitorQueriesLegacySQL 用于 PG < 9.6：没有 wait_event_type/wait_event。
const pgMonitorQueriesLegacySQL = `
SELECT pid,
       usename,
       datname,
       coalesce(host(client_addr), 'local') AS client,
       application_name,
       state,
       CASE WHEN waiting THEN 'Lock' ELSE '' END AS wait,
       coalesce(query_start, xact_start, backend_start) AS started,
       extract(epoch FROM (now() - coalesce(query_start, xact_start, backend_start))) AS elapsed_s,
       query
FROM pg_stat_activity
WHERE pid <> pg_backend_pid()
ORDER BY elapsed_s DESC NULLS LAST
LIMIT 501`

// MonitorSnapshot 返回一次服务器状态采样。
//
// 它故意不锁 s.mu：监控会话是独立连接，不能和控制台语句的串行锁互相等待。
func (s *session) MonitorSnapshot(ctx context.Context) (*engine.MonitorSnapshot, error) {
	if s.db == nil {
		return nil, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	snap := &engine.MonitorSnapshot{CapturedAt: time.Now()}

	var total, active, maxConns int
	var uptimeSec int64
	var version string
	if err := s.db.QueryRowContext(ctx, `
SELECT count(*),
       count(*) FILTER (WHERE state = 'active'),
       current_setting('max_connections')::int,
       extract(epoch FROM (now() - pg_postmaster_start_time()))::bigint,
       current_setting('server_version')
FROM pg_stat_activity
WHERE pid <> pg_backend_pid()`).Scan(&total, &active, &maxConns, &uptimeSec, &version); err != nil {
		return nil, err
	}
	uptime := time.Duration(uptimeSec) * time.Second
	snap.Version = version
	snap.Uptime = &uptime
	snap.Connections = &engine.ConnStat{Total: total, Active: active, Max: maxConns}

	queries, truncated, err := s.monitorQueries(ctx)
	if err != nil {
		return nil, err
	}
	snap.Queries, snap.QueriesTruncated = queries, truncated

	s.monitorExtras(ctx, snap)
	return snap, nil
}

func (s *session) monitorQueries(ctx context.Context) ([]engine.QueryStat, bool, error) {
	query := pgMonitorQueriesSQL
	if s.monitorLegacyWait.Load() {
		query = pgMonitorQueriesLegacySQL
	}
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil && !s.monitorLegacyWait.Load() && isMissingWaitEventColumn(err) {
		s.monitorLegacyWait.Store(true)
		rows, err = s.db.QueryContext(ctx, pgMonitorQueriesLegacySQL)
	}
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()

	var out []engine.QueryStat
	truncated := false
	for rows.Next() {
		var (
			pid              int64
			user, dbName     sql.NullString
			client           string
			app, state, wait sql.NullString
			started          sql.NullTime
			elapsed          sql.NullFloat64
			queryText        sql.NullString
		)
		if err := rows.Scan(&pid, &user, &dbName, &client, &app, &state, &wait, &started, &elapsed, &queryText); err != nil {
			return nil, false, err
		}
		if len(out) >= monitorQueryLimit {
			truncated = true
			break
		}
		stateText := state.String
		running := stateText == "active"
		out = append(out, pgQueryStat(
			int(pid), user.String, dbName.String, client, stateText, wait.String,
			started.Time, time.Duration(elapsed.Float64*float64(time.Second)),
			queryText.String, running, app.String == "db-g",
		))
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	return out, truncated, nil
}

// monitorExtras 收集附加指标与原始状态；任何一块失败都只记 warning，不影响整页。
func (s *session) monitorExtras(ctx context.Context, snap *engine.MonitorSnapshot) {
	var (
		xactCommit, xactRollback                int64
		tupInserted, tupUpdated, tupDeleted     int64
		tupFetched, tupReturned                 int64
		blksHit, blksRead, deadlocks, tempFiles int64
		databaseSize                            int64
	)
	err := s.db.QueryRowContext(ctx, `
SELECT coalesce(sum(xact_commit), 0)::bigint,
       coalesce(sum(xact_rollback), 0)::bigint,
       coalesce(sum(tup_inserted), 0)::bigint,
       coalesce(sum(tup_updated), 0)::bigint,
       coalesce(sum(tup_deleted), 0)::bigint,
       coalesce(sum(tup_fetched), 0)::bigint,
       coalesce(sum(tup_returned), 0)::bigint,
       coalesce(sum(blks_hit), 0)::bigint,
       coalesce(sum(blks_read), 0)::bigint,
       coalesce(sum(deadlocks), 0)::bigint,
       coalesce(sum(temp_files), 0)::bigint,
       (SELECT pg_database_size(current_database()))::bigint
FROM pg_stat_database
WHERE datname = current_database()`).Scan(
		&xactCommit, &xactRollback,
		&tupInserted, &tupUpdated, &tupDeleted, &tupFetched, &tupReturned,
		&blksHit, &blksRead, &deadlocks, &tempFiles, &databaseSize,
	)
	if err != nil {
		snap.Warnings = append(snap.Warnings, fmt.Sprintf("db stats: %v", err))
	} else {
		snap.Extra = append(snap.Extra,
			counter("xact_commit", "Transactions committed", xactCommit),
			counter("xact_rollback", "Transactions rolled back", xactRollback),
			counter("tup_inserted", "Rows inserted", tupInserted),
			counter("tup_updated", "Rows updated", tupUpdated),
			counter("tup_deleted", "Rows deleted", tupDeleted),
			counter("tup_fetched", "Rows fetched", tupFetched),
			counter("tup_returned", "Rows returned", tupReturned),
			counter("blks_hit", "Buffer cache hits", blksHit),
			counter("blks_read", "Disk blocks read", blksRead),
			counter("deadlocks", "Deadlocks", deadlocks),
			counter("temp_files", "Temporary files", tempFiles),
			engine.Metric{Key: "database_size", Label: "Database size", Value: float64(databaseSize), Unit: "bytes"},
		)
		if hit := blksHit + blksRead; hit > 0 {
			snap.Extra = append(snap.Extra, engine.Metric{
				Key: "cache_hit", Label: "Buffer cache hit ratio",
				Value: 100 * float64(blksHit) / float64(hit), Unit: "percent",
			})
		}
	}

	var walBytes int64
	if err := s.db.QueryRowContext(ctx, `
SELECT coalesce(CASE WHEN pg_is_in_recovery()
  THEN pg_wal_lsn_diff(pg_last_wal_replay_lsn(), '0/0')
  ELSE pg_wal_lsn_diff(pg_current_wal_lsn(), '0/0')
END, 0)::bigint`).Scan(&walBytes); err != nil {
		snap.Warnings = append(snap.Warnings, fmt.Sprintf("wal: %v", err))
	} else {
		snap.Extra = append(snap.Extra, counter("wal_bytes", "WAL bytes", walBytes))
	}

	s.appendMonitorRaw(ctx, snap, "", `
SELECT name, setting
FROM pg_settings
WHERE name IN ('max_connections', 'server_version', 'shared_buffers', 'work_mem',
               'maintenance_work_mem', 'effective_cache_size', 'wal_level', 'max_wal_size')
ORDER BY name`)
	s.appendMonitorRaw(ctx, snap, "db.", `SELECT * FROM pg_stat_database WHERE datname = current_database()`)
}

func (s *session) appendMonitorRaw(ctx context.Context, snap *engine.MonitorSnapshot, prefix, query string) {
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		snap.Warnings = append(snap.Warnings, fmt.Sprintf("raw status: %v", err))
		return
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		snap.Warnings = append(snap.Warnings, fmt.Sprintf("raw status: %v", err))
		return
	}
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			snap.Warnings = append(snap.Warnings, fmt.Sprintf("raw status: %v", err))
			return
		}
		for i, v := range vals {
			snap.Raw = append(snap.Raw, engine.RawValue{Name: prefix + cols[i], Value: pgRawValue(v)})
		}
	}
	if err := rows.Err(); err != nil {
		snap.Warnings = append(snap.Warnings, fmt.Sprintf("raw status: %v", err))
	}
}

// QueryKiller 取消一条仍在执行的查询；条件里的 query_start 保证不会误杀同一
// 后端后来开始的新语句。
func (s *session) KillQuery(ctx context.Context, id string) error {
	if s.db == nil {
		return engine.NewUserError(engine.ErrSessionClosed, "")
	}
	pid, started, err := decodePGQueryID(id)
	if err != nil {
		return fmt.Errorf("postgres: invalid monitor query id: %w", err)
	}
	var canceled bool
	err = s.db.QueryRowContext(ctx,
		`SELECT pg_cancel_backend(pid)
		 FROM pg_stat_activity
		 WHERE pid = $1
		   AND abs(extract(epoch FROM (query_start - to_timestamp($2::double precision / 1000000)))) < 0.001`,
		pid, started.UnixMicro()).Scan(&canceled)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !canceled) {
		return engine.NewUserError(engine.ErrQueryGone, "")
	}
	return err
}

func encodePGQueryID(pid int, started time.Time) string {
	return strconv.Itoa(pid) + "@" + strconv.FormatInt(started.UnixMicro(), 10)
}

func decodePGQueryID(id string) (int, time.Time, error) {
	pidText, microsText, ok := strings.Cut(id, "@")
	if !ok {
		return 0, time.Time{}, fmt.Errorf("malformed query id %q", id)
	}
	pid, err := strconv.Atoi(pidText)
	if err != nil || pid <= 0 {
		return 0, time.Time{}, fmt.Errorf("invalid pid %q", pidText)
	}
	micros, err := strconv.ParseInt(microsText, 10, 64)
	if err != nil || micros <= 0 {
		return 0, time.Time{}, fmt.Errorf("invalid query start %q", microsText)
	}
	return pid, time.UnixMicro(micros), nil
}

func pgQueryStat(pid int, user, db, client, state, wait string, started time.Time, elapsed time.Duration, sqlText string, running, own bool) engine.QueryStat {
	stat := engine.QueryStat{
		PID:       strconv.Itoa(pid),
		User:      user,
		Database:  db,
		Client:    client,
		State:     state,
		Wait:      wait,
		SQL:       sqlText,
		StartedAt: started,
		Elapsed:   elapsed,
		Running:   running,
		Own:       own,
	}
	if running && pid > 0 && !started.IsZero() {
		stat.ID = encodePGQueryID(pid, started)
		stat.Killable = true
	}
	return stat
}

func counter(key, label string, value int64) engine.Metric {
	return engine.Metric{Key: key, Label: label, Value: float64(value), Unit: "count", Counter: true}
}

func isMissingWaitEventColumn(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "wait_event") && strings.Contains(msg, "does not exist")
}

func pgRawValue(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case []byte:
		return string(t)
	case time.Time:
		return t.Format(time.RFC3339Nano)
	default:
		return fmt.Sprint(t)
	}
}
