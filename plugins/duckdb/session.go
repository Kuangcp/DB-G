package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"db-g/engine"
	"db-g/plugin/protocol"

	_ "github.com/fpt/go-pduckdb"
)

const maxCellBytes = 1 << 20

type duckSession struct {
	db      *sql.DB
	path    string
	name    string
	version string
	major   int

	mu sync.Mutex
}

func openDuckSession(p protocol.Profile) (*duckSession, error) {
	dsn, err := buildDSN(p.DSN, p.Params)
	if err != nil {
		return nil, err
	}
	if err := prepareDatabaseFile(strings.TrimSpace(p.DSN)); err != nil {
		return nil, err
	}
	ensureLibrary()
	db, err := sql.Open("duckdb", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxIdleTime(0)
	db.SetConnMaxLifetime(0)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	s := &duckSession{db: db, path: p.DSN}
	name := strings.TrimSpace(p.DSN)
	if name == ":memory:" || name == "" {
		name = "memory"
	} else {
		name = filepathBase(name)
	}
	s.name = name
	if err := db.QueryRowContext(ctx, "SELECT version()").Scan(&s.version); err != nil {
		_ = db.Close()
		return nil, err
	}
	s.version = strings.TrimPrefix(s.version, "v")
	s.major = versionMajor(s.version)
	return s, nil
}

// prepareDatabaseFile 把 0 字节的占位文件视为“新建数据库”。DuckDB 不会初始化
// 已存在的空文件，用户在资源管理器/touch 里先建的空文件会报
// "exists, but it is not a valid DuckDB database file"。这里只删除普通空文件，
// 非空/目录/符号链接保持原样交给 DuckDB 报错。
func prepareDatabaseFile(path string) error {
	if path == "" || path == ":memory:" {
		return nil
	}
	fi, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if !fi.Mode().IsRegular() || fi.Size() != 0 {
		return nil
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("duckdb: initialize empty database file: %w", err)
	}
	return nil
}

func buildDSN(path, rawParams string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", errors.New("duckdb: database path is empty")
	}
	if strings.Contains(path, "?") {
		return "", errors.New("duckdb: database path must not contain '?'")
	}
	params, err := engine.Params(rawParams)
	if err != nil {
		return "", err
	}
	if params == nil {
		params = map[string]string{}
	}
	if _, ok := params["autoinstall_known_extensions"]; !ok {
		params["autoinstall_known_extensions"] = "false"
	}
	if len(params) == 0 {
		return path, nil
	}
	values := url.Values{}
	for k, v := range params {
		values.Set(k, v)
	}
	return path + "?" + values.Encode(), nil
}

func versionMajor(v string) int {
	if i := strings.IndexAny(v, ".-+"); i >= 0 {
		v = v[:i]
	}
	var n int
	_, _ = fmt.Sscanf(v, "%d", &n)
	return n
}

func filepathBase(path string) string {
	path = strings.TrimRight(path, "/\\")
	if i := strings.LastIndexAny(path, "/\\"); i >= 0 {
		return path[i+1:]
	}
	return path
}

func (s *duckSession) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil
	}
	err := s.db.Close()
	s.db = nil
	return err
}

func (s *duckSession) ServerInfo(ctx context.Context) (protocol.ServerInfoResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return protocol.ServerInfoResult{}, errSessionClosed()
	}
	return protocol.ServerInfoResult{Database: s.name, Version: s.version}, nil
}

func (s *duckSession) UseSchema(ctx context.Context, schema string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return errSessionClosed()
	}
	if strings.TrimSpace(schema) == "" {
		schema = "main"
	}
	_, err := s.db.ExecContext(ctx, "USE "+quoteIdent(schema))
	return err
}

func (s *duckSession) ActiveSchema(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return "", errSessionClosed()
	}
	var schema string
	if err := s.db.QueryRowContext(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
		return "", err
	}
	return schema, nil
}

func (s *duckSession) run(ctx context.Context, query string, pageSize, budget, timeoutMS int64) (*protocol.QueryResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, errSessionClosed()
	}
	ctx, cancel := withTimeout(ctx, timeoutMS)
	defer cancel()
	if isQueryLike(query) {
		return s.queryLocked(ctx, query, int(pageSize), int(budget))
	}
	start := time.Now()
	res, err := s.db.ExecContext(ctx, query)
	if err != nil {
		return nil, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		n = 0
	}
	return &protocol.QueryResult{Affected: n, ExecDurationMS: time.Since(start).Milliseconds()}, nil
}

func (s *duckSession) explain(ctx context.Context, query string, analyze bool, timeoutMS int64) (*protocol.QueryResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, errSessionClosed()
	}
	ctx, cancel := withTimeout(ctx, timeoutMS)
	defer cancel()
	prefix := "EXPLAIN "
	if analyze {
		prefix = "EXPLAIN ANALYZE "
	}
	return s.queryLocked(ctx, prefix+query, 500, 8<<20)
}

func (s *duckSession) queryLocked(ctx context.Context, query string, pageSize, budget int) (*protocol.QueryResult, error) {
	execStart := time.Now()
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	execDur := time.Since(execStart)
	fetchStart := time.Now()
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	out := &protocol.QueryResult{Columns: cols, IsQuery: true, ExecDurationMS: execDur.Milliseconds()}
	if cts, err := rows.ColumnTypes(); err == nil && len(cts) == len(cols) {
		out.ColumnTypes = make([]string, len(cols))
		for i, ct := range cts {
			out.ColumnTypes[i] = ct.DatabaseTypeName()
		}
	}
	if pageSize <= 0 {
		pageSize = 500
	}
	if budget <= 0 {
		budget = 8 << 20
	}
	rowCost := engine.ResultRowCost(len(cols))
	total := 0
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(out.Rows) >= pageSize {
			out.HasMore = true
			break
		}
		vals, size, err := scanRow(rows, len(cols))
		if err != nil {
			return nil, err
		}
		total += size + rowCost
		out.Rows = append(out.Rows, protocol.EncodeRow(vals))
		if total > budget {
			out.Truncated = true
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out.FetchDurationMS = time.Since(fetchStart).Milliseconds()
	return out, nil
}

// stream 逐行读取并把结果分批交给回调；回调负责写协议通知。
func (s *duckSession) stream(ctx context.Context, query string, chunkRows, chunkBytes int, timeoutMS int64, send func(protocol.StreamChunk) error) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return 0, errSessionClosed()
	}
	ctx, cancel := withTimeout(ctx, timeoutMS)
	defer cancel()
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return 0, err
	}
	if chunkRows <= 0 {
		chunkRows = 500
	}
	if chunkBytes <= 0 {
		chunkBytes = 256 << 10
	}
	var (
		batch      [][]protocol.Value
		batchBytes int
		first      = true
		total      int64
	)
	flush := func() error {
		if len(batch) == 0 && !first {
			return nil
		}
		chunk := protocol.StreamChunk{Rows: batch, Bytes: int64(batchBytes)}
		if first {
			chunk.Columns = cols
			first = false
		}
		if err := send(chunk); err != nil {
			return err
		}
		batch = nil
		batchBytes = 0
		return nil
	}
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		vals, size, err := scanRow(rows, len(cols))
		if err != nil {
			return total, err
		}
		batch = append(batch, protocol.EncodeRow(vals))
		batchBytes += size + engine.ResultRowCost(len(cols))
		total++
		if len(batch) >= chunkRows || batchBytes >= chunkBytes {
			if err := flush(); err != nil {
				return total, err
			}
		}
	}
	if err := rows.Err(); err != nil {
		return total, err
	}
	if err := ctx.Err(); err != nil {
		return total, err
	}
	if err := flush(); err != nil {
		return total, err
	}
	if first {
		// 空结果也要把列名交给宿主一次。
		if err := send(protocol.StreamChunk{Columns: cols}); err != nil {
			return 0, err
		}
	}
	return total, nil
}

func scanRow(rows *sql.Rows, n int) ([]any, int, error) {
	vals := make([]any, n)
	ptrs := make([]any, n)
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := rows.Scan(ptrs...); err != nil {
		return nil, 0, err
	}
	size := 0
	for i, v := range vals {
		switch t := v.(type) {
		case string:
			if len(t) > maxCellBytes {
				t = trimUTF8(t, maxCellBytes)
				vals[i] = t
			}
			size += len(t)
		case []byte:
			if len(t) > maxCellBytes {
				t = t[:maxCellBytes]
			}
			cp := append([]byte(nil), t...)
			vals[i] = cp
			size += len(cp)
		}
	}
	return vals, size, nil
}

func trimUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	for max > 0 && s[max]&0xC0 == 0x80 {
		max--
	}
	return s[:max]
}

func isQueryLike(query string) bool {
	q := strings.TrimSpace(query)
	if i := strings.IndexFunc(q, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\r' || r == '\n'
	}); i >= 0 {
		q = q[:i]
	}
	switch strings.ToUpper(q) {
	case "SELECT", "WITH", "VALUES", "FROM", "TABLE", "PRAGMA", "EXPLAIN",
		"DESCRIBE", "SHOW", "SUMMARIZE", "CALL", "PIVOT", "UNPIVOT":
		return true
	}
	return false
}

func withTimeout(parent context.Context, ms int64) (context.Context, context.CancelFunc) {
	if ms > 0 {
		return context.WithTimeout(parent, time.Duration(ms)*time.Millisecond)
	}
	return context.WithCancel(parent)
}

func errSessionClosed() error {
	return engine.NewUserError(engine.ErrSessionClosed, "")
}

func quoteIdent(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

func quoteLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}
