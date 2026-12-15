package mysql

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"db-g/driver/internal/tlsconf"
	"db-g/engine"

	"github.com/go-sql-driver/mysql"
)

const maxCellBytes = 1 << 20

func init() {
	engine.Register("mysql", mysqlDriverMeta("mysql", 20, "MySQL", 3306, mysqlObjectTypes), openSession)
}

// mysqlObjectTypes 是 MySQL 协议族的对象树类型；MariaDB 与 MySQL 一致。
var mysqlObjectTypes = []engine.ObjectType{
	{Kind: engine.ObjectTable, DDL: true},
	{Kind: engine.ObjectView, DDL: true},
	{Kind: engine.ObjectIndex, DDL: true},
	{Kind: engine.ObjectTrigger, DDL: true},
	{Kind: engine.ObjectFunction, DDL: true},
	{Kind: engine.ObjectProcedure, DDL: true},
	{Kind: engine.ObjectEvent, DDL: true},
}

// tidbObjectTypes 只含 TiDB 真正实现的对象：触发器/例程/事件在 TiDB 里不存在。
var tidbObjectTypes = []engine.ObjectType{
	{Kind: engine.ObjectTable, DDL: true},
	{Kind: engine.ObjectView, DDL: true},
	{Kind: engine.ObjectIndex, DDL: true},
}

// mysqlDriverMeta 构造 MySQL 协议族的元数据；MariaDB / TiDB 复用同一会话实现，
// 只有产品名、展示顺序、对象类型与 EXPLAIN 方言不同。
func mysqlDriverMeta(kind string, order int, label string, port int, types []engine.ObjectType) engine.DriverMeta {
	return engine.DriverMeta{
		Order: order, Label: label, DefaultPort: port,
		QuoteIdent:              engine.QuoteIdentFunc(kind),
		Monitor:                 true,
		ObjectTypes:             types,
		Dump:                    true,
		TableDDLIncludesIndexes: true,
	}
}

type session struct {
	kind     string // 数据源类型：mysql / mariadb / tidb
	cfg      *mysql.Config
	db       *sql.DB
	mu       sync.Mutex
	schema   string // 期望的当前库（UseSchema 设置）
	applied  string // 已应用到连接池的库
	readOnly bool
}

func openSession(p engine.Profile) (engine.Session, error) {
	cfg := mysql.NewConfig()
	cfg.User = p.User
	cfg.Passwd = p.Password
	cfg.Net = "tcp"
	addr := p.Host
	if addr == "" {
		return nil, engine.NewUserError(engine.ErrHostRequired, "")
	}
	if p.Port > 0 {
		addr += ":" + strconv.Itoa(p.Port)
	}
	cfg.Addr = addr
	cfg.DBName = p.Database
	cfg.ParseTime = true
	cfg.MultiStatements = true
	cfg.Loc = time.Local
	if cfg.Params == nil {
		cfg.Params = map[string]string{}
	}
	cfg.Params["charset"] = "utf8mb4"
	// 额外连接参数排在默认值之后，用户想改 charset/parseTime 之类能覆盖掉。
	params, err := engine.Params(p.Params)
	if err != nil {
		return nil, fmt.Errorf("mysql: %w", err)
	}
	for k, v := range params {
		cfg.Params[k] = v
	}
	// connectionAttributes 是 Config 的独立字段；用户从 Params 传进来时搬过去，
	// 再补上 db-g 的程序名，监控面板据此标记本客户端。
	if v, ok := cfg.Params["connectionAttributes"]; ok {
		cfg.ConnectionAttributes = v
		delete(cfg.Params, "connectionAttributes")
	}
	if cfg.ConnectionAttributes == "" {
		cfg.ConnectionAttributes = "program_name:db-g"
	} else if !strings.Contains(cfg.ConnectionAttributes, "program_name:") {
		cfg.ConnectionAttributes += ",program_name:db-g"
	}
	if p.TLS {
		tlsCfg, err := tlsconf.Config(p.TLSCA, p.TLSInsecure)
		if err != nil {
			return nil, fmt.Errorf("mysql: %w", err)
		}
		// Config.TLS 优先于 tls=... 参数；ServerName 由驱动按地址补。
		cfg.TLS = tlsCfg
	}
	return &session{kind: p.Kind, cfg: cfg, readOnly: p.ReadOnly}, nil
}

func (s *session) Open(ctx context.Context) error {
	db, err := sql.Open("mysql", s.cfg.FormatDSN())
	if err != nil {
		return err
	}
	// USE 只作用于一条连接；限制为 1 条，切换库后连接池里的连接（也只有它）保持一致。
	db.SetMaxOpenConns(1)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return err
	}
	if s.readOnly {
		// 只读事务模式作用于这条连接上的后续 autocommit 事务；不能靠提示词兜底。
		if _, err := db.ExecContext(ctx, "SET SESSION TRANSACTION READ ONLY"); err != nil {
			_ = db.Close()
			return fmt.Errorf("mysql: enable read-only: %w", err)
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
	return engine.CapObjects | engine.CapColumns | engine.CapIndexes | engine.CapFetchMore | engine.CapObjectDDL | engine.CapObjectStats | engine.CapEditableResult | engine.CapExplain | engine.CapExplainAnalyze | engine.CapForeignKeys
}

// ServerInfo 返回当前库名与 MySQL 版本；未选库时 DATABASE() 为 NULL。
func (s *session) ServerInfo(ctx context.Context) (engine.ServerInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return engine.ServerInfo{}, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	var version string
	var database sql.NullString
	if err := s.db.QueryRowContext(ctx, "SELECT VERSION(), DATABASE()").Scan(&version, &database); err != nil {
		return engine.ServerInfo{}, err
	}
	return engine.ServerInfo{Database: database.String, Version: version}, nil
}

// Explain 返回执行计划：MySQL / MariaDB 用 JSON，TiDB 用它的行式树；
// ANALYZE 分别走 EXPLAIN ANALYZE（MySQL、TiDB）与 ANALYZE FORMAT=JSON（MariaDB）。
func (s *session) Explain(ctx context.Context, query string, opts engine.ExplainOptions) (*engine.QueryResult, error) {
	return s.RunStatement(ctx, mysqlExplainSQL(s.kind, query, opts))
}

func mysqlExplainSQL(kind, query string, opts engine.ExplainOptions) string {
	switch kind {
	case "mariadb":
		if opts.Analyze {
			return "ANALYZE FORMAT=JSON " + query
		}
		return "EXPLAIN FORMAT=JSON " + query
	case "tidb":
		if opts.Analyze {
			return "EXPLAIN ANALYZE " + query
		}
		return "EXPLAIN " + query
	}
	if opts.Analyze {
		return "EXPLAIN ANALYZE " + query
	}
	return "EXPLAIN FORMAT=JSON " + query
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
	if isQueryLike(query) {
		return s.query(ctx, query)
	}
	execStart := time.Now()
	res, err := s.db.ExecContext(ctx, query)
	if err != nil {
		return nil, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		n = 0
	}
	return &engine.QueryResult{Affected: n, ExecDuration: time.Since(execStart)}, nil
}

func isQueryLike(q string) bool {
	q = strings.TrimSpace(q)
	if i := strings.IndexFunc(q, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\r' || r == '\n'
	}); i >= 0 {
		q = q[:i]
	}
	switch strings.ToUpper(q) {
	case "SELECT", "WITH", "EXPLAIN", "SHOW", "DESCRIBE", "DESC", "VALUES":
		return true
	}
	return false
}

func (s *session) query(ctx context.Context, query string) (*engine.QueryResult, error) {
	// 读满一页后先取消再 Close：go-sql-driver 的 Rows.Close 会 skipRows 把剩余
	// 结果包全部读完（服务端有多少读多少），大结果集下会凭空卡好几秒。
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	execStart := time.Now()
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	execDur := time.Since(execStart)
	fetchStart := time.Now()
	cutOff := false
	defer func() {
		if cutOff {
			stop()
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
	total := 0
	rowCost := engine.ResultRowCost(len(cols))
	limit := engine.PageSize(ctx)
	for rows.Next() {
		if len(out.Rows) >= limit {
			out.HasMore, cutOff = true, true
			engine.ReportProgress(ctx, engine.QueryProgress{Rows: len(out.Rows), Bytes: int64(total)})
			break
		}
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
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
		out.Rows = append(out.Rows, vals)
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

// quoteIdent 是 MySQL 的标识符引用（库名/表名）。
func quoteIdent(name string) string { return engine.QuoteIdent("mysql", name) }

func trimBytes(b []byte, max int) []byte {
	if len(b) <= max {
		return b
	}
	for max > 0 && b[max]&0xC0 == 0x80 {
		max--
	}
	return b[:max]
}

// mysqlSchemasQuery 列出所有库（含内置库）；用户库排在系统库前面。
const mysqlSchemasQuery = `SELECT schema_name FROM information_schema.schemata
	ORDER BY schema_name IN ('information_schema','mysql','performance_schema','sys'), schema_name`

// Schemas 列出可切换的库（含内置系统库）。
func (s *session) Schemas(ctx context.Context) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	rows, err := s.db.QueryContext(ctx, mysqlSchemasQuery)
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

// applySchemaLocked 把期望的库应用到连接：连接池只有一条连接，USE 之后会一直保留。
func (s *session) applySchemaLocked(ctx context.Context) error {
	if s.db == nil || s.schema == "" || s.schema == s.applied {
		return nil
	}
	if _, err := s.db.ExecContext(ctx, "USE "+quoteIdent(s.schema)); err != nil {
		return err
	}
	s.applied = s.schema
	return nil
}

// UseSchema 切换当前库（MySQL 的 USE）；后续语句与元数据查询都以它为准。
func (s *session) UseSchema(ctx context.Context, schema string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return engine.NewUserError(engine.ErrSessionClosed, "")
	}
	s.schema = schema
	return s.applySchemaLocked(ctx)
}

// ActiveSchema 返回当前库；没选库时返回空串（不报错，调用方可以自己选一个）。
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
	if err := s.db.QueryRowContext(ctx, "SELECT DATABASE()").Scan(&name); err != nil {
		return "", err
	}
	if !name.Valid {
		return "", nil
	}
	return name.String, nil
}

// schemaLocked 解析查询要用的库：显式传入优先，其次当前库/连接配置，都没有才报错。
func (s *session) schemaLocked(ctx context.Context, schema string) (string, error) {
	if schema != "" {
		return schema, nil
	}
	if s.schema != "" {
		return s.schema, nil
	}
	if s.cfg.DBName == "" {
		return "", engine.NewUserError(engine.ErrNoDatabaseSelected, "")
	}
	var name sql.NullString
	if err := s.db.QueryRowContext(ctx, "SELECT DATABASE()").Scan(&name); err != nil {
		return "", err
	}
	if !name.Valid || name.String == "" {
		return "", engine.NewUserError(engine.ErrNoDatabaseSelected, "")
	}
	return name.String, nil
}

// mysqlObjectQuery 统一返回 name, owner, comment 三列；owner 只有索引/触发器有
// （所属表），comment 取表/例程/事件的注释，没有注释时为空。
func mysqlObjectQuery(kind engine.ObjectKind) (string, error) {
	switch kind {
	case engine.ObjectTable:
		return `SELECT TABLE_NAME, '', COALESCE(TABLE_COMMENT, '') FROM information_schema.TABLES WHERE TABLE_SCHEMA = ? AND TABLE_TYPE = 'BASE TABLE'`, nil
	case engine.ObjectView:
		return `SELECT TABLE_NAME, '', COALESCE(TABLE_COMMENT, '') FROM information_schema.TABLES WHERE TABLE_SCHEMA = ? AND TABLE_TYPE IN ('VIEW', 'SYSTEM VIEW')`, nil
	case engine.ObjectIndex:
		return `SELECT INDEX_NAME, TABLE_NAME, '' FROM information_schema.STATISTICS WHERE TABLE_SCHEMA = ? GROUP BY TABLE_NAME, INDEX_NAME`, nil
	case engine.ObjectTrigger:
		return `SELECT TRIGGER_NAME, EVENT_OBJECT_TABLE, '' FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA = ?`, nil
	case engine.ObjectFunction:
		return `SELECT ROUTINE_NAME, '', COALESCE(ROUTINE_COMMENT, '') FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA = ? AND ROUTINE_TYPE = 'FUNCTION'`, nil
	case engine.ObjectProcedure:
		return `SELECT ROUTINE_NAME, '', COALESCE(ROUTINE_COMMENT, '') FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA = ? AND ROUTINE_TYPE = 'PROCEDURE'`, nil
	case engine.ObjectEvent:
		return `SELECT EVENT_NAME, '', COALESCE(EVENT_COMMENT, '') FROM information_schema.EVENTS WHERE EVENT_SCHEMA = ?`, nil
	default:
		return "", fmt.Errorf("mysql: unknown object kind %d", kind)
	}
}

// ObjectCounts 只查 information_schema 的计数，供大库树分组标题使用。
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
	rows, err := s.db.QueryContext(ctx,
		`SELECT TABLE_TYPE, COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA = ? GROUP BY TABLE_TYPE`, schema)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var typ string
		var n int
		if err := rows.Scan(&typ, &n); err != nil {
			rows.Close()
			return nil, err
		}
		switch typ {
		case "BASE TABLE":
			out[engine.ObjectTable] = n
		case "VIEW", "SYSTEM VIEW":
			out[engine.ObjectView] += n
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	var indexes int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(DISTINCT TABLE_NAME, INDEX_NAME) FROM information_schema.STATISTICS WHERE TABLE_SCHEMA = ?`, schema).Scan(&indexes); err != nil {
		return nil, err
	}
	out[engine.ObjectIndex] = indexes
	var triggers int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA = ?`, schema).Scan(&triggers); err != nil {
		return nil, err
	}
	out[engine.ObjectTrigger] = triggers
	routines, err := s.db.QueryContext(ctx,
		`SELECT ROUTINE_TYPE, COUNT(*) FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA = ? GROUP BY ROUTINE_TYPE`, schema)
	if err != nil {
		return nil, err
	}
	defer routines.Close()
	for routines.Next() {
		var typ string
		var n int
		if err := routines.Scan(&typ, &n); err != nil {
			return nil, err
		}
		switch typ {
		case "FUNCTION":
			out[engine.ObjectFunction] = n
		case "PROCEDURE":
			out[engine.ObjectProcedure] = n
		}
	}
	if err := routines.Err(); err != nil {
		return nil, err
	}
	var events int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM information_schema.EVENTS WHERE EVENT_SCHEMA = ?`, schema).Scan(&events); err != nil {
		return nil, err
	}
	out[engine.ObjectEvent] = events
	return out, nil
}

// ObjectsPage 按页列出某库的对象；limit <= 0 表示不分页。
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
	q, err := mysqlObjectQuery(kind)
	if err != nil {
		return nil, err
	}
	q += ` ORDER BY 1`
	args := []any{schema}
	if limit > 0 {
		if offset < 0 {
			offset = 0
		}
		q += ` LIMIT ? OFFSET ?`
		args = append(args, limit, offset)
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []engine.DBObject
	for rows.Next() {
		var name, owner, comment string
		if err := rows.Scan(&name, &owner, &comment); err != nil {
			return nil, err
		}
		out = append(out, engine.DBObject{Kind: kind, Name: name, Schema: schema, Owner: owner, Comment: comment})
	}
	return out, rows.Err()
}

// ObjectsIn 列出某库的表/视图/索引。
func (s *session) ObjectsIn(ctx context.Context, schema string, kind engine.ObjectKind) ([]engine.DBObject, error) {
	return s.ObjectsPage(ctx, schema, kind, 0, 0)
}

// Columns 列出一个表的列；没选库时用当前库，当前库也没有就报错。

// ColumnsIn 按库列出列：补全和多库对象树走这里，连接没填数据库也能用。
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
	const q = `SELECT COLUMN_NAME, COLUMN_TYPE, IS_NULLABLE, COLUMN_KEY, EXTRA, COLUMN_COMMENT FROM information_schema.COLUMNS
		WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ? ORDER BY ORDINAL_POSITION`
	rows, err := s.db.QueryContext(ctx, q, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []engine.Column
	for rows.Next() {
		var (
			name, typ, nullable, key, extra, comment string
		)
		if err := rows.Scan(&name, &typ, &nullable, &key, &extra, &comment); err != nil {
			return nil, err
		}
		up := strings.ToUpper(extra)
		out = append(out, engine.Column{
			Name:       name,
			Type:       typ,
			Nullable:   nullable == "YES",
			PrimaryKey: key == "PRI",
			Generated: strings.Contains(up, "VIRTUAL GENERATED") || strings.Contains(up, "STORED GENERATED") ||
				up == "VIRTUAL" || up == "PERSISTENT",
			Comment: comment,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// Indexes 列出一个表的索引；没选库时用当前库。

// IndexesIn 按库列出索引。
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
	const q = `SELECT INDEX_NAME, NON_UNIQUE, COLUMN_NAME, SUB_PART, INDEX_TYPE, COLLATION
		FROM information_schema.STATISTICS
		WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?
		ORDER BY INDEX_NAME, SEQ_IN_INDEX`
	rows, err := s.db.QueryContext(ctx, q, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []engine.Index
	at := map[string]int{}
	for rows.Next() {
		var (
			name, typ    string
			nonUnique    int
			column, coll sql.NullString
			subPart      sql.NullInt64
		)
		if err := rows.Scan(&name, &nonUnique, &column, &subPart, &typ, &coll); err != nil {
			return nil, err
		}
		i, ok := at[name]
		if !ok {
			i = len(out)
			at[name] = i
			out = append(out, engine.Index{Name: name, Unique: nonUnique == 0, Primary: name == "PRIMARY", Type: typ})
		}
		col := column.String
		if !column.Valid || col == "" {
			col = "(expression)"
		}
		if subPart.Valid && subPart.Int64 > 0 {
			col += fmt.Sprintf("(%d)", subPart.Int64)
		}
		if coll.Valid && strings.EqualFold(coll.String, "D") {
			col += " DESC"
		}
		out[i].Columns = append(out[i].Columns, col)
	}
	return out, rows.Err()
}

// Stream 逐行流式读结果（全量导出用）：不设行数上限，也不裁单元格，内存只留当前行。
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
			switch t := v.(type) {
			case []byte:
				vals[i] = append([]byte(nil), t...)
			}
		}
		if err := onRow(vals); err != nil {
			return err
		}
	}
	return rows.Err()
}

// ObjectDDL 返回表/视图的建对象语句（SHOW CREATE）；索引不支持。

// ObjectDDLIn 按库取 DDL：对象树跨库时不会被当前库带偏。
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
	name := obj.Name
	if obj.Kind == engine.ObjectIndex {
		return s.indexDDLLocked(ctx, schema, name, obj.Owner)
	}
	quoted := quoteIdent(schema) + "." + quoteIdent(name)
	var q string
	switch obj.Kind {
	case engine.ObjectTable:
		q = "SHOW CREATE TABLE " + quoted
	case engine.ObjectView:
		q = "SHOW CREATE VIEW " + quoted
	case engine.ObjectTrigger:
		q = "SHOW CREATE TRIGGER " + quoted
	case engine.ObjectFunction:
		q = "SHOW CREATE FUNCTION " + quoted
	case engine.ObjectProcedure:
		q = "SHOW CREATE PROCEDURE " + quoted
	case engine.ObjectEvent:
		q = "SHOW CREATE EVENT " + quoted
	default:
		return "", engine.NewUserError(engine.ErrDDLUnsupported, "")
	}
	rows, err := s.db.QueryContext(ctx, q)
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
	// SHOW CREATE TABLE 是「Table, Create Table」，SHOW CREATE VIEW 是
	// 「View, Create View, character_set_client, collation_connection」；
	// 不能取最后一列，否则视图会拿到 collation_connection。
	target := -1
	for i, c := range cols {
		label := strings.ToLower(strings.TrimSpace(c))
		if strings.HasPrefix(label, "create ") || label == "sql original statement" {
			target = i
			break
		}
	}
	if target < 0 {
		target = len(vals) - 1
	}
	switch t := vals[target].(type) {
	case string:
		return t, nil
	case []byte:
		return string(t), nil
	}
	return "", engine.NewUserError(engine.ErrDDLNotFound, name)
}

// indexDDLLocked 从 information_schema.STATISTICS 重建 CREATE INDEX；
// 索引名在同一库里可能重名，owner（表名）能定位到具体表。
func (s *session) indexDDLLocked(ctx context.Context, schema, name, owner string) (string, error) {
	if owner == "" {
		// 索引名只在表内唯一；没有所属表就无法确定要展示哪张表的索引。
		return "", engine.NewUserError(engine.ErrDDLUnsupported, "")
	}
	q := `SELECT TABLE_NAME, NON_UNIQUE, INDEX_TYPE, COLUMN_NAME, SUB_PART
	      FROM information_schema.STATISTICS
	      WHERE TABLE_SCHEMA = ? AND INDEX_NAME = ? AND TABLE_NAME = ?`
	args := []any{schema, name, owner}
	q += ` ORDER BY TABLE_NAME, SEQ_IN_INDEX`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var (
		table  string
		unique bool
		typ    string
		cols   []string
	)
	for rows.Next() {
		var (
			col    string
			nonUni int
			idxTyp string
			sub    sql.NullInt64
		)
		if err := rows.Scan(&table, &nonUni, &idxTyp, &col, &sub); err != nil {
			return "", err
		}
		unique = nonUni == 0
		typ = idxTyp
		if sub.Valid {
			col += fmt.Sprintf("(%d)", sub.Int64)
		}
		cols = append(cols, quoteIdent(col))
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if table == "" {
		return "", engine.NewUserError(engine.ErrDDLNotFound, name)
	}
	qualified := quoteIdent(schema) + "." + quoteIdent(table)
	if strings.EqualFold(name, "PRIMARY") {
		return fmt.Sprintf("ALTER TABLE %s ADD PRIMARY KEY (%s);", qualified, strings.Join(cols, ", ")), nil
	}
	var b strings.Builder
	b.WriteString("CREATE ")
	switch {
	case strings.EqualFold(typ, "FULLTEXT"):
		b.WriteString("FULLTEXT ")
	case strings.EqualFold(typ, "SPATIAL"):
		b.WriteString("SPATIAL ")
	case unique:
		b.WriteString("UNIQUE ")
	}
	fmt.Fprintf(&b, "INDEX %s ON %s (%s)", quoteIdent(name), qualified, strings.Join(cols, ", "))
	if strings.EqualFold(typ, "BTREE") || strings.EqualFold(typ, "HASH") {
		b.WriteString(" USING " + strings.ToUpper(typ))
	}
	b.WriteString(";")
	return b.String(), nil
}

// txWrap 把 database/sql 事务包成 engine.Tx。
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

// Begin 开一个显式事务（写操作提交用）。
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
