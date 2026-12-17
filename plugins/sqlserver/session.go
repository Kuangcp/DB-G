package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"db-g/plugin/protocol"
	"db-g/plugin/sdk"

	_ "github.com/microsoft/go-mssqldb"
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
	db, err := sql.Open("sqlserver", dsn)
	if err != nil {
		return nil, fmt.Errorf("sqlserver: %w", err)
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)
	db.SetConnMaxLifetime(30 * time.Minute)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("sqlserver: %w", err)
	}
	s := &session{db: db, schema: "dbo"}
	var schema sql.NullString
	if err := db.QueryRowContext(ctx, "SELECT SCHEMA_NAME()").Scan(&schema); err == nil && strings.TrimSpace(schema.String) != "" {
		s.schema = menuSchema(schema.String)
	}
	return s, nil
}

func menuSchema(s string) string { return strings.TrimSpace(s) }

// buildDSN 把宿主的标准连接字段、TLS 与 Params/extraFields 拼成 go-mssqldb URL DSN。
func buildDSN(p protocol.Profile) (string, error) {
	host := strings.TrimSpace(p.Host)
	if host == "" {
		return "", errors.New("sqlserver: host is required")
	}
	port := p.Port
	if port == 0 {
		port = 1433
	}
	if port < 1 || port > 65535 {
		return "", fmt.Errorf("sqlserver: invalid port %d", port)
	}
	u := &url.URL{Scheme: "sqlserver", Host: host}
	if p.User != "" || p.Password != "" {
		if p.Password != "" {
			u.User = url.UserPassword(p.User, p.Password)
		} else {
			u.User = url.User(p.User)
		}
	}
	instance := strings.TrimSpace(p.Options["instance"])
	if instance != "" {
		u.Path = "/" + strings.TrimPrefix(instance, "/")
		// 指定命名实例时，默认端口留给 SQL Browser 解析；显式非默认端口仍按端口连接。
		if port != 1433 {
			u.Host = net.JoinHostPort(host, strconv.Itoa(port))
		}
	} else {
		u.Host = net.JoinHostPort(host, strconv.Itoa(port))
	}
	q := url.Values{}
	if p.Database != "" {
		setURLParam(q, "database", p.Database)
	}
	if p.TLS {
		setURLParam(q, "encrypt", "true")
		if p.TLSInsecure {
			setURLParam(q, "trustservercertificate", "true")
		}
		if ca := strings.TrimSpace(p.TLSCA); ca != "" {
			setURLParam(q, "certificate", ca)
		}
	} else {
		setURLParam(q, "encrypt", "disable")
	}
	setURLParam(q, "app name", "db-g")
	if strings.TrimSpace(p.Params) != "" {
		params, err := parseParams(p.Params)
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

// setURLParam 按大小写不敏感替换，避免 go-mssqldb 把同名不同大小写的参数判为重复。
func setURLParam(q url.Values, key, val string) {
	for k := range q {
		if strings.EqualFold(k, key) {
			delete(q, k)
		}
	}
	q.Set(key, val)
}

func parseParams(raw string) (map[string]string, error) {
	out := map[string]string{}
	for _, tok := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == '&' || r == ',' || r == '\n' || r == '\r' || r == ';' || r == ' ' || r == '\t'
	}) {
		k, v, ok := strings.Cut(tok, "=")
		k = strings.TrimSpace(k)
		if !ok || k == "" {
			return nil, fmt.Errorf("sqlserver: invalid parameter %q (want key=value)", tok)
		}
		out[k] = strings.TrimSpace(v)
	}
	return out, nil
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
		return nil, errors.New("sqlserver: session is closed")
	}
	return s.db, nil
}

func (s *session) ServerInfo(ctx context.Context) (*protocol.ServerInfoResult, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	var version, edition, database sql.NullString
	if err := db.QueryRowContext(ctx, `
		SELECT CAST(SERVERPROPERTY(N'ProductVersion') AS nvarchar(128)),
		       CAST(SERVERPROPERTY(N'Edition') AS nvarchar(128)),
		       DB_NAME()`).Scan(&version, &edition, &database); err != nil {
		return nil, err
	}
	v := strings.TrimSpace(version.String)
	if e := strings.TrimSpace(edition.String); e != "" {
		if v != "" {
			v += " "
		}
		v += e
	}
	if v == "" {
		v = "SQL Server"
	}
	return &protocol.ServerInfoResult{Database: database.String, Version: v}, nil
}

func (s *session) Run(parent context.Context, p protocol.RunParams) (*protocol.QueryResult, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	ctx, cancel := withTimeout(parent, p.TimeoutMS)
	defer cancel()
	if isQueryLike(p.SQL) {
		return queryResult(ctx, db, p.SQL, p.PageSize, p.BudgetBytes)
	}
	execStart := time.Now()
	res, err := db.ExecContext(ctx, p.SQL)
	if err != nil {
		return nil, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		n = 0
	}
	return &protocol.QueryResult{Affected: n, ExecDurationMS: time.Since(execStart).Milliseconds()}, nil
}

func withTimeout(parent context.Context, ms int64) (context.Context, context.CancelFunc) {
	if ms <= 0 {
		return context.WithCancel(parent)
	}
	return context.WithTimeout(parent, time.Duration(ms)*time.Millisecond)
}

func isQueryLike(q string) bool {
	word := firstKeyword(q)
	switch word {
	case "SELECT", "WITH", "VALUES", "EXEC", "EXECUTE", "DECLARE":
		return true
	}
	return false
}

func firstKeyword(q string) string {
	q = strings.TrimSpace(strings.TrimPrefix(q, "\ufeff"))
	for {
		switch {
		case strings.HasPrefix(q, "--"):
			if i := strings.IndexByte(q, '\n'); i >= 0 {
				q = strings.TrimSpace(q[i+1:])
				continue
			}
			return ""
		case strings.HasPrefix(q, "/*"):
			if i := strings.Index(q[2:], "*/"); i >= 0 {
				q = strings.TrimSpace(q[i+4:])
				continue
			}
			return ""
		}
		break
	}
	i := 0
	for i < len(q) {
		c := q[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' {
			i++
			continue
		}
		break
	}
	if i == 0 {
		return ""
	}
	return strings.ToUpper(q[:i])
}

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
	fetchStart := time.Now()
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
	colTypes := columnTypes(rows, len(cols))
	out := &protocol.QueryResult{Columns: cols, ColumnTypes: colTypes, IsQuery: true}
	total := 0
	rowCost := len(cols) * 8
	for rows.Next() {
		if len(out.Rows) >= pageSize {
			out.HasMore, cutOff = true, true
			break
		}
		vals, err := scanAnyRow(rows, len(cols))
		if err != nil {
			return nil, err
		}
		row := make([]protocol.Value, len(cols))
		for i, v := range vals {
			norm, n, trimmed := normalizeCell(v, colTypes[i], maxCellBytes)
			if trimmed {
				out.Truncated = true
			}
			row[i] = protocol.EncodeValue(norm)
			total += n
		}
		total += rowCost
		out.Rows = append(out.Rows, row)
		if total > budget {
			out.Truncated, cutOff = true, true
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

func columnTypes(rows *sql.Rows, n int) []string {
	types := make([]string, n)
	cts, err := rows.ColumnTypes()
	if err != nil || len(cts) != n {
		return types
	}
	for i, ct := range cts {
		types[i] = ct.DatabaseTypeName()
	}
	return types
}

func scanAnyRow(rows *sql.Rows, n int) ([]any, error) {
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
	case string:
		if maxCell > 0 && len(t) > maxCell {
			t = trimText(t, maxCell)
			return t, len(t), true
		}
		return t, len(t), false
	case []byte:
		lower := strings.ToLower(strings.TrimSpace(dbType))
		if lower == "uniqueidentifier" && len(t) == 16 {
			s := fmt.Sprintf("%X-%X-%X-%X-%X", t[0:4], t[4:6], t[6:8], t[8:10], t[10:16])
			return s, len(s), false
		}
		if (isTextType(lower) || isDecimalType(lower)) && utf8.Valid(t) {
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
	case nil:
		return nil, 0, false
	case time.Time:
		return t, 24, false
	case bool:
		return t, 1, false
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return t, 8, false
	default:
		s := fmt.Sprint(v)
		if maxCell > 0 && len(s) > maxCell {
			return trimText(s, maxCell), len(trimText(s, maxCell)), true
		}
		return s, len(s), false
	}
}

func isTextType(lower string) bool {
	switch lower {
	case "char", "varchar", "nchar", "nvarchar", "text", "ntext", "xml":
		return true
	}
	return false
}

func isDecimalType(lower string) bool {
	switch lower {
	case "decimal", "numeric", "money", "smallmoney":
		return true
	}
	return false
}

func trimText(s string, max int) string {
	if len(s) <= max {
		return s
	}
	for max > 0 && max < len(s) && s[max]&0xC0 == 0x80 {
		max--
	}
	return s[:max]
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

type sqlTx struct{ tx *sql.Tx }

func (t *sqlTx) Exec(ctx context.Context, query string, args []any) (int64, error) {
	res, err := t.tx.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	return n, nil
}

func (t *sqlTx) Commit() error   { return t.tx.Commit() }
func (t *sqlTx) Rollback() error { return t.tx.Rollback() }

// Stream 全量流式读取查询结果；不做结果预算截断（导出/转储路径需要完整值）。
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
	colTypes := columnTypes(rows, len(cols))
	if onColumns != nil {
		if err := onColumns(cols); err != nil {
			return err
		}
	}
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return err
		}
		vals, err := scanAnyRow(rows, len(cols))
		if err != nil {
			return err
		}
		for i, v := range vals {
			norm, _, _ := normalizeCell(v, colTypes[i], 0)
			vals[i] = norm
		}
		if onRow != nil {
			if err := onRow(vals); err != nil {
				return err
			}
		}
	}
	return rows.Err()
}

// Explain 返回 SQL Server XML 执行计划；analyze=true 时用 SET STATISTICS XML ON 真实执行查询。
func (s *session) Explain(ctx context.Context, query string, opts sdk.ExplainOptions) (*protocol.QueryResult, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if !opts.Analyze {
		if _, err := conn.ExecContext(ctx, "SET SHOWPLAN_XML ON"); err != nil {
			return nil, err
		}
		defer func() {
			offCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, _ = conn.ExecContext(offCtx, "SET SHOWPLAN_XML OFF")
		}()
		plan, err := queryShowPlanXML(ctx, conn, query)
		if err != nil {
			return nil, err
		}
		return planXMLResult(plan), nil
	}
	if _, err := conn.ExecContext(ctx, "SET STATISTICS XML ON"); err != nil {
		return nil, err
	}
	defer func() {
		offCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = conn.ExecContext(offCtx, "SET STATISTICS XML OFF")
	}()
	rows, err := conn.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	plan, err := scanStatisticsXMLPlan(rows)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(plan) == "" {
		return nil, errors.New("sqlserver: no execution plan returned")
	}
	return planXMLResult(plan), nil
}

func queryShowPlanXML(ctx context.Context, conn *sql.Conn, query string) (string, error) {
	rows, err := conn.QueryContext(ctx, query)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return "", err
	}
	for rows.Next() {
		vals, err := scanAnyRow(rows, len(cols))
		if err != nil {
			return "", err
		}
		for _, v := range vals {
			if s := planValueText(v); strings.Contains(s, "<ShowPlanXML") {
				return s, nil
			}
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	return "", errors.New("sqlserver: no execution plan returned")
}

func scanStatisticsXMLPlan(rows *sql.Rows) (string, error) {
	for {
		cols, err := rows.Columns()
		if err != nil {
			return "", err
		}
		planCol := len(cols) == 1 && (strings.Contains(strings.ToLower(cols[0]), "showplan") ||
			strings.Contains(strings.ToLower(cols[0]), "execution plan"))
		for rows.Next() {
			vals, err := scanAnyRow(rows, len(cols))
			if err != nil {
				return "", err
			}
			if !planCol && len(cols) == 1 {
				if s := planValueText(vals[0]); strings.Contains(s, "<ShowPlanXML") {
					return s, nil
				}
			}
			if planCol {
				if s := planValueText(vals[0]); strings.Contains(s, "<ShowPlanXML") {
					return s, nil
				}
			}
		}
		if err := rows.Err(); err != nil {
			return "", err
		}
		if !rows.NextResultSet() {
			break
		}
	}
	return "", nil
}

func planValueText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []byte:
		return string(x)
	default:
		return fmt.Sprint(x)
	}
}

func planXMLResult(plan string) *protocol.QueryResult {
	return &protocol.QueryResult{
		Columns: []string{"Query Plan"},
		Rows:    [][]protocol.Value{{protocol.EncodeValue(plan)}},
		IsQuery: true,
	}
}
