package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"db-g/plugin/protocol"
	"db-g/plugin/sdk"

	go_ora "github.com/sijms/go-ora/v2"
)

const (
	defaultPageSize = 500
	defaultBudget   = 8 << 20
	maxCellBytes    = 1 << 20
)

type session struct {
	db     *sql.DB
	mu     sync.RWMutex
	closed bool
	schema string
}

func openSession(ctx context.Context, p protocol.Profile) (*session, error) {
	dsn, err := buildDSN(p)
	if err != nil {
		return nil, err
	}
	tlsCfg, err := buildTLSConfig(p)
	if err != nil {
		return nil, err
	}
	connector := go_ora.NewConnector(dsn)
	if tlsCfg != nil {
		setter, ok := connector.(interface{ WithTLSConfig(*tls.Config) })
		if !ok {
			return nil, errors.New("oracle: driver connector does not support TLS config")
		}
		setter.WithTLSConfig(tlsCfg)
	}
	db := sql.OpenDB(connector)
	// ALTER SESSION / USE 类状态只对当前物理连接生效，因此固定单连接（与内置 MySQL/PostgreSQL 一致）。
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("oracle: %w", err)
	}
	s := &session{db: db}
	var schema sql.NullString
	if err := db.QueryRowContext(ctx, "SELECT SYS_CONTEXT('USERENV','CURRENT_SCHEMA') FROM dual").Scan(&schema); err == nil {
		s.schema = strings.TrimSpace(schema.String)
	}
	return s, nil
}

// buildDSN 把宿主标准字段、TLS、extraFields 与 Params 拼成 go-ora URL。
func buildDSN(p protocol.Profile) (string, error) {
	host := strings.TrimSpace(p.Host)
	if host == "" {
		return "", errors.New("oracle: host is required")
	}
	port := p.Port
	if port == 0 {
		port = 1521
	}
	if port < 1 || port > 65535 {
		return "", fmt.Errorf("oracle: invalid port %d", port)
	}
	target := strings.TrimSpace(p.Database)
	if target == "" {
		return "", errors.New("oracle: service name or SID is required")
	}
	mode := strings.ToLower(strings.TrimSpace(p.Options["connect_mode"]))
	if mode == "" {
		mode = "service"
	}
	if mode != "service" && mode != "sid" {
		return "", fmt.Errorf("oracle: invalid connect_mode %q (want service or sid)", mode)
	}
	u := &url.URL{Scheme: "oracle", Host: net.JoinHostPort(host, strconv.Itoa(port))}
	if p.User != "" || p.Password != "" {
		if p.Password != "" {
			u.User = url.UserPassword(p.User, p.Password)
		} else {
			u.User = url.User(p.User)
		}
	}
	q := url.Values{}
	if mode == "sid" {
		setURLParam(q, "SID", target)
	} else {
		u.Path = "/" + target
	}
	if p.TLS {
		setURLParam(q, "ssl", "true")
		if p.TLSInsecure {
			setURLParam(q, "ssl verify", "false")
		} else {
			setURLParam(q, "ssl verify", "true")
		}
	}
	setURLParam(q, "program", "db-g")
	if strings.TrimSpace(p.Params) != "" {
		params, err := parseOracleParams(p.Params)
		if err != nil {
			return "", err
		}
		for k, v := range params {
			setURLParam(q, k, v)
		}
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func setURLParam(q url.Values, key, val string) {
	for k := range q {
		if strings.EqualFold(k, key) {
			delete(q, k)
		}
	}
	q.Set(key, val)
}

// parseOracleParams 允许带空格的 go-ora 选项名（如 "ssl verify=false"），
// 因此不能按空格切分；只按常见分隔符切开 key=value。
func parseOracleParams(raw string) (map[string]string, error) {
	out := map[string]string{}
	for _, tok := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == '&' || r == ',' || r == '\n' || r == '\r' || r == ';' || r == '\t'
	}) {
		k, v, ok := strings.Cut(tok, "=")
		k = strings.TrimSpace(k)
		if !ok || k == "" {
			return nil, fmt.Errorf("oracle: invalid parameter %q (want key=value)", tok)
		}
		out[k] = strings.TrimSpace(v)
	}
	return out, nil
}

func buildTLSConfig(p protocol.Profile) (*tls.Config, error) {
	if !p.TLS {
		return nil, nil
	}
	cfg := &tls.Config{InsecureSkipVerify: p.TLSInsecure, MinVersion: tls.VersionTLS12} //nolint:gosec // 用户显式选择跳过校验
	if ca := strings.TrimSpace(p.TLSCA); ca != "" {
		pem, err := os.ReadFile(ca)
		if err != nil {
			return nil, fmt.Errorf("oracle: read TLS CA: %w", err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, errors.New("oracle: invalid TLS CA PEM")
		}
		cfg.RootCAs = pool
	}
	return cfg, nil
}

func (s *session) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	db := s.db
	s.mu.Unlock()
	if db != nil {
		return db.Close()
	}
	return nil
}

func (s *session) getDB() (*sql.DB, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed || s.db == nil {
		return nil, errors.New("oracle: session is closed")
	}
	return s.db, nil
}

func (s *session) currentSchema() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.schema
}

func (s *session) ServerInfo(ctx context.Context) (*protocol.ServerInfoResult, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	var version, database sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT MAX(version) FROM product_component_version WHERE product LIKE 'Oracle Database%'`).Scan(&version); err != nil {
		version = sql.NullString{String: "Oracle"}
	}
	if err := db.QueryRowContext(ctx, `SELECT SYS_CONTEXT('USERENV','DB_NAME') FROM dual`).Scan(&database); err != nil {
		return nil, err
	}
	ver := strings.TrimSpace(version.String)
	if ver == "" {
		ver = "Oracle"
	} else if !strings.HasPrefix(strings.ToLower(ver), "oracle") {
		ver = "Oracle " + ver
	}
	return &protocol.ServerInfoResult{Version: ver, Database: strings.TrimSpace(database.String)}, nil
}

func (s *session) Run(parent context.Context, p protocol.RunParams) (*protocol.QueryResult, error) {
	ctx, cancel := withTimeoutMS(parent, p.TimeoutMS)
	defer cancel()
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	if isQueryLike(p.SQL) {
		return queryResult(ctx, db, p.SQL, p.PageSize, p.BudgetBytes)
	}
	start := time.Now()
	res, err := db.ExecContext(ctx, p.SQL)
	if err != nil {
		return nil, err
	}
	affected, _ := res.RowsAffected()
	return &protocol.QueryResult{Affected: affected, ExecDurationMS: time.Since(start).Milliseconds()}, nil
}

func withTimeoutMS(parent context.Context, ms int64) (context.Context, context.CancelFunc) {
	if ms <= 0 {
		return parent, func() {}
	}
	return context.WithTimeout(parent, time.Duration(ms)*time.Millisecond)
}

func isQueryLike(sqlText string) bool {
	i := 0
	for i < len(sqlText) {
		for i < len(sqlText) && (sqlText[i] == ' ' || sqlText[i] == '\t' || sqlText[i] == '\n' || sqlText[i] == '\r' || sqlText[i] == '(') {
			i++
		}
		if i+1 < len(sqlText) && sqlText[i] == '-' && sqlText[i+1] == '-' {
			i += 2
			for i < len(sqlText) && sqlText[i] != '\n' {
				i++
			}
			continue
		}
		if i+1 < len(sqlText) && sqlText[i] == '/' && sqlText[i+1] == '*' {
			end := strings.Index(sqlText[i+2:], "*/")
			if end < 0 {
				return false
			}
			i += 2 + end + 2
			continue
		}
		break
	}
	if i >= len(sqlText) {
		return false
	}
	j := i
	for j < len(sqlText) && ((sqlText[j] >= 'a' && sqlText[j] <= 'z') || (sqlText[j] >= 'A' && sqlText[j] <= 'Z')) {
		j++
	}
	switch strings.ToUpper(sqlText[i:j]) {
	case "SELECT", "WITH":
		return true
	}
	return false
}

// queryResult 执行查询并应用分页/字节预算与单元格截断。
func queryResult(parent context.Context, db *sql.DB, query string, pageSize, budget int) (*protocol.QueryResult, error) {
	if pageSize <= 0 {
		pageSize = defaultPageSize
	}
	if budget <= 0 {
		budget = defaultBudget
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	execStart := time.Now()
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	execDur := time.Since(execStart)
	cutOff := false
	defer func() {
		if cutOff {
			cancel()
		}
		_ = rows.Close()
	}()
	fetchStart := time.Now()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	colTypes := rowColumnTypes(rows, len(cols))
	out := &protocol.QueryResult{Columns: cols, ColumnTypes: colTypes, IsQuery: true}
	rowCost := len(cols) * 8
	total := 0
	for rows.Next() {
		if len(out.Rows) >= pageSize {
			out.HasMore = true
			cutOff = true
			break
		}
		vals, err := scanRow(rows, len(cols))
		if err != nil {
			return nil, err
		}
		row := make([]protocol.Value, len(cols))
		rowBytes := rowCost
		for i, v := range vals {
			nv, n, tr := normalizeCell(v, colTypes[i], maxCellBytes)
			if tr {
				out.Truncated = true
			}
			row[i] = protocol.EncodeValue(nv)
			rowBytes += n
		}
		out.Rows = append(out.Rows, row)
		total += rowBytes
		if total > budget {
			out.Truncated = true
			cutOff = true
			break
		}
	}
	if !cutOff {
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	out.ExecDurationMS = execDur.Milliseconds()
	out.FetchDurationMS = time.Since(fetchStart).Milliseconds()
	return out, nil
}

func rowColumnTypes(rows *sql.Rows, n int) []string {
	out := make([]string, n)
	types, err := rows.ColumnTypes()
	if err != nil {
		return out
	}
	for i := 0; i < n && i < len(types); i++ {
		out[i] = strings.ToLower(strings.TrimSpace(types[i].DatabaseTypeName()))
	}
	return out
}

func scanRow(rows *sql.Rows, n int) ([]any, error) {
	vals := make([]any, n)
	ptrs := make([]any, n)
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := rows.Scan(ptrs...); err != nil {
		return nil, err
	}
	return vals, nil
}

func normalizeCell(v any, dbType string, maxCell int) (any, int, bool) {
	switch t := v.(type) {
	case nil:
		return nil, 0, false
	case string:
		if maxCell > 0 && len(t) > maxCell {
			t = trimText(t, maxCell)
			return t, len(t), true
		}
		return t, len(t), false
	case []byte:
		lower := strings.ToLower(strings.TrimSpace(dbType))
		if (isOracleTextType(lower) || isOracleNumberType(lower)) && utf8.Valid(t) {
			s := string(t)
			trimmed := false
			if maxCell > 0 && len(s) > maxCell {
				s = trimText(s, maxCell)
				trimmed = true
			}
			return s, len(s), trimmed
		}
		trimmed := false
		if maxCell > 0 && len(t) > maxCell {
			t = append([]byte(nil), t[:maxCell]...)
			trimmed = true
		}
		return t, len(t), trimmed
	case time.Time:
		return t, 32, false
	case bool:
		return t, 1, false
	case int64, float64:
		return t, 8, false
	default:
		s := fmt.Sprint(v)
		if maxCell > 0 && len(s) > maxCell {
			s = trimText(s, maxCell)
			return s, len(s), true
		}
		return s, len(s), false
	}
}

func isOracleTextType(lower string) bool {
	switch lower {
	case "varchar2", "nvarchar2", "char", "nchar", "clob", "nclob", "long", "xmltype", "rowid", "urowid":
		return true
	}
	return false
}

func isOracleNumberType(lower string) bool {
	switch lower {
	case "number", "float", "binary_float", "binary_double":
		return true
	}
	return false
}

func trimText(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	max = maxBytesAtRuneBoundary(s, max)
	return s[:max]
}

func maxBytesAtRuneBoundary(s string, n int) int {
	if n >= len(s) {
		return len(s)
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return n
}

func (s *session) Stream(ctx context.Context, query string, onColumns func([]string) error, onRow func([]any) error) error {
	db, err := s.getDB()
	if err != nil {
		return err
	}
	rows, err := db.QueryContext(ctx, query)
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
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return err
		}
		vals, err := scanRow(rows, len(cols))
		if err != nil {
			return err
		}
		for i := range vals {
			vals[i], _, _ = normalizeCell(vals[i], "", 0)
		}
		if onRow != nil {
			if err := onRow(vals); err != nil {
				return err
			}
		}
	}
	return rows.Err()
}

func (s *session) BeginTx(ctx context.Context) (sdk.Tx, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	return &sqlTx{tx: tx}, nil
}

type sqlTx struct {
	tx *sql.Tx
}

func (t *sqlTx) Exec(ctx context.Context, query string, args []any) (int64, error) {
	res, err := t.tx.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (t *sqlTx) Commit() error   { return t.tx.Commit() }
func (t *sqlTx) Rollback() error { return t.tx.Rollback() }

// Explain 返回 Oracle 文本执行计划；analyze=true 时真实执行 SELECT/WITH 并取 DISPLAY_CURSOR。
func (s *session) Explain(ctx context.Context, query string, opts sdk.ExplainOptions) (*protocol.QueryResult, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	query = strings.TrimSpace(query)
	for strings.HasSuffix(query, ";") {
		query = strings.TrimSpace(strings.TrimSuffix(query, ";"))
	}
	if query == "" {
		return nil, errors.New("oracle: empty query for explain")
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if opts.Analyze {
		if !isQueryLike(query) {
			return nil, errors.New("oracle: EXPLAIN ANALYZE only supports SELECT/WITH")
		}
		hinted := injectOracleGatherHint(query)
		rows, err := conn.QueryContext(ctx, hinted)
		if err != nil {
			return nil, err
		}
		cols, err := rows.Columns()
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		for rows.Next() {
			vals, err := scanRow(rows, len(cols))
			if err != nil {
				_ = rows.Close()
				return nil, err
			}
			_ = vals
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
		planRows, err := conn.QueryContext(ctx,
			`SELECT PLAN_TABLE_OUTPUT FROM TABLE(DBMS_XPLAN.DISPLAY_CURSOR(NULL, NULL, 'ALLSTATS LAST'))`)
		if err != nil {
			planRows, err = conn.QueryContext(ctx,
				`SELECT PLAN_TABLE_OUTPUT FROM TABLE(DBMS_XPLAN.DISPLAY_CURSOR(NULL, NULL, 'TYPICAL'))`)
		}
		if err != nil {
			return nil, err
		}
		lines, err := scanOraclePlanLines(planRows)
		if err != nil {
			return nil, err
		}
		return oraclePlanResult(lines)
	}
	id := explainStatementID()
	if _, err := conn.ExecContext(ctx, "EXPLAIN PLAN SET STATEMENT_ID = '"+id+"' FOR "+query); err != nil {
		return nil, err
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = conn.ExecContext(cleanupCtx, "DELETE FROM PLAN_TABLE WHERE statement_id = '"+id+"'")
	}()
	planRows, err := conn.QueryContext(ctx,
		`SELECT PLAN_TABLE_OUTPUT FROM TABLE(DBMS_XPLAN.DISPLAY(NULL, '`+id+`', 'TYPICAL'))`)
	if err != nil {
		return nil, err
	}
	lines, err := scanOraclePlanLines(planRows)
	if err != nil {
		return nil, err
	}
	return oraclePlanResult(lines)
}

func explainStatementID() string {
	return "DBG" + strconv.FormatInt(time.Now().UnixNano(), 36)
}

func scanOraclePlanLines(rows *sql.Rows) ([]string, error) {
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var line sql.NullString
		if err := rows.Scan(&line); err != nil {
			return nil, err
		}
		if line.Valid {
			lines = append(lines, line.String)
		}
	}
	return lines, rows.Err()
}

func oraclePlanResult(lines []string) (*protocol.QueryResult, error) {
	if len(lines) == 0 {
		return nil, errors.New("oracle: no execution plan returned")
	}
	rows := make([][]protocol.Value, len(lines))
	for i, line := range lines {
		rows[i] = []protocol.Value{protocol.EncodeValue(line)}
	}
	return &protocol.QueryResult{Columns: []string{"PLAN_TABLE_OUTPUT"}, Rows: rows, IsQuery: true}, nil
}

// injectOracleGatherHint 在最外层 SELECT 后插入 GATHER_PLAN_STATISTICS hint；
// 跳过 CTE 内层括号中的 SELECT 与字符串/注释。
func injectOracleGatherHint(q string) string {
	depth := 0
	for i := 0; i < len(q); {
		c := q[i]
		if c == '-' && i+1 < len(q) && q[i+1] == '-' {
			for i < len(q) && q[i] != '\n' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < len(q) && q[i+1] == '*' {
			i += 2
			for i+1 < len(q) && !(q[i] == '*' && q[i+1] == '/') {
				i++
			}
			if i+1 < len(q) {
				i += 2
			}
			continue
		}
		if c == '\'' || c == '"' {
			quote := c
			i++
			for i < len(q) {
				if q[i] == quote {
					if i+1 < len(q) && q[i+1] == quote {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			continue
		}
		if c == '(' {
			depth++
			i++
			continue
		}
		if c == ')' {
			if depth > 0 {
				depth--
			}
			i++
			continue
		}
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' {
			j := i + 1
			for j < len(q) && ((q[j] >= 'a' && q[j] <= 'z') || (q[j] >= 'A' && q[j] <= 'Z') ||
				(q[j] >= '0' && q[j] <= '9') || q[j] == '_' || q[j] == '$' || q[j] == '#') {
				j++
			}
			if depth == 0 && strings.EqualFold(q[i:j], "SELECT") {
				return q[:j] + " /*+ GATHER_PLAN_STATISTICS */" + q[j:]
			}
			i = j
			continue
		}
		i++
	}
	return q
}
