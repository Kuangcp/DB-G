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
	"db-g/plugin/sdk"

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
	db, err := openDuckDB(dsn)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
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

// openDuckDB 打开数据库连接。go-pduckdb 在 purego.RegisterLibFunc 遇到缺失符号时
// 直接 panic（共享库版本与插件不匹配），这里转成错误，让宿主/测试走正常失败与跳过路径。
func openDuckDB(dsn string) (db *sql.DB, err error) {
	defer func() {
		if r := recover(); r != nil {
			if db != nil {
				_ = db.Close()
				db = nil
			}
			err = fmt.Errorf("duckdb: shared library is incompatible with this plugin (set DUCKDB_LIBRARY_PATH to a supported build): %v", r)
		}
	}()
	db, err = sql.Open("duckdb", dsn)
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
	return db, nil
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

func (s *duckSession) BeginTx(ctx context.Context) (sdk.Tx, error) {
	s.mu.Lock()
	db := s.db
	s.mu.Unlock()
	if db == nil {
		return nil, rpcError(errSessionClosed())
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	return &duckTx{tx: tx}, nil
}

type duckTx struct{ tx *sql.Tx }

func (t *duckTx) Exec(ctx context.Context, query string, args []any) (int64, error) {
	if q, ok := txReturningSQL(query); ok {
		rows, err := t.tx.QueryContext(ctx, q, args...)
		if err != nil {
			return 0, err
		}
		defer rows.Close()
		var n int64
		for rows.Next() {
			n++
		}
		if err := rows.Err(); err != nil {
			return 0, err
		}
		return n, nil
	}
	res, err := t.tx.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (t *duckTx) Commit() error   { return t.tx.Commit() }
func (t *duckTx) Rollback() error { return t.tx.Rollback() }

// txReturningSQL 给参数化 DML 追加 RETURNING *，绕开 go-pduckdb 的
// RowsAffected 不可靠问题；返回 true 时按查询结果行数计算影响行数。
func txReturningSQL(query string) (string, bool) {
	q := strings.TrimSpace(query)
	q = strings.TrimSuffix(q, ";")
	upper := strings.ToUpper(q)
	for _, prefix := range []string{"UPDATE ", "DELETE ", "INSERT "} {
		if strings.HasPrefix(upper, prefix) {
			if strings.Contains(upper, " RETURNING") {
				return "", false
			}
			return q + " RETURNING *", true
		}
	}
	return "", false
}

func (s *duckSession) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil
	}
	err := s.db.Close()
	s.db = nil
	return rpcError(err)
}

func (s *duckSession) ServerInfo(ctx context.Context) (*protocol.ServerInfoResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, rpcError(errSessionClosed())
	}
	return &protocol.ServerInfoResult{Database: s.name, Version: s.version}, nil
}

func (s *duckSession) UseSchema(ctx context.Context, schema string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return rpcError(errSessionClosed())
	}
	if strings.TrimSpace(schema) == "" {
		schema = "main"
	}
	_, err := s.db.ExecContext(ctx, "USE "+quoteIdent(schema))
	return rpcError(err)
}

func (s *duckSession) ActiveSchema(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return "", rpcError(errSessionClosed())
	}
	var schema string
	if err := s.db.QueryRowContext(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
		return "", rpcError(err)
	}
	return schema, nil
}

func (s *duckSession) Run(ctx context.Context, p protocol.RunParams) (*protocol.QueryResult, error) {
	res, err := s.run(ctx, p.SQL, int64(p.PageSize), int64(p.BudgetBytes), p.TimeoutMS)
	return res, rpcError(err)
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

func (s *duckSession) Explain(ctx context.Context, query string, opts sdk.ExplainOptions) (*protocol.QueryResult, error) {
	res, err := s.explain(ctx, query, opts.Analyze, 0)
	return res, rpcError(err)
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

// Stream 逐行读取查询结果；SDK 负责分块编码并发送 stream.chunk 通知。
func (s *duckSession) Stream(ctx context.Context, query string, onColumns func([]string) error, onRow func([]any) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return rpcError(errSessionClosed())
	}
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return rpcError(err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return rpcError(err)
	}
	if onColumns != nil {
		if err := onColumns(cols); err != nil {
			return err
		}
	}
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return err
		}
		vals, _, err := scanRow(rows, len(cols))
		if err != nil {
			return rpcError(err)
		}
		if onRow != nil {
			if err := onRow(vals); err != nil {
				return err
			}
		}
	}
	return rpcError(rows.Err())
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

func rpcError(err error) error {
	if err == nil {
		return nil
	}
	if ue, ok := engine.AsUserError(err); ok {
		return &protocol.RPCError{Code: string(ue.Code), Message: ue.Arg}
	}
	return err
}

func errSessionClosed() error {
	return engine.NewUserError(engine.ErrSessionClosed, "")
}

func quoteIdent(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}
