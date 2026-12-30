package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"db-g/driver/internal/tlsconf"
	"db-g/engine"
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
