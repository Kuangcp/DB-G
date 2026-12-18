// Package postgres 提供 PostgreSQL 数据源（pgx stdlib 驱动）。
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"db-g/driver/internal/tlsconf"
	"db-g/engine"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

const maxCellBytes = 1 << 20

func init() {
	engine.Register("postgres", pgDriverMeta("postgres", 30, "PostgreSQL"), openSession)
}

// pgObjectTypes 是 PostgreSQL 协议族的对象树类型；TimescaleDB / Neon / Supabase 相同。
var pgObjectTypes = []engine.ObjectType{
	{Kind: engine.ObjectTable, DDL: true},
	{Kind: engine.ObjectView, DDL: true},
	{Kind: engine.ObjectIndex, DDL: true},
	{Kind: engine.ObjectTrigger, DDL: true},
	{Kind: engine.ObjectFunction, DDL: true},
	{Kind: engine.ObjectProcedure, DDL: true},
	{Kind: engine.ObjectSequence, DDL: true},
	{Kind: engine.ObjectMaterializedView, DDL: true},
}

// pgDriverMeta 构造 PostgreSQL 协议族的元数据；托管 PG 服务只是连接参数不同，
// 会话实现完全复用，所以这里只换产品名、顺序与默认端口。
func pgDriverMeta(kind string, order int, label string) engine.DriverMeta {
	return engine.DriverMeta{
		Order: order, Label: label, DefaultPort: 5432,
		QuoteIdent:  engine.QuoteIdentFunc(kind),
		Monitor:     true,
		Dump:        true,
		ObjectTypes: pgObjectTypes,
	}
}

type session struct {
	dsn      string
	cfg      *pgx.ConnConfig // TLS 时用 ParseConfig 得到的连接配置
	db       *sql.DB
	mu       sync.Mutex
	schema   string // 期望的 search_path 首项（UseSchema 设置）
	applied  string // 已应用到连接池的 schema
	readOnly bool

	// monitorLegacyWait 记录监控会话是否已回退到 PG<9.6 的 waiting 列。
	monitorLegacyWait atomic.Bool

	// generationOnce 缓存是否支持 PG 12+ 的生成列目录字段（is_generated/attgenerated）。
	generationOnce sync.Once
	generationOK   bool
}

func openSession(p engine.Profile) (engine.Session, error) {
	dsn := p.DSN
	if dsn == "" {
		u := url.URL{Scheme: "postgres", Host: fmt.Sprintf("%s:%d", p.Host, p.Port)}
		if p.User != "" {
			if p.Password != "" {
				u.User = url.UserPassword(p.User, p.Password)
			} else {
				u.User = url.User(p.User)
			}
		}
		u.Path = "/" + p.Database
		// 默认不加密；勾选 SSL 后强制校验证书链与主机名，用户参数仍可覆盖 sslmode。
		sslmode := "disable"
		if p.TLS {
			sslmode = "verify-full"
		}
		q := url.Values{"sslmode": {sslmode}}
		params, err := engine.Params(p.Params)
		if err != nil {
			return nil, fmt.Errorf("postgres: %w", err)
		}
		for k, v := range params {
			q.Set(k, v)
		}
		if q.Get("application_name") == "" {
			q.Set("application_name", "db-g")
		}
		u.RawQuery = q.Encode()
		dsn = u.String()
	}
	if !p.TLS {
		return &session{dsn: dsn, readOnly: p.ReadOnly}, nil
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("postgres: %w", err)
	}
	serverName := p.Host
	if cfg.TLSConfig != nil && cfg.TLSConfig.ServerName != "" {
		serverName = cfg.TLSConfig.ServerName
	}
	tlsCfg, err := tlsconf.ConfigForHost(p.TLSCA, p.TLSInsecure, serverName)
	if err != nil {
		return nil, fmt.Errorf("postgres: %w", err)
	}
	cfg.TLSConfig = tlsCfg
	return &session{dsn: dsn, cfg: cfg, readOnly: p.ReadOnly}, nil
}

func (s *session) Open(ctx context.Context) error {
	var (
		db  *sql.DB
		err error
	)
	if s.cfg != nil {
		db = stdlib.OpenDB(*s.cfg)
	} else {
		db, err = sql.Open("pgx", s.dsn)
		if err != nil {
			return err
		}
	}
	// SET search_path 只作用于一条连接；限制为 1 条，切换 schema 后连接池保持一致。
	db.SetMaxOpenConns(1)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return fmt.Errorf("postgres: %w", err)
	}
	if s.readOnly {
		// 两个设置都写：default_transaction_read_only 覆盖后续事务，
		// SESSION CHARACTERISTICS 明确当前会话的默认访问模式。
		for _, stmt := range []string{
			"SET default_transaction_read_only = on",
			"SET SESSION CHARACTERISTICS AS TRANSACTION READ ONLY",
		} {
			if _, err := db.ExecContext(ctx, stmt); err != nil {
				_ = db.Close()
				return fmt.Errorf("postgres: enable read-only: %w", err)
			}
		}
	}
	s.db = db
	return nil
}

func (s *session) Close() error {
	if s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *session) Caps() engine.Capabilities {
	return engine.CapObjects | engine.CapColumns | engine.CapIndexes | engine.CapFetchMore | engine.CapEditableResult | engine.CapObjectDDL | engine.CapObjectStats | engine.CapExplain | engine.CapExplainAnalyze | engine.CapForeignKeys
}

// ServerInfo 返回当前库名与 PostgreSQL 版本（server_version 是短版本号）。
func (s *session) ServerInfo(ctx context.Context) (engine.ServerInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return engine.ServerInfo{}, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	var version, database string
	if err := s.db.QueryRowContext(ctx,
		"SELECT current_setting('server_version'), current_database()").Scan(&version, &database); err != nil {
		return engine.ServerInfo{}, err
	}
	return engine.ServerInfo{Database: database, Version: version}, nil
}

// Explain 返回 PostgreSQL 的 JSON 执行计划；ANALYZE 会真实执行查询。
func (s *session) Explain(ctx context.Context, query string, opts engine.ExplainOptions) (*engine.QueryResult, error) {
	sql := "EXPLAIN (FORMAT JSON"
	if opts.Analyze {
		sql += ", ANALYZE"
		if opts.Buffers {
			sql += ", BUFFERS"
		}
	}
	sql += ") " + query
	return s.RunStatement(ctx, sql)
}

func (s *session) RunStatement(parent context.Context, query string) (*engine.QueryResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	if err := s.applySchemaLocked(ctx); err != nil {
		return nil, err
	}
	if !isQueryLike(query) {
		execStart := time.Now()
		res, err := s.db.ExecContext(ctx, query)
		if err != nil {
			return nil, err
		}
		n, _ := res.RowsAffected()
		return &engine.QueryResult{Affected: n, ExecDuration: time.Since(execStart)}, nil
	}
	return s.query(ctx, cancel, query)
}

// query 执行返回结果集的语句；调用方必须持有 s.mu。
func (s *session) query(ctx context.Context, cancel context.CancelFunc, query string) (*engine.QueryResult, error) {
	execStart := time.Now()
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	execDur := time.Since(execStart)
	fetchStart := time.Now()
	// 读满一页后先取消再 Close：pgx 的 Rows.Close 会把剩余结果集一直读到
	// CommandComplete，大结果集下会凭空卡好几秒。取消让驱动放弃未读数据。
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

// isQueryLike 判断语句是否走 Query 路径。写语句走 Exec，避免 Query 失败后
// 再 Exec 造成同一条语句执行两次（取消/超时尤其明显）。
func isQueryLike(q string) bool {
	q = strings.TrimSpace(q)
	for {
		switch {
		case strings.HasPrefix(q, "--"):
			if i := strings.IndexByte(q, '\n'); i >= 0 {
				q = strings.TrimSpace(q[i+1:])
				continue
			}
			return false
		case strings.HasPrefix(q, "/*"):
			if i := strings.Index(q, "*/"); i >= 0 {
				q = strings.TrimSpace(q[i+2:])
				continue
			}
			return false
		}
		break
	}
	fields := strings.Fields(q)
	if len(fields) == 0 {
		return false
	}
	switch strings.ToUpper(fields[0]) {
	case "SELECT", "WITH", "EXPLAIN", "SHOW", "VALUES", "TABLE":
		return true
	}
	return strings.Contains(strings.ToUpper(q), "RETURNING")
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

// pgSchemasQuery 列出可切换的 schema（含 pg_catalog / information_schema）；
// 用户 schema 排在系统 schema 前面，临时/TOAST schema 仍排除。
const pgSchemasQuery = `SELECT schema_name FROM information_schema.schemata
	WHERE (schema_name NOT LIKE 'pg_%' OR schema_name = 'pg_catalog')
	ORDER BY schema_name IN ('pg_catalog','information_schema'), schema_name`

// Schemas 列出可切换的 schema（含内置系统 schema）。
func (s *session) Schemas(ctx context.Context) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	rows, err := s.db.QueryContext(ctx, pgSchemasQuery)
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

// applySchemaLocked 把期望的 schema 设为 search_path 首项（连接池只有一条连接）。
func (s *session) applySchemaLocked(ctx context.Context) error {
	if s.db == nil || s.schema == "" || s.schema == s.applied {
		return nil
	}
	if _, err := s.db.ExecContext(ctx, "SET search_path TO "+quoteIdent(s.schema)); err != nil {
		return err
	}
	s.applied = s.schema
	return nil
}

// UseSchema 切换当前 schema（SET search_path）；未限定 schema 的表名随之解析。
func (s *session) UseSchema(ctx context.Context, schema string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return engine.NewUserError(engine.ErrSessionClosed, "")
	}
	s.schema = schema
	return s.applySchemaLocked(ctx)
}

// ActiveSchema 返回当前 search_path 的 schema；没有时返回空串。
func (s *session) ActiveSchema(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return "", engine.NewUserError(engine.ErrSessionClosed, "")
	}
	if s.schema != "" {
		return s.schema, nil
	}
	var name sql.NullString
	if err := s.db.QueryRowContext(ctx, `SELECT current_schema()`).Scan(&name); err != nil {
		return "", err
	}
	if !name.Valid {
		return "", nil
	}
	return name.String, nil
}

// schemaLocked 解析要用的 schema：显式传入优先，其次 UseSchema 设置，最后 current_schema()。
func (s *session) schemaLocked(ctx context.Context, schema string) (string, error) {
	if schema != "" {
		return schema, nil
	}
	if s.schema != "" {
		return s.schema, nil
	}
	var name sql.NullString
	if err := s.db.QueryRowContext(ctx, `SELECT current_schema()`).Scan(&name); err != nil {
		return "", err
	}
	if !name.Valid {
		return "", nil
	}
	return name.String, nil
}

// pgObjectQuery 统一返回 name, owner, signature, comment 四列；owner 只有触发器有
// （所属表），signature 只有例程有（identity arguments，用于区分重载），comment 取
// 对象注释（pg_description），没有注释时为空。
func pgObjectQuery(kind engine.ObjectKind) (string, error) {
	switch kind {
	case engine.ObjectTable:
		return `SELECT c.relname, '', '',
       COALESCE(obj_description(c.oid, 'pg_class'), '')
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1 AND c.relkind IN ('r', 'p')`, nil
	case engine.ObjectView:
		return `SELECT c.relname, '', '',
       COALESCE(obj_description(c.oid, 'pg_class'), '')
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1 AND c.relkind = 'v'`, nil
	case engine.ObjectIndex:
		return `SELECT c.relname, t.relname, '',
       COALESCE(obj_description(c.oid, 'pg_class'), '')
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
JOIN pg_index i ON i.indexrelid = c.oid
JOIN pg_class t ON t.oid = i.indrelid
WHERE n.nspname = $1 AND c.relkind = 'i'`, nil
	case engine.ObjectTrigger:
		return `SELECT t.tgname, c.relname, '',
       COALESCE(obj_description(t.oid, 'pg_trigger'), '')
FROM pg_trigger t
JOIN pg_class c ON c.oid = t.tgrelid
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1 AND NOT t.tgisinternal`, nil
	case engine.ObjectFunction:
		return `SELECT p.proname, '', pg_get_function_identity_arguments(p.oid),
       COALESCE(obj_description(p.oid, 'pg_proc'), '')
FROM pg_proc p
JOIN pg_namespace n ON n.oid = p.pronamespace
WHERE n.nspname = $1 AND p.prokind = 'f'`, nil
	case engine.ObjectProcedure:
		return `SELECT p.proname, '', pg_get_function_identity_arguments(p.oid),
       COALESCE(obj_description(p.oid, 'pg_proc'), '')
FROM pg_proc p
JOIN pg_namespace n ON n.oid = p.pronamespace
WHERE n.nspname = $1 AND p.prokind = 'p'`, nil
	case engine.ObjectSequence:
		return `SELECT c.relname, '', '',
       COALESCE(obj_description(c.oid, 'pg_class'), '')
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1 AND c.relkind = 'S'`, nil
	case engine.ObjectMaterializedView:
		return `SELECT matviewname, '', '',
       COALESCE(obj_description(format('%I.%I', schemaname, matviewname)::regclass, 'pg_class'), '')
FROM pg_matviews WHERE schemaname = $1`, nil
	default:
		return "", fmt.Errorf("postgres: unknown object kind %d", kind)
	}
}

// ObjectCounts 只查系统目录的计数，供大库树分组标题使用。
func (s *session) ObjectCounts(ctx context.Context, schema string) (map[engine.ObjectKind]int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	schema, err := s.schemaLocked(ctx, schema)
	if err != nil {
		return nil, err
	}
	out := map[engine.ObjectKind]int{}
	var tables, views int
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FILTER (WHERE c.relkind IN ('r', 'p')),
		        count(*) FILTER (WHERE c.relkind = 'v')
		 FROM pg_class c
		 JOIN pg_namespace n ON n.oid = c.relnamespace
		 WHERE n.nspname = $1`, schema).Scan(&tables, &views); err != nil {
		return nil, err
	}
	out[engine.ObjectTable] = tables
	out[engine.ObjectView] = views
	var indexes int
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM pg_indexes WHERE schemaname = $1`, schema).Scan(&indexes); err != nil {
		return nil, err
	}
	out[engine.ObjectIndex] = indexes
	var triggers int
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM pg_trigger t
		 JOIN pg_class c ON c.oid = t.tgrelid
		 JOIN pg_namespace n ON n.oid = c.relnamespace
		 WHERE n.nspname = $1 AND NOT t.tgisinternal`, schema).Scan(&triggers); err != nil {
		return nil, err
	}
	out[engine.ObjectTrigger] = triggers
	var functions, procedures int
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FILTER (WHERE p.prokind = 'f'),
		        count(*) FILTER (WHERE p.prokind = 'p')
		 FROM pg_proc p
		 JOIN pg_namespace n ON n.oid = p.pronamespace
		 WHERE n.nspname = $1`, schema).Scan(&functions, &procedures); err != nil {
		return nil, err
	}
	out[engine.ObjectFunction] = functions
	out[engine.ObjectProcedure] = procedures
	var sequences, matviews int
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM pg_class c
		 JOIN pg_namespace n ON n.oid = c.relnamespace
		 WHERE n.nspname = $1 AND c.relkind = 'S'`, schema).Scan(&sequences); err != nil {
		return nil, err
	}
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM pg_matviews WHERE schemaname = $1`, schema).Scan(&matviews); err != nil {
		return nil, err
	}
	out[engine.ObjectSequence] = sequences
	out[engine.ObjectMaterializedView] = matviews
	return out, nil
}

// ObjectsPage 按页列出某 schema 的对象；limit <= 0 表示不分页。
func (s *session) ObjectsPage(ctx context.Context, schema string, kind engine.ObjectKind, offset, limit int) ([]engine.DBObject, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	schema, err := s.schemaLocked(ctx, schema)
	if err != nil {
		return nil, err
	}
	q, err := pgObjectQuery(kind)
	if err != nil {
		return nil, err
	}
	q += ` ORDER BY 1, 2, 3`
	args := []any{schema}
	if limit > 0 {
		if offset < 0 {
			offset = 0
		}
		q += ` LIMIT $2 OFFSET $3`
		args = append(args, limit, offset)
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []engine.DBObject
	for rows.Next() {
		var name, owner, signature, comment string
		if err := rows.Scan(&name, &owner, &signature, &comment); err != nil {
			return nil, err
		}
		out = append(out, engine.DBObject{Kind: kind, Name: name, Schema: schema, Owner: owner, Signature: signature, Comment: comment})
	}
	return out, rows.Err()
}

// ObjectsIn 列出某 schema 的表/视图/索引/触发器/函数/过程。
func (s *session) ObjectsIn(ctx context.Context, schema string, kind engine.ObjectKind) ([]engine.DBObject, error) {
	return s.ObjectsPage(ctx, schema, kind, 0, 0)
}

// ObjectDDL 尽力拼出建表语句（列/类型/非空/默认/主键）；视图用 pg_get_viewdef。

// sequenceDDL 用目录里的属性重建 CREATE SEQUENCE；information_schema.sequences
// 不暴露 CACHE，注释里明确说明这是重建结果。
func sequenceDDL(schema, name, start, min, max, inc string, cycle bool, owner string) string {
	var b strings.Builder
	b.WriteString("-- Reconstructed from information_schema.sequences; CACHE is omitted.\n")
	fmt.Fprintf(&b, "CREATE SEQUENCE %s.%s", quoteIdent(schema), quoteIdent(name))
	if inc != "" {
		b.WriteString(" INCREMENT BY " + inc)
	}
	if min != "" {
		b.WriteString(" MINVALUE " + min)
	}
	if max != "" {
		b.WriteString(" MAXVALUE " + max)
	}
	if start != "" {
		b.WriteString(" START WITH " + start)
	}
	if cycle {
		b.WriteString(" CYCLE")
	}
	if owner != "" {
		b.WriteString(" OWNED BY " + owner)
	}
	b.WriteString(";")
	return b.String()
}

// materializedViewDDL 重建物化视图定义；存储参数与 WITH NO DATA 不在目录里单独暴露。
func materializedViewDDL(schema, name, query string) string {
	return fmt.Sprintf("-- Reconstructed from pg_get_viewdef; storage parameters and WITH NO DATA are not included.\nCREATE MATERIALIZED VIEW %s.%s AS\n%s;",
		quoteIdent(schema), quoteIdent(name), strings.TrimRight(query, "; \t\n"))
}

// SequenceValues 返回 schema 下已经有值的序列；重建数据后用它推进序列。
func (s *session) SequenceValues(ctx context.Context, schema string) ([]engine.SequenceValue, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	schema, err := s.schemaLocked(ctx, schema)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT sequencename, last_value FROM pg_sequences
		 WHERE schemaname = $1 AND last_value IS NOT NULL ORDER BY sequencename`, schema)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []engine.SequenceValue
	for rows.Next() {
		var name string
		var last int64
		if err := rows.Scan(&name, &last); err != nil {
			return nil, err
		}
		out = append(out, engine.SequenceValue{Schema: schema, Name: name, Last: last, Called: true})
	}
	return out, rows.Err()
}

// ObjectDDLIn 按 schema 取 DDL：对象树跨 schema 时不会拿当前 schema 去查。
func (s *session) ObjectDDLIn(ctx context.Context, schema string, obj engine.DBObject) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.objectDDLLocked(ctx, schema, obj)
}

func (s *session) objectDDLLocked(ctx context.Context, schema string, obj engine.DBObject) (string, error) {
	if s.db == nil {
		return "", engine.NewUserError(engine.ErrSessionClosed, "")
	}
	schema, err := s.schemaLocked(ctx, schema)
	if err != nil {
		return "", err
	}
	kind, name := obj.Kind, obj.Name
	if kind == engine.ObjectIndex {
		var def string
		if err := s.db.QueryRowContext(ctx,
			`SELECT indexdef FROM pg_indexes WHERE schemaname = $1 AND indexname = $2`,
			schema, name).Scan(&def); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return "", engine.NewUserError(engine.ErrDDLNotFound, name)
			}
			return "", err
		}
		return strings.TrimRight(def, "; \t\n") + ";", nil
	}
	if kind == engine.ObjectTrigger {
		args := []any{schema, name}
		q := `SELECT pg_get_triggerdef(t.oid)
FROM pg_trigger t
JOIN pg_class c ON c.oid = t.tgrelid
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1 AND t.tgname = $2 AND NOT t.tgisinternal`
		if obj.Owner != "" {
			q += ` AND c.relname = $3`
			args = append(args, obj.Owner)
		}
		q += ` LIMIT 1`
		var def string
		if err := s.db.QueryRowContext(ctx, q, args...).Scan(&def); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return "", engine.NewUserError(engine.ErrDDLNotFound, name)
			}
			return "", err
		}
		return strings.TrimRight(def, "; \t\n") + ";", nil
	}
	if kind == engine.ObjectFunction || kind == engine.ObjectProcedure {
		prokind := "f"
		if kind == engine.ObjectProcedure {
			prokind = "p"
		}
		args := []any{schema, name, prokind}
		q := `SELECT pg_get_functiondef(p.oid)
FROM pg_proc p
JOIN pg_namespace n ON n.oid = p.pronamespace
WHERE n.nspname = $1 AND p.proname = $2 AND p.prokind = $3`
		if obj.Signature != "" {
			q += ` AND pg_get_function_identity_arguments(p.oid) = $4`
			args = append(args, obj.Signature)
		}
		q += ` LIMIT 1`
		var def string
		if err := s.db.QueryRowContext(ctx, q, args...).Scan(&def); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return "", engine.NewUserError(engine.ErrDDLNotFound, name)
			}
			return "", err
		}
		return strings.TrimRight(def, "; \t\n") + ";", nil
	}
	if kind == engine.ObjectSequence {
		var start, min, max, inc, cycle string
		if err := s.db.QueryRowContext(ctx,
			`SELECT start_value, minimum_value, maximum_value, increment, cycle_option
			 FROM information_schema.sequences
			 WHERE sequence_schema = $1 AND sequence_name = $2`, schema, name).
			Scan(&start, &min, &max, &inc, &cycle); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return "", engine.NewUserError(engine.ErrDDLNotFound, name)
			}
			return "", err
		}
		owner := ""
		var ownerSchema, ownerTable, ownerColumn string
		if err := s.db.QueryRowContext(ctx,
			`SELECT tn.nspname, t.relname, a.attname
			 FROM pg_class c
			 JOIN pg_namespace n ON n.oid = c.relnamespace
			 JOIN pg_depend d ON d.objid = c.oid AND d.classid = 'pg_class'::regclass
			 JOIN pg_class t ON t.oid = d.refobjid
			 JOIN pg_namespace tn ON tn.oid = t.relnamespace
			 JOIN pg_attribute a ON a.attrelid = t.oid AND a.attnum = d.refobjsubid
			 WHERE n.nspname = $1 AND c.relname = $2
			   AND d.refclassid = 'pg_class'::regclass AND d.deptype IN ('a', 'i')
			 LIMIT 1`, schema, name).Scan(&ownerSchema, &ownerTable, &ownerColumn); err == nil {
			owner = quoteIdent(ownerSchema) + "." + quoteIdent(ownerTable) + "." + quoteIdent(ownerColumn)
		}
		return sequenceDDL(schema, name, start, min, max, inc, cycle == "YES", owner), nil
	}
	if kind == engine.ObjectMaterializedView {
		var def string
		err := s.db.QueryRowContext(ctx,
			`SELECT pg_get_viewdef(format('%I.%I', $1::text, $2::text)::regclass, true)`, schema, name).Scan(&def)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return "", engine.NewUserError(engine.ErrDDLNotFound, name)
			}
			return "", err
		}
		return materializedViewDDL(schema, name, def), nil
	}
	// Ctrl+Q 不知道对象类型时按表来问；名字其实是视图就切到视图分支，
	// 否则会用 information_schema.columns 拼出一个假的 CREATE TABLE。
	if kind == engine.ObjectTable {
		var relkind string
		if err := s.db.QueryRowContext(ctx,
			`SELECT c.relkind FROM pg_class c
			 JOIN pg_namespace n ON n.oid = c.relnamespace
			 WHERE n.nspname = $1 AND c.relname = $2`,
			schema, name).Scan(&relkind); err == nil && relkind == "v" {
			kind = engine.ObjectView
		}
	}
	if kind == engine.ObjectView {
		var def string
		err := s.db.QueryRowContext(ctx,
			`SELECT 'CREATE OR REPLACE VIEW '||quote_ident($1)||'.'||quote_ident($2)||' AS '||pg_get_viewdef($1||'.'||$2, true)`,
			schema, name).Scan(&def)
		if err != nil {
			return "", err
		}
		return strings.TrimRight(def, "; \t\n") + ";", nil
	}
	if kind != engine.ObjectTable {
		return "", engine.NewUserError(engine.ErrDDLUnsupported, "")
	}
	const q = `
SELECT c.column_name, c.data_type, c.is_nullable = 'YES', coalesce(c.column_default,''), coalesce(c.character_maximum_length,0),
       EXISTS (
         SELECT 1 FROM information_schema.table_constraints tc
         JOIN information_schema.key_column_usage k
           ON k.constraint_name = tc.constraint_name AND k.table_schema = tc.table_schema AND k.table_name = tc.table_name
         WHERE tc.constraint_type='PRIMARY KEY' AND tc.table_schema=$1 AND tc.table_name=$2 AND k.column_name=c.column_name)
FROM information_schema.columns c
WHERE c.table_schema=$1 AND c.table_name=$2 ORDER BY c.ordinal_position`
	rows, err := s.db.QueryContext(ctx, q, schema, name)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	type col struct {
		name, typ, def string
		nullable       bool
		length         int64
		pk             bool
	}
	var cols []col
	for rows.Next() {
		var c col
		if err := rows.Scan(&c.name, &c.typ, &c.nullable, &c.def, &c.length, &c.pk); err != nil {
			return "", err
		}
		cols = append(cols, c)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if len(cols) == 0 {
		return "", engine.NewUserError(engine.ErrDDLNotFound, name)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "CREATE TABLE %s.%s (\n", quoteIdent(schema), quoteIdent(name))
	var pks []string
	for i, c := range cols {
		typ := c.typ
		if c.length > 0 {
			typ = fmt.Sprintf("%s(%d)", typ, c.length)
		}
		fmt.Fprintf(&b, "  %s %s", quoteIdent(c.name), typ)
		if !c.nullable {
			b.WriteString(" NOT NULL")
		}
		if c.def != "" {
			b.WriteString(" DEFAULT " + c.def)
		}
		if c.pk {
			pks = append(pks, quoteIdent(c.name))
		}
		if i < len(cols)-1 || len(pks) > 0 {
			b.WriteString(",")
		}
		b.WriteString("\n")
	}
	if len(pks) > 0 {
		fmt.Fprintf(&b, "  PRIMARY KEY (%s)\n", strings.Join(pks, ", "))
	}
	b.WriteString(");")
	return b.String(), nil
}

func quoteIdent(s string) string { return engine.QuoteIdent("postgres", s) }

// ColumnsIn 按 schema 列出列；多 schema 补全走这里。
func (s *session) ColumnsIn(ctx context.Context, schema, table string) ([]engine.Column, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.columnsLocked(ctx, schema, table)
}

func (s *session) columnsLocked(ctx context.Context, schema, table string) ([]engine.Column, error) {
	if s.db == nil {
		return nil, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	schema, err := s.schemaLocked(ctx, schema)
	if err != nil {
		return nil, err
	}
	generatedExpr := "false"
	if s.generationSupported(ctx) {
		generatedExpr = "c.is_generated = 'ALWAYS'"
	}
	q := fmt.Sprintf(`
SELECT c.column_name, c.data_type, c.is_nullable, %s,
       EXISTS (
         SELECT 1 FROM information_schema.table_constraints tc
         JOIN information_schema.key_column_usage k
           ON k.constraint_name = tc.constraint_name
          AND k.table_schema = tc.table_schema
          AND k.table_name = tc.table_name
         WHERE tc.constraint_type = 'PRIMARY KEY'
           AND tc.table_schema = $1
           AND tc.table_name = c.table_name
           AND k.column_name = c.column_name
       ),
       COALESCE(d.description, '')
FROM information_schema.columns c
LEFT JOIN pg_catalog.pg_namespace n ON n.nspname = c.table_schema
LEFT JOIN pg_catalog.pg_class cl ON cl.relnamespace = n.oid AND cl.relname = c.table_name
LEFT JOIN pg_catalog.pg_description d
       ON d.objoid = cl.oid AND d.objsubid = c.ordinal_position
WHERE c.table_schema = $1 AND c.table_name = $2
ORDER BY c.ordinal_position`, generatedExpr)
	rows, err := s.db.QueryContext(ctx, q, schema, table)
	if err != nil {
		return nil, err
	}
	var out []engine.Column
	for rows.Next() {
		var name, typ, nullable, comment string
		var pk, generated bool
		if err := rows.Scan(&name, &typ, &nullable, &generated, &pk, &comment); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, engine.Column{Name: name, Type: typ, Nullable: nullable == "YES", PrimaryKey: pk, Generated: generated, Comment: comment})
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	if len(out) > 0 {
		return out, nil
	}
	// information_schema.columns 不包含物化视图；退回 pg_attribute 取列。
	generatedFallback := "false"
	if s.generationSupported(ctx) {
		generatedFallback = "a.attgenerated <> ''"
	}
	fallback := fmt.Sprintf(`
SELECT a.attname, format_type(a.atttypid, a.atttypmod), NOT a.attnotnull, %s,
       COALESCE(d.description, '')
FROM pg_catalog.pg_attribute a
JOIN pg_catalog.pg_class c ON c.oid = a.attrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_catalog.pg_description d ON d.objoid = c.oid AND d.objsubid = a.attnum
WHERE n.nspname = $1 AND c.relname = $2 AND a.attnum > 0 AND NOT a.attisdropped
ORDER BY a.attnum`, generatedFallback)
	rows, err = s.db.QueryContext(ctx, fallback, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name, typ, comment string
		var notNull, generated bool
		if err := rows.Scan(&name, &typ, &notNull, &generated, &comment); err != nil {
			return nil, err
		}
		out = append(out, engine.Column{Name: name, Type: typ, Nullable: !notNull, Generated: generated, Comment: comment})
	}
	return out, rows.Err()
}

// generationSupported 报告服务端是否支持生成列目录字段（PG 12+）。
func (s *session) generationSupported(ctx context.Context) bool {
	s.generationOnce.Do(func() {
		var v int
		if err := s.db.QueryRowContext(ctx,
			`SELECT current_setting('server_version_num')::int`).Scan(&v); err != nil {
			return
		}
		s.generationOK = v >= 120000
	})
	return s.generationOK
}

// Indexes 列出一个表的索引。

// IndexesIn 按 schema 列出索引。
func (s *session) IndexesIn(ctx context.Context, schema, table string) ([]engine.Index, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.indexesLocked(ctx, schema, table)
}

func (s *session) indexesLocked(ctx context.Context, schema, table string) ([]engine.Index, error) {
	if s.db == nil {
		return nil, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	schema, err := s.schemaLocked(ctx, schema)
	if err != nil {
		return nil, err
	}
	const q = `
SELECT i.relname, ix.indisunique, ix.indisprimary, am.amname,
       pg_get_indexdef(i.oid, k.ord::int, true),
       COALESCE(pg_get_expr(ix.indpred, ix.indrelid), '')
FROM pg_catalog.pg_class t
JOIN pg_catalog.pg_namespace n ON n.oid = t.relnamespace
JOIN pg_catalog.pg_index ix ON ix.indrelid = t.oid
JOIN pg_catalog.pg_class i ON i.oid = ix.indexrelid
JOIN pg_catalog.pg_am am ON am.oid = i.relam
CROSS JOIN LATERAL unnest(ix.indkey) WITH ORDINALITY AS k(attnum, ord)
WHERE n.nspname = $1 AND t.relname = $2
ORDER BY i.relname, k.ord`
	rows, err := s.db.QueryContext(ctx, q, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []engine.Index
	at := map[string]int{}
	for rows.Next() {
		var name, typ, column, predicate string
		var unique, primary bool
		if err := rows.Scan(&name, &unique, &primary, &typ, &column, &predicate); err != nil {
			return nil, err
		}
		i, ok := at[name]
		if !ok {
			i = len(out)
			at[name] = i
			out = append(out, engine.Index{Name: name, Unique: unique, Primary: primary, Type: typ, Predicate: predicate})
		}
		out[i].Columns = append(out[i].Columns, column)
	}
	return out, rows.Err()
}

func (s *session) Stream(ctx context.Context, query string, onColumns func([]string) error, onRow func([]any) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return engine.NewUserError(engine.ErrSessionClosed, "")
	}
	if err := s.applySchemaLocked(ctx); err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, query)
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

type txWrap struct{ tx *sql.Tx }

func (t *txWrap) Exec(ctx context.Context, query string, args ...any) (int64, error) {
	res, err := t.tx.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
func (t *txWrap) Commit() error   { return t.tx.Commit() }
func (t *txWrap) Rollback() error { return t.tx.Rollback() }

func (s *session) Begin(ctx context.Context) (engine.Tx, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	if err := s.applySchemaLocked(ctx); err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	return &txWrap{tx: tx}, nil
}

var _ = strconv.Itoa
