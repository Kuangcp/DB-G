// Package sqliteq 是 SQLite 方言的共享实现：对象树/列/索引/DDL/统计/外键、
// 结果分页与裁剪、EXPLAIN QUERY PLAN。本地 SQLite（driver/sqlite）和
// rqlite（HTTP 上的 SQLite，driver/rqlite）都跑这一份 SQL，避免两份方言漂移。
//
// Session 只依赖 database/sql 的 *sql.DB，驱动决定怎么把它接上：
// 本地文件用 modernc.org/sqlite，rqlite 用 HTTP 适配器（/db/request）。
package sqliteq

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"db-g/engine"
)

const maxCellBytes = 1 << 20

// Session 实现 engine.Session 以及 SQLite 方言的全部可选能力接口。
type Session struct {
	DB           *sql.DB
	Name         string // ServerInfo 里的“当前数据库”：本地文件名 / rqlite 节点名
	Capabilities engine.Capabilities

	mu sync.Mutex
}

// Caps 返回驱动注册时给的能力位。
func (s *Session) Caps() engine.Capabilities { return s.Capabilities }

// ServerInfo 返回数据库名与 SQLite 版本。
func (s *Session) ServerInfo(ctx context.Context) (engine.ServerInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.DB == nil {
		return engine.ServerInfo{}, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	var version string
	if err := s.DB.QueryRowContext(ctx, "SELECT sqlite_version()").Scan(&version); err != nil {
		return engine.ServerInfo{}, err
	}
	return engine.ServerInfo{Database: s.Name, Version: version}, nil
}

// RunStatement 执行一条语句；查询返回结果集，其余返回受影响行数。
func (s *Session) RunStatement(parent context.Context, query string) (*engine.QueryResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.DB == nil {
		return nil, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	if isQueryLike(query) {
		return s.query(ctx, query)
	}
	execStart := time.Now()
	res, err := s.DB.ExecContext(ctx, query)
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
	case "SELECT", "WITH", "PRAGMA", "EXPLAIN", "VALUES":
		return true
	}
	return false
}

// Explain 返回 EXPLAIN QUERY PLAN；SQLite 没有 EXPLAIN ANALYZE。
func (s *Session) Explain(ctx context.Context, query string, opts engine.ExplainOptions) (*engine.QueryResult, error) {
	if opts.Analyze {
		return nil, engine.NewUserError(engine.ErrAnalyzeUnsupported, "")
	}
	return s.RunStatement(ctx, "EXPLAIN QUERY PLAN "+query)
}

func (s *Session) query(ctx context.Context, query string) (*engine.QueryResult, error) {
	execStart := time.Now()
	rows, err := s.DB.QueryContext(ctx, query)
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
		// modernc 的 Rows 可能已经把结果缓存好，取消不一定反映到 rows.Err()；
		// 每一行都显式看上下文，取消后立刻停。
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(out.Rows) >= limit {
			out.HasMore = true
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
			out.Truncated = true
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// 读满一页/预算时 break 不经过 rows.Next()，取消也必须能传出去，
	// 否则调用方会把“已取消”当成正常结果。
	if err := ctx.Err(); err != nil {
		return nil, err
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

func objectType(kind engine.ObjectKind) (string, error) {
	switch kind {
	case engine.ObjectTable:
		return "table", nil
	case engine.ObjectView:
		return "view", nil
	case engine.ObjectIndex:
		return "index", nil
	case engine.ObjectTrigger:
		return "trigger", nil
	default:
		return "", fmt.Errorf("sqlite: unknown object kind %d", kind)
	}
}

// ObjectCounts 用 sqlite_master 的分组计数，不拉对象正文。
func (s *Session) ObjectCounts(ctx context.Context, _ string) (map[engine.ObjectKind]int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.DB == nil {
		return nil, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	rows, err := s.DB.QueryContext(ctx,
		`SELECT type, count(*) FROM sqlite_master WHERE name NOT LIKE 'sqlite_%' GROUP BY type`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[engine.ObjectKind]int{}
	for rows.Next() {
		var typ string
		var n int
		if err := rows.Scan(&typ, &n); err != nil {
			return nil, err
		}
		switch typ {
		case "table":
			out[engine.ObjectTable] = n
		case "view":
			out[engine.ObjectView] = n
		case "index":
			out[engine.ObjectIndex] = n
		case "trigger":
			out[engine.ObjectTrigger] = n
		}
	}
	return out, rows.Err()
}

// ObjectsPage 按页列出对象；limit <= 0 表示不分页。
func (s *Session) ObjectsPage(ctx context.Context, _ string, kind engine.ObjectKind, offset, limit int) ([]engine.DBObject, error) {
	t, err := objectType(kind)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.DB == nil {
		return nil, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	// 索引/触发器带上所属表（tbl_name），对象树用它把触发器挂到具体表下。
	q := `SELECT name, CASE WHEN type IN ('index', 'trigger') THEN tbl_name ELSE '' END
	      FROM sqlite_master WHERE type = ? AND name NOT LIKE 'sqlite_%' ORDER BY name`
	args := []any{t}
	if limit > 0 {
		if offset < 0 {
			offset = 0
		}
		q += ` LIMIT ? OFFSET ?`
		args = append(args, limit, offset)
	}
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []engine.DBObject
	for rows.Next() {
		var name, owner string
		if err := rows.Scan(&name, &owner); err != nil {
			return nil, err
		}
		out = append(out, engine.DBObject{Kind: kind, Name: name, Owner: owner})
	}
	return out, rows.Err()
}

func (s *Session) ObjectsIn(ctx context.Context, _ string, kind engine.ObjectKind) ([]engine.DBObject, error) {
	return s.ObjectsPage(ctx, "", kind, 0, 0)
}

// quoteIdent 把 SQL 标识符包成双引号并转义内部双引号（PRAGMA 不吃占位符）。
func quoteIdent(name string) string { return engine.QuoteIdent("sqlite", name) }

// ColumnsIn 列出一个表的列（PRAGMA table_xinfo）；表不存在时返回空列表。
// SQLite 没有 schema 概念，忽略 schema。hidden 非 0 表示生成列/虚拟表隐藏列，
// 整库导出不能把它们写回。
func (s *Session) ColumnsIn(ctx context.Context, _ string, table string) ([]engine.Column, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.DB == nil {
		return nil, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	rows, err := s.DB.QueryContext(ctx, "PRAGMA table_xinfo("+quoteIdent(table)+")")
	withHidden := err == nil
	if err != nil {
		// 很旧的 SQLite 没有 table_xinfo；退回 table_info，生成列信息留空。
		rows, err = s.DB.QueryContext(ctx, "PRAGMA table_info("+quoteIdent(table)+")")
		if err != nil {
			return nil, err
		}
	}
	defer rows.Close()
	var out []engine.Column
	for rows.Next() {
		var (
			cid     int
			name    string
			typ     string
			notNull int
			dflt    sql.NullString
			pk      int
			hidden  int
		)
		if withHidden {
			err = rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk, &hidden)
		} else {
			err = rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk)
		}
		if err != nil {
			return nil, err
		}
		out = append(out, engine.Column{
			Name: name, Type: typ, Nullable: notNull == 0,
			PrimaryKey: pk > 0, Generated: hidden != 0,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// IndexesIn 列出一个表的索引（PRAGMA index_list + index_xinfo）。
func (s *Session) IndexesIn(ctx context.Context, _ string, table string) ([]engine.Index, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.indexesLocked(ctx, table)
}

func (s *Session) indexesLocked(ctx context.Context, table string) ([]engine.Index, error) {
	if s.DB == nil {
		return nil, engine.NewUserError(engine.ErrSessionClosed, "")
	}
	rows, err := s.DB.QueryContext(ctx, "PRAGMA index_list("+quoteIdent(table)+")")
	if err != nil {
		return nil, err
	}
	type listed struct {
		name, origin string
		unique       bool
		partial      bool
	}
	var indexes []listed
	for rows.Next() {
		var (
			seq     int
			name    string
			unique  int
			origin  string
			partial int
		)
		if err := rows.Scan(&seq, &name, &unique, &origin, &partial); err != nil {
			rows.Close()
			return nil, err
		}
		indexes = append(indexes, listed{name: name, origin: origin, unique: unique != 0, partial: partial != 0})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	sort.Slice(indexes, func(i, j int) bool { return indexes[i].name < indexes[j].name })

	out := make([]engine.Index, 0, len(indexes))
	for _, in := range indexes {
		idx := engine.Index{Name: in.name, Unique: in.unique, Primary: in.origin == "pk", Type: "BTREE"}
		if in.partial {
			idx.Predicate = s.indexPredicate(ctx, in.name)
		}
		cols, err := s.DB.QueryContext(ctx, "PRAGMA index_xinfo("+quoteIdent(in.name)+")")
		if err != nil {
			return nil, err
		}
		for cols.Next() {
			var (
				seqno, cid, desc, key int
				name                  sql.NullString
				coll                  sql.NullString
			)
			if err := cols.Scan(&seqno, &cid, &name, &desc, &coll, &key); err != nil {
				cols.Close()
				return nil, err
			}
			if key == 0 {
				continue // 行尾的附加列不属于索引键
			}
			col := name.String
			if !name.Valid || col == "" {
				col = "(expression)"
			}
			if desc == 1 {
				col += " DESC"
			}
			idx.Columns = append(idx.Columns, col)
		}
		if err := cols.Err(); err != nil {
			cols.Close()
			return nil, err
		}
		cols.Close()
		out = append(out, idx)
	}
	return out, nil
}

// indexPredicate 从 sqlite_master 的 CREATE INDEX 语句里取部分索引的 WHERE。
func (s *Session) indexPredicate(ctx context.Context, name string) string {
	var ddl sql.NullString
	if err := s.DB.QueryRowContext(ctx,
		"SELECT sql FROM sqlite_master WHERE type = 'index' AND name = ?", name).Scan(&ddl); err != nil || !ddl.Valid {
		return ""
	}
	up := strings.ToUpper(ddl.String)
	if at := strings.Index(up, " WHERE "); at >= 0 {
		return strings.TrimSpace(strings.TrimSuffix(ddl.String[at+7:], ";"))
	}
	return ""
}

// Stream 逐行流式读结果（全量导出用）：不设行数上限，也不裁单元格，内存只留当前行。
func (s *Session) Stream(ctx context.Context, query string, onColumns func([]string) error, onRow func([]any) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.DB == nil {
		return engine.NewUserError(engine.ErrSessionClosed, "")
	}
	rows, err := s.DB.QueryContext(ctx, query)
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

// ObjectDDLIn 返回表/视图/索引/触发器的建对象语句（sqlite_master.sql）。
// SQLite 没有 schema 概念，忽略 schema。
func (s *Session) ObjectDDLIn(ctx context.Context, _ string, obj engine.DBObject) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.DB == nil {
		return "", engine.NewUserError(engine.ErrSessionClosed, "")
	}
	name := obj.Name
	var t string
	switch obj.Kind {
	case engine.ObjectTable:
		t = "table"
	case engine.ObjectView:
		t = "view"
	case engine.ObjectIndex:
		t = "index"
	case engine.ObjectTrigger:
		t = "trigger"
	default:
		return "", fmt.Errorf("sqlite: unknown object kind %d", obj.Kind)
	}
	var ddl sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type = ? AND name = ?`, t, name).Scan(&ddl)
	// Ctrl+Q 不知道对象类型时按表来问；表里没有同名对象就当成视图再找一次。
	if errors.Is(err, sql.ErrNoRows) && obj.Kind == engine.ObjectTable {
		err = s.DB.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type = 'view' AND name = ?`, name).Scan(&ddl)
	}
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", engine.NewUserError(engine.ErrDDLNotFound, name)
		}
		return "", err
	}
	if !ddl.Valid || ddl.String == "" {
		return "", engine.NewUserError(engine.ErrDDLNotFound, name)
	}
	return ddl.String, nil
}
