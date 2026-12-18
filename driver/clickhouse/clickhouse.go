// Package clickhouse 提供 ClickHouse 数据源（只读优先：查询/对象树/列目录/流式导出）。
package clickhouse

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"db-g/driver/internal/tlsconf"
	"db-g/engine"

	// clickhouse-go 固定在 v2.36.0：v2.37 重写的 HTTP 实现会查询 displayName()，
	// v2.38+ 还会无条件发送 client_protocol_version；ClickHouse 22.3 等老服务器
	// 分别报 UNKNOWN_FUNCTION / UNKNOWN_SETTING。升级前先确认目标服务器支持。
	clickhouse "github.com/ClickHouse/clickhouse-go/v2"
)

const maxCellBytes = 1 << 20

func init() {
	engine.Register("clickhouse", engine.DriverMeta{
		Order: 40, Label: "ClickHouse", DefaultPort: 9000,
		DefaultProtocol: "native", Protocols: []string{"native", "http", "https"},
		ProtocolPorts: map[string]int{"native": 9000, "http": 8123, "https": 8443},
		CountExpr:     "count()", QuoteIdent: engine.QuoteIdentFunc("clickhouse"),
		Monitor: true,
		ObjectTypes: []engine.ObjectType{
			{Kind: engine.ObjectTable, DDL: true},
			{Kind: engine.ObjectView, DDL: true},
			{Kind: engine.ObjectMaterializedView, DDL: true},
			{Kind: engine.ObjectDictionary, DDL: true},
			{Kind: engine.ObjectIndex},
		},
	}, openSession)
}

type session struct {
	dsn    string
	opts   *clickhouse.Options // TLS 时用 OpenDB，才能挂自定义 CA
	db     *sql.DB
	metaDB *sql.DB // 元数据专用连接：不排在用户长查询后面
	mu     sync.Mutex
	metaMu sync.Mutex // 串行化 metaDB 上的查询（metaDB 只有一条连接）
	schema string     // 期望的当前库（UseSchema 设置）

	// monitorNoQueryID 记录监控会话是否已回退到不带 SETTINGS query_id 的查询。
	monitorNoQueryID atomic.Bool
}

// schemeFor 把连接协议换成 DSN 的 scheme：clickhouse-go 靠它决定走 native 还是
// HTTP 协议（见 clickhouse_options.go 的 ParseDSN），端口填错就握手失败。
func schemeFor(protocol string) string {
	switch strings.ToLower(strings.TrimSpace(protocol)) {
	case "http":
		return "http"
	case "https":
		return "https"
	}
	return "clickhouse"
}

func openSession(p engine.Profile) (engine.Session, error) {
	dsn := p.DSN
	useTLS := p.TLS
	if dsn == "" {
		scheme := schemeFor(p.Protocol)
		if scheme == "https" {
			useTLS = true
		}
		u := url.URL{Scheme: scheme, Host: fmt.Sprintf("%s:%d", p.Host, p.Port)}
		if p.User != "" {
			if p.Password != "" {
				u.User = url.UserPassword(p.User, p.Password)
			} else {
				u.User = url.User(p.User)
			}
		}
		u.Path = "/" + p.Database
		params, err := engine.Params(p.Params)
		if err != nil {
			return nil, fmt.Errorf("clickhouse: %w", err)
		}
		// native + secure=true 也走 TLS，自定义 CA 才能生效。
		if v, ok := params["secure"]; ok && (v == "" || v == "true" || v == "1") {
			useTLS = true
		}
		q := url.Values{}
		for k, v := range params {
			q.Set(k, v)
		}
		// https 的 scheme 要求 DSN 里有 secure=true，否则 clickhouse-go 拒绝解析。
		if scheme == "https" {
			q.Set("secure", "true")
		}
		if len(q) > 0 {
			u.RawQuery = q.Encode()
		}
		dsn = u.String()
	}
	if p.ReadOnly {
		// readonly=1 是服务端设置；分类器再挡一层，避免 SELECT … SETTINGS readonly=0。
		u, err := url.Parse(dsn)
		if err != nil {
			return nil, fmt.Errorf("clickhouse: read-only dsn: %w", err)
		}
		q := u.Query()
		q.Set("readonly", "1")
		u.RawQuery = q.Encode()
		dsn = u.String()
	}
	if !useTLS {
		return &session{dsn: dsn}, nil
	}
	opts, err := clickhouse.ParseDSN(dsn)
	if err != nil {
		return nil, fmt.Errorf("clickhouse: %w", err)
	}
	// clickhouse-go 不会从地址推导 ServerName，自己补上才能做主机名校验。
	opts.TLS, err = tlsconf.ConfigForHost(p.TLSCA, p.TLSInsecure, p.Host)
	if err != nil {
		return nil, fmt.Errorf("clickhouse: %w", err)
	}
	if p.ReadOnly {
		if opts.Settings == nil {
			opts.Settings = clickhouse.Settings{}
		}
		opts.Settings["readonly"] = 1
	}
	return &session{dsn: dsn, opts: opts}, nil
}

func (s *session) openDB() (*sql.DB, error) {
	if s.opts != nil {
		return clickhouse.OpenDB(s.opts), nil
	}
	return sql.Open("clickhouse", s.dsn)
}

func (s *session) Open(ctx context.Context) error {
	db, err := s.openDB()
	if err != nil {
		return err
	}
	// USE 只作用于一条连接；主连接池限制为 1 条，切换库后保持一致。
	db.SetMaxOpenConns(1)
	// 元数据用独立连接：用户长查询/导出不会把字段目录排在后面。
	metaDB, err := s.openDB()
	if err != nil {
		_ = db.Close()
		return err
	}
	metaDB.SetMaxOpenConns(1)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		_ = metaDB.Close()
		return fmt.Errorf("clickhouse: %w", err)
	}
	if err := metaDB.PingContext(ctx); err != nil {
		_ = db.Close()
		_ = metaDB.Close()
		return fmt.Errorf("clickhouse: %w", err)
	}
	s.mu.Lock()
	s.db, s.metaDB = db, metaDB
	s.mu.Unlock()
	return nil
}

func (s *session) Close() error {
	s.mu.Lock()
	db, metaDB := s.db, s.metaDB
	s.db, s.metaDB = nil, nil
	s.mu.Unlock()
	var err error
	if db != nil {
		err = db.Close()
	}
	if metaDB != nil {
		if e := metaDB.Close(); err == nil {
			err = e
		}
	}
	return err
}

// metaConn 返回元数据连接池；测试/旧路径没有独立连接时退回主连接。
func (s *session) metaConn() (*sql.DB, error) {
	s.mu.Lock()
	db := s.metaDB
	if db == nil {
		db = s.db
	}
	s.mu.Unlock()
	if db == nil {
		return nil, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	return db, nil
}

// metaSchema 解析元数据查询要用的库；只短暂持有状态锁。
func (s *session) metaSchema(ctx context.Context, database string) (string, error) {
	if database != "" {
		return database, nil
	}
	s.mu.Lock()
	schema := s.schema
	s.mu.Unlock()
	if schema != "" {
		return schema, nil
	}
	db, err := s.metaConn()
	if err != nil {
		return "", err
	}
	var name sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT currentDatabase()`).Scan(&name); err != nil {
		return "", err
	}
	if !name.Valid {
		return "", nil
	}
	return name.String, nil
}

func (s *session) Caps() engine.Capabilities {
	return engine.CapObjects | engine.CapColumns | engine.CapIndexes | engine.CapFetchMore | engine.CapObjectDDL | engine.CapObjectStats | engine.CapExplain
}

// ServerInfo 返回当前库名与 ClickHouse 版本。
func (s *session) ServerInfo(ctx context.Context) (engine.ServerInfo, error) {
	db, err := s.metaConn()
	if err != nil {
		return engine.ServerInfo{}, err
	}
	s.metaMu.Lock()
	defer s.metaMu.Unlock()
	var version, database string
	if err := db.QueryRowContext(ctx, "SELECT version(), currentDatabase()").Scan(&version, &database); err != nil {
		return engine.ServerInfo{}, err
	}
	return engine.ServerInfo{Database: database, Version: version}, nil
}

// Explain 返回 ClickHouse 的 JSON 计划；暂不执行 EXPLAIN ANALYZE。
func (s *session) Explain(ctx context.Context, query string, opts engine.ExplainOptions) (*engine.QueryResult, error) {
	if opts.Analyze {
		return nil, engine.NewUserError(engine.ErrAnalyzeUnsupported, "")
	}
	return s.RunStatement(ctx, "EXPLAIN json=1 "+query)
}

func (s *session) RunStatement(parent context.Context, query string) (*engine.QueryResult, error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	s.mu.Lock()
	db, schema := s.db, s.schema
	s.mu.Unlock()
	if db == nil {
		return nil, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	// 每次语句自己拿一条连接并应用当前库：连接池里的 USE 不会跨连接生效，
	// 同时不再持有会话锁，元数据走独立连接时不会排队。
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if schema != "" {
		if _, err := conn.ExecContext(ctx, "USE "+quoteIdent(schema)); err != nil {
			return nil, err
		}
	}
	execStart := time.Now()
	rows, err := conn.QueryContext(ctx, query)
	if err != nil {
		if res, eerr := conn.ExecContext(ctx, query); eerr == nil {
			n, _ := res.RowsAffected()
			return &engine.QueryResult{Affected: n, ExecDuration: time.Since(execStart)}, nil
		}
		return nil, err
	}
	execDur := time.Since(execStart)
	fetchStart := time.Now()
	// 读满一页后先取消再 Close：clickhouse-go 的 Rows.Close 会把剩余流读完，
	// 大结果集下会凭空卡好几秒。取消让驱动放弃未读数据。
	cutOff := false
	defer func() {
		if cutOff {
			cancel()
		}
		_ = rows.Close()
	}()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	out := &engine.QueryResult{Columns: cols, IsQuery: true, ExecDuration: execDur}
	if cts, err := rows.ColumnTypes(); err == nil && len(cts) == len(cols) {
		out.ColumnTypes = make([]string, len(cols))
		for i, ct := range cts {
			out.ColumnTypes[i] = ct.DatabaseTypeName()
		}
	}
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	total := 0
	rowCost := engine.ResultRowCost(len(cols))
	limit := engine.PageSize(ctx)
	for rows.Next() {
		if len(out.Rows) >= limit {
			out.HasMore, cutOff = true, true
			engine.ReportProgress(ctx, engine.QueryProgress{Rows: len(out.Rows), Bytes: int64(total)})
			break
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		for i, v := range vals {
			switch t := v.(type) {
			case string:
				if len(t) > maxCellBytes {
					t = trimStr(t, maxCellBytes)
					vals[i] = t
					out.Truncated = true
				}
				total += len(t)
			case []byte:
				if len(t) > maxCellBytes {
					t = trimBytes(t, maxCellBytes)
					vals[i] = append([]byte(nil), t...)
					out.Truncated = true
				}
				total += len(t)
			}
		}
		total += rowCost
		out.Rows = append(out.Rows, append([]any(nil), vals...))
		if len(out.Rows) == 1 || len(out.Rows)%64 == 0 {
			engine.ReportProgress(ctx, engine.QueryProgress{Rows: len(out.Rows), Bytes: int64(total)})
		}
		if total > engine.ResultBudget(ctx) {
			out.Truncated, cutOff = true, true
			engine.ReportProgress(ctx, engine.QueryProgress{Rows: len(out.Rows), Bytes: int64(total)})
			break
		}
	}
	// 主动掐断后 rows.Err() 必然是取消错误，别把它当成查询失败。
	if !cutOff {
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	out.FetchDuration = time.Since(fetchStart)
	return out, nil
}

func trimStr(s string, max int) string {
	if len(s) <= max {
		return s
	}
	for max > 0 && s[max]&0xC0 == 0x80 {
		max--
	}
	return s[:max]
}

func trimBytes(b []byte, max int) []byte {
	if len(b) <= max {
		return b
	}
	for max > 0 && b[max]&0xC0 == 0x80 {
		max--
	}
	return b[:max]
}

// clickhouseSchemasQuery 列出所有库（含 system / INFORMATION_SCHEMA），用户库排在前面。
const clickhouseSchemasQuery = `SELECT name FROM system.databases
	ORDER BY name IN ('system','INFORMATION_SCHEMA','information_schema'), name`

// Schemas 列出可切换的库（含内置系统库）。
func (s *session) Schemas(ctx context.Context) ([]string, error) {
	db, err := s.metaConn()
	if err != nil {
		return nil, err
	}
	s.metaMu.Lock()
	defer s.metaMu.Unlock()
	rows, err := db.QueryContext(ctx, clickhouseSchemasQuery)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

// UseSchema 切换当前库。校验用一条独立连接，不持有会话锁，
// 避免后台元数据在这里排队。
func (s *session) UseSchema(ctx context.Context, schema string) error {
	s.mu.Lock()
	db, prev := s.db, s.schema
	s.schema = schema
	s.mu.Unlock()
	if db == nil {
		return engine.NewUserError(engine.ErrSessionClosed, "")
	}
	if schema == "" {
		return nil
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "USE "+quoteIdent(schema)); err != nil {
		s.mu.Lock()
		if s.schema == schema {
			s.schema = prev
		}
		s.mu.Unlock()
		return err
	}
	return nil
}

// ActiveSchema 返回当前库；没有时返回空串。
func (s *session) ActiveSchema(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return "", engine.NewUserError(engine.ErrSessionClosed, "")
	}
	if s.schema != "" {
		return s.schema, nil
	}
	return s.currentDatabaseLocked(ctx)
}

func (s *session) currentDatabaseLocked(ctx context.Context) (string, error) {
	var name sql.NullString
	if err := s.db.QueryRowContext(ctx, `SELECT currentDatabase()`).Scan(&name); err != nil {
		return "", err
	}
	if !name.Valid {
		return "", nil
	}
	return name.String, nil
}

// clickhouseObjectClause 返回某类对象的 engine 过滤条件。
func clickhouseObjectClause(kind engine.ObjectKind) (string, error) {
	switch kind {
	case engine.ObjectTable:
		return "engine NOT IN ('View','MaterializedView')", nil
	case engine.ObjectView:
		return "engine = 'View'", nil
	case engine.ObjectMaterializedView:
		return "engine = 'MaterializedView'", nil
	case engine.ObjectIndex:
		return "", nil // ClickHouse 无索引对象
	default:
		return "", fmt.Errorf("clickhouse: unknown object kind %d", kind)
	}
}

// ObjectCounts 只查 system.tables 的计数，供大库树分组标题使用。
func (s *session) ObjectCounts(ctx context.Context, database string) (map[engine.ObjectKind]int, error) {
	db, err := s.metaConn()
	if err != nil {
		return nil, err
	}
	s.metaMu.Lock()
	defer s.metaMu.Unlock()
	database, err = s.metaSchema(ctx, database)
	if err != nil {
		return nil, err
	}
	q := `SELECT countIf(engine NOT IN ('View','MaterializedView')),
	             countIf(engine = 'View'),
	             countIf(engine = 'MaterializedView')
	      FROM system.tables WHERE is_temporary = 0`
	var args []any
	if database != "" {
		q += ` AND database = ?`
		args = append(args, database)
	} else {
		q += ` AND database = currentDatabase()`
	}
	var tables, views, matviews, dictionaries uint64
	if err := db.QueryRowContext(ctx, q, args...).Scan(&tables, &views, &matviews); err != nil {
		return nil, err
	}
	dictQuery := `SELECT count(*) FROM system.dictionaries`
	dictArgs := []any(nil)
	if database != "" {
		dictQuery += ` WHERE database = ?`
		dictArgs = append(dictArgs, database)
	} else {
		dictQuery += ` WHERE database = currentDatabase()`
	}
	if err := db.QueryRowContext(ctx, dictQuery, dictArgs...).Scan(&dictionaries); err != nil {
		return nil, err
	}
	return map[engine.ObjectKind]int{
		engine.ObjectTable:            int(tables),
		engine.ObjectView:             int(views),
		engine.ObjectMaterializedView: int(matviews),
		engine.ObjectDictionary:       int(dictionaries),
		engine.ObjectIndex:            0,
	}, nil
}

// ObjectsPage 按页列出某库的表/视图/物化视图/字典；limit <= 0 表示不分页。
func (s *session) ObjectsPage(ctx context.Context, database string, kind engine.ObjectKind, offset, limit int) ([]engine.DBObject, error) {
	if kind == engine.ObjectIndex {
		return []engine.DBObject{}, nil
	}
	var clause string
	var err error
	if kind != engine.ObjectDictionary {
		clause, err = clickhouseObjectClause(kind)
		if err != nil {
			return nil, err
		}
	}
	db, err := s.metaConn()
	if err != nil {
		return nil, err
	}
	s.metaMu.Lock()
	defer s.metaMu.Unlock()
	database, err = s.metaSchema(ctx, database)
	if err != nil {
		return nil, err
	}
	var q string
	var args []any
	if kind == engine.ObjectDictionary {
		q = `SELECT name, comment FROM system.dictionaries`
		if database != "" {
			q += ` WHERE database = ?`
			args = append(args, database)
		} else {
			q += ` WHERE database = currentDatabase()`
		}
	} else {
		q = `SELECT name, comment FROM system.tables WHERE is_temporary = 0 AND ` + clause
		if database != "" {
			q += ` AND database = ?`
			args = append(args, database)
		} else {
			q += ` AND database = currentDatabase()`
		}
	}
	q += ` ORDER BY name`
	if limit > 0 {
		if offset < 0 {
			offset = 0
		}
		q += ` LIMIT ? OFFSET ?`
		args = append(args, limit, offset)
	}
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []engine.DBObject
	for rows.Next() {
		var name, comment string
		if err := rows.Scan(&name, &comment); err != nil {
			return nil, err
		}
		out = append(out, engine.DBObject{Kind: kind, Name: name, Schema: database, Comment: comment})
	}
	return out, rows.Err()
}

// ObjectsIn 列出某库的表/视图。
func (s *session) ObjectsIn(ctx context.Context, database string, kind engine.ObjectKind) ([]engine.DBObject, error) {
	return s.ObjectsPage(ctx, database, kind, 0, 0)
}

// ObjectDDL 用 SHOW CREATE TABLE 取建表语句。

// ObjectDDLIn 按库取 DDL。
func (s *session) ObjectDDLIn(ctx context.Context, schema string, obj engine.DBObject) (string, error) {
	db, err := s.metaConn()
	if err != nil {
		return "", err
	}
	s.metaMu.Lock()
	defer s.metaMu.Unlock()
	return s.objectDDL(ctx, db, schema, obj)
}

func (s *session) objectDDL(ctx context.Context, db *sql.DB, schema string, obj engine.DBObject) (string, error) {
	if obj.Kind != engine.ObjectTable && obj.Kind != engine.ObjectView &&
		obj.Kind != engine.ObjectMaterializedView && obj.Kind != engine.ObjectDictionary {
		return "", engine.NewUserError(engine.ErrDDLUnsupported, "")
	}
	name := obj.Name
	schema, err := s.metaSchema(ctx, schema)
	if err != nil {
		return "", err
	}
	qualified := quoteIdent(name)
	if schema != "" {
		qualified = quoteIdent(schema) + "." + qualified
	}
	stmt := "SHOW CREATE TABLE "
	if obj.Kind == engine.ObjectDictionary {
		stmt = "SHOW CREATE DICTIONARY "
	}
	q := stmt + qualified
	rows, err := db.QueryContext(ctx, q)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return "", err
	}
	if !rows.Next() {
		return "", engine.NewUserError(engine.ErrDDLNotFound, name)
	}
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := rows.Scan(ptrs...); err != nil {
		return "", err
	}
	for i := len(vals) - 1; i >= 0; i-- {
		switch t := vals[i].(type) {
		case string:
			return t, nil
		case []byte:
			return string(t), nil
		}
	}
	return "", engine.NewUserError(engine.ErrDDLNotFound, name)
}

func quoteIdent(name string) string { return engine.QuoteIdent("clickhouse", name) }

// ColumnsIn 按库列出列；多库补全走这里。
func (s *session) ColumnsIn(ctx context.Context, schema, table string) ([]engine.Column, error) {
	db, err := s.metaConn()
	if err != nil {
		return nil, err
	}
	s.metaMu.Lock()
	defer s.metaMu.Unlock()
	return s.columns(ctx, db, schema, table)
}

func (s *session) columns(ctx context.Context, db *sql.DB, schema, table string) ([]engine.Column, error) {
	database, err := s.metaSchema(ctx, schema)
	if err != nil {
		return nil, err
	}
	const q = `SELECT name, type, ifNull(comment, '') FROM system.columns WHERE database = ? AND table = ? ORDER BY position`
	rows, err := db.QueryContext(ctx, q, database, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []engine.Column
	for rows.Next() {
		var name, typ, comment string
		if err := rows.Scan(&name, &typ, &comment); err != nil {
			return nil, err
		}
		out = append(out, engine.Column{Name: name, Type: typ, Comment: comment})
	}
	return out, rows.Err()
}

// Indexes 列出一个表的数据跳过索引（system.data_skipping_indices）。

// IndexesIn 按库列出索引。
func (s *session) IndexesIn(ctx context.Context, schema, table string) ([]engine.Index, error) {
	db, err := s.metaConn()
	if err != nil {
		return nil, err
	}
	s.metaMu.Lock()
	defer s.metaMu.Unlock()
	return s.indexes(ctx, db, schema, table)
}

func (s *session) indexes(ctx context.Context, db *sql.DB, schema, table string) ([]engine.Index, error) {
	database, err := s.metaSchema(ctx, schema)
	if err != nil {
		return nil, err
	}
	const q = `SELECT name, type, expr FROM system.data_skipping_indices
		WHERE database = ? AND table = ? ORDER BY name`
	rows, err := db.QueryContext(ctx, q, database, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []engine.Index
	for rows.Next() {
		var name, typ, expr string
		if err := rows.Scan(&name, &typ, &expr); err != nil {
			return nil, err
		}
		out = append(out, engine.Index{Name: name, Type: typ, Columns: []string{expr}})
	}
	return out, rows.Err()
}

func (s *session) Stream(ctx context.Context, query string, onColumns func([]string) error, onRow func([]any) error) error {
	s.mu.Lock()
	db, schema := s.db, s.schema
	s.mu.Unlock()
	if db == nil {
		return engine.NewUserError(engine.ErrSessionClosed, "")
	}
	// 导出与用户语句一样按连接应用当前库；元数据走 metaDB，不受这里影响。
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if schema != "" {
		if _, err := conn.ExecContext(ctx, "USE "+quoteIdent(schema)); err != nil {
			return err
		}
	}
	rows, err := conn.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return err
	}
	if onColumns != nil {
		if err := onColumns(cols); err != nil {
			return err
		}
	}
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return err
		}
		for i, v := range vals {
			if b, ok := v.([]byte); ok {
				vals[i] = append([]byte(nil), b...)
			}
		}
		if err := onRow(vals); err != nil {
			return err
		}
	}
	return rows.Err()
}
