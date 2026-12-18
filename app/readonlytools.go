package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"db-g/ai/plan"
	"db-g/engine"
)

const (
	ReadOnlyDefaultList    = 500
	ReadOnlyMaxList        = 2000
	ReadOnlyDefaultSearch  = 50
	ReadOnlyMaxSearch      = 200
	ReadOnlyDefaultRows    = 100
	ReadOnlyMaxRows        = 200
	ReadOnlyMaxDDLBytes    = 8 << 10
	ReadOnlyMaxTextBytes   = 16 << 10
	ReadOnlyMaxResultBytes = 32 << 10
	ReadOnlyMaxCellBytes   = 4 << 10
	// readOnlySearchColumnScans 限制一次搜索最多打开多少个对象的列目录，避免大库扫爆。
	readOnlySearchColumnScans = 2000
)

// ConnectionInfo 是 agent 可看见的数据源摘要。
type ConnectionInfo struct {
	Name string   `json:"name"`
	Kind string   `json:"kind"`
	Tags []string `json:"tags,omitempty"`
}

// SkippedConnection 是 MCP 允许列表里无法暴露的数据源。
type SkippedConnection struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// ListConnectionsOutput 是 list_connections 的结果。
type ListConnectionsOutput struct {
	Connections []ConnectionInfo    `json:"connections"`
	Skipped     []SkippedConnection `json:"skipped,omitempty"`
}

type ListSchemasOutput struct {
	Schemas []string `json:"schemas"`
}

type ObjectInfo struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Schema string `json:"schema,omitempty"`
	// Matched 是命中的列名；空表示按表/视图名或注释命中。
	Matched []string `json:"matched,omitempty"`
	Score   int      `json:"score,omitempty"`
}

type ListTablesOutput struct {
	Tables     []ObjectInfo `json:"tables"`
	Truncated  bool         `json:"truncated"`
	NextOffset int          `json:"nextOffset,omitempty"`
}

type SearchObjectsOutput struct {
	Objects    []ObjectInfo `json:"objects"`
	Truncated  bool         `json:"truncated"`
	NextOffset int          `json:"nextOffset,omitempty"`
}

type ReadOnlyColumnInfo struct {
	Name       string `json:"name"`
	Type       string `json:"type,omitempty"`
	Nullable   bool   `json:"nullable"`
	PrimaryKey bool   `json:"primaryKey"`
	Generated  bool   `json:"generated,omitempty"`
	Comment    string `json:"comment,omitempty"`
}

type ForeignKeyInfo struct {
	Column    string `json:"column"`
	RefSchema string `json:"refSchema,omitempty"`
	RefTable  string `json:"refTable"`
	RefColumn string `json:"refColumn"`
}

type IndexInfo struct {
	Name      string   `json:"name"`
	Columns   []string `json:"columns"`
	Unique    bool     `json:"unique"`
	Primary   bool     `json:"primary"`
	Type      string   `json:"type,omitempty"`
	Predicate string   `json:"predicate,omitempty"`
}

type DescribeTableOutput struct {
	Schema      string               `json:"schema,omitempty"`
	Table       string               `json:"table"`
	Columns     []ReadOnlyColumnInfo `json:"columns"`
	PrimaryKey  []string             `json:"primaryKey,omitempty"`
	ForeignKeys []ForeignKeyInfo     `json:"foreignKeys,omitempty"`
	Indexes     []IndexInfo          `json:"indexes,omitempty"`
	Warnings    []string             `json:"warnings,omitempty"`
	Evidence    *Evidence            `json:"evidence,omitempty"`
}

type TableDDLOutput struct {
	Kind      string    `json:"kind"`
	DDL       string    `json:"ddl"`
	Truncated bool      `json:"truncated"`
	Evidence  *Evidence `json:"evidence,omitempty"`
}

type ExtraStat struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type TableStatsOutput struct {
	Rows         *int64      `json:"rows,omitempty"`
	Columns      *int64      `json:"columns,omitempty"`
	DataBytes    *int64      `json:"dataBytes,omitempty"`
	IndexBytes   *int64      `json:"indexBytes,omitempty"`
	Extra        []ExtraStat `json:"extra,omitempty"`
	SQL          []string    `json:"sql,omitempty"`
	ExactRowsSQL string      `json:"exactRowsSql,omitempty"`
	Evidence     *Evidence   `json:"evidence,omitempty"`
}

type ResultColumn struct {
	Name string `json:"name"`
	Type string `json:"type,omitempty"`
}

type QueryOutput struct {
	Columns    []ResultColumn `json:"columns"`
	Rows       [][]any        `json:"rows"`
	RowCount   int            `json:"rowCount"`
	Truncated  bool           `json:"truncated"`
	Offset     int            `json:"offset,omitempty"`
	NextOffset int            `json:"nextOffset,omitempty"`
	NextCursor string         `json:"nextCursor,omitempty"`
	ElapsedMs  int64          `json:"elapsedMs"`
	Evidence   *Evidence      `json:"evidence,omitempty"`
}

type ExplainQueryOutput struct {
	Text      string         `json:"text"`
	Truncated bool           `json:"truncated"`
	Nodes     []PlanNodeInfo `json:"nodes,omitempty"`
	Evidence  *Evidence      `json:"evidence,omitempty"`
}

// PlanNodeInfo 是统一计划树的结构化节点；Depth 表示树深度，节点按先序遍历平铺。
type PlanNodeInfo struct {
	Op          string  `json:"op"`
	Depth       int     `json:"depth,omitempty"`
	Relation    string  `json:"relation,omitempty"`
	StartupCost float64 `json:"startupCost,omitempty"`
	Cost        float64 `json:"cost,omitempty"`
	Rows        float64 `json:"rows,omitempty"`
	ActualMs    int64   `json:"actualMs,omitempty"`
	ActualRows  float64 `json:"actualRows,omitempty"`
	Loops       float64 `json:"loops,omitempty"`
	Buffers     string  `json:"buffers,omitempty"`
	Detail      string  `json:"detail,omitempty"`
}

func planNodeInfos(nodes []plan.PlanNode) []PlanNodeInfo {
	if len(nodes) == 0 {
		return nil
	}
	out := make([]PlanNodeInfo, 0, len(nodes))
	var walk func([]plan.PlanNode, int)
	walk = func(items []plan.PlanNode, depth int) {
		for _, n := range items {
			out = append(out, PlanNodeInfo{
				Op: n.Op, Depth: depth, Relation: n.Relation, StartupCost: n.StartupCost, Cost: n.Cost,
				Rows: n.Rows, ActualMs: n.Actual.Milliseconds(), ActualRows: n.ActualRows,
				Loops: n.Loops, Buffers: n.Buffers, Detail: n.Detail,
			})
			walk(n.Children, depth+1)
		}
	}
	walk(nodes, 0)
	return out
}

// ReadOnlyStatement 校验并返回唯一一条只读语句。
func ReadOnlyStatement(raw string) (string, error) {
	stmts := SplitStatements(raw)
	if len(stmts) != 1 {
		return "", errors.New("read-only mode allows exactly one statement")
	}
	query := strings.TrimSpace(raw[stmts[0].Start:stmts[0].End])
	if issue := ReadOnlyIssue(query); issue != "" {
		return "", errors.New(issue)
	}
	return query, nil
}

// ListConnections 返回当前 agent 会话可见的数据源；原生 agent 只绑定当前连接。
func (t *ReadOnlyToolbox) ListConnections() ListConnectionsOutput {
	if t == nil || strings.TrimSpace(t.ConnName) == "" {
		return ListConnectionsOutput{Connections: []ConnectionInfo{}}
	}
	return ListConnectionsOutput{Connections: []ConnectionInfo{{Name: t.ConnName, Kind: t.ConnKind}}}
}

func (t *ReadOnlyToolbox) ListSchemas(ctx context.Context) ([]string, error) {
	if t == nil || t.Session == nil {
		return nil, errors.New("no active datasource")
	}
	l, ok := t.Session.(engine.SchemaLister)
	if !ok {
		return []string{}, nil
	}
	out, err := l.Schemas(ctx)
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []string{}
	}
	return out, nil
}

func normalizeList(limit, def, max int) int {
	if limit <= 0 {
		limit = def
	}
	if limit > max {
		limit = max
	}
	return limit
}

func (t *ReadOnlyToolbox) ListTables(ctx context.Context, schema, pattern string, limit, offset int) (ListTablesOutput, error) {
	out := ListTablesOutput{Tables: []ObjectInfo{}}
	if t == nil || t.Session == nil {
		return out, errors.New("no active datasource")
	}
	if !t.Session.Caps().Has(engine.CapObjects) {
		return out, errors.New("datasource does not support object listing")
	}
	limit = normalizeList(limit, ReadOnlyDefaultList, ReadOnlyMaxList)
	if offset < 0 {
		offset = 0
	}
	pattern = strings.ToLower(strings.TrimSpace(pattern))
	skipped := 0
	for _, kind := range []engine.ObjectKind{engine.ObjectTable, engine.ObjectView} {
		objs, err := engine.ObjectsOf(ctx, t.Session, schema, kind)
		if err != nil {
			return out, err
		}
		for _, o := range objs {
			if pattern != "" && !strings.Contains(strings.ToLower(o.Name), pattern) {
				continue
			}
			if skipped < offset {
				skipped++
				continue
			}
			if len(out.Tables) >= limit {
				out.Truncated = true
				out.NextOffset = offset + len(out.Tables)
				return out, nil
			}
			out.Tables = append(out.Tables, ObjectInfo{Kind: o.Kind.String(), Name: o.Name, Schema: o.Schema})
		}
	}
	return out, nil
}

func (t *ReadOnlyToolbox) SearchObjects(ctx context.Context, schema, query string, limit, offset int) (SearchObjectsOutput, error) {
	out := SearchObjectsOutput{Objects: []ObjectInfo{}}
	if t == nil || t.Session == nil {
		return out, errors.New("no active datasource")
	}
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return out, errors.New("query is required")
	}
	if !t.Session.Caps().Has(engine.CapObjects) {
		return out, errors.New("datasource does not support object listing")
	}
	limit = normalizeList(limit, ReadOnlyDefaultSearch, ReadOnlyMaxSearch)
	if offset < 0 {
		offset = 0
	}
	columnScans := readOnlySearchColumnScans
	canColumns := t.Session.Caps().Has(engine.CapColumns)
	type match struct {
		info  ObjectInfo
		score int
	}
	var matches []match
	for _, kind := range []engine.ObjectKind{engine.ObjectTable, engine.ObjectView} {
		objs, err := engine.ObjectsOf(ctx, t.Session, schema, kind)
		if err != nil {
			return out, err
		}
		for _, o := range objs {
			score, columns := searchObjectScore(o, query)
			if canColumns && columnScans > 0 {
				columnScans--
				if cols, cerr := engine.ColumnsOf(ctx, t.Session, schema, o.Name); cerr == nil {
					score += searchColumnScore(cols, query, &columns)
				}
			}
			if score <= 0 {
				continue
			}
			matches = append(matches, match{
				info:  ObjectInfo{Kind: o.Kind.String(), Name: o.Name, Schema: o.Schema, Matched: columns, Score: score},
				score: score,
			})
		}
	}
	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		if matches[i].info.Name != matches[j].info.Name {
			return matches[i].info.Name < matches[j].info.Name
		}
		return matches[i].info.Kind < matches[j].info.Kind
	})
	if offset >= len(matches) {
		return out, nil
	}
	end := offset + limit
	if end > len(matches) {
		end = len(matches)
	}
	for _, m := range matches[offset:end] {
		out.Objects = append(out.Objects, m.info)
	}
	if end < len(matches) {
		out.Truncated = true
		out.NextOffset = end
	}
	return out, nil
}

func searchObjectScore(o engine.DBObject, query string) (int, []string) {
	name := strings.ToLower(o.Name)
	comment := strings.ToLower(o.Comment)
	switch {
	case name == query:
		return 1000, nil
	case strings.HasPrefix(name, query):
		return 700, nil
	case strings.Contains(name, query):
		return 500, nil
	case strings.Contains(comment, query):
		return 300, nil
	}
	return 0, nil
}

func searchColumnScore(cols []engine.Column, query string, matched *[]string) int {
	score := 0
	seen := map[string]bool{}
	for _, c := range cols {
		name := strings.ToLower(c.Name)
		comment := strings.ToLower(c.Comment)
		columnScore := 0
		switch {
		case name == query:
			columnScore = 400
		case strings.HasPrefix(name, query):
			columnScore = 250
		case strings.Contains(name, query):
			columnScore = 150
		case strings.Contains(comment, query):
			columnScore = 80
		}
		if columnScore == 0 {
			continue
		}
		score += columnScore
		if !seen[c.Name] {
			seen[c.Name] = true
			*matched = append(*matched, c.Name)
		}
	}
	return score
}

func (t *ReadOnlyToolbox) DescribeTable(ctx context.Context, schema, table string) (DescribeTableOutput, error) {
	out := DescribeTableOutput{Schema: schema, Table: table}
	if t == nil || t.Session == nil {
		return out, errors.New("no active datasource")
	}
	if strings.TrimSpace(table) == "" {
		return out, errors.New("table is required")
	}
	if !t.Session.Caps().Has(engine.CapColumns) {
		return out, errors.New("datasource does not support column listing")
	}
	cols, err := engine.ColumnsOf(ctx, t.Session, schema, table)
	if err != nil {
		return out, err
	}
	for _, c := range cols {
		out.Columns = append(out.Columns, ReadOnlyColumnInfo{
			Name: c.Name, Type: c.Type, Nullable: c.Nullable,
			PrimaryKey: c.PrimaryKey, Generated: c.Generated, Comment: c.Comment,
		})
		if c.PrimaryKey {
			out.PrimaryKey = append(out.PrimaryKey, c.Name)
		}
	}
	if t.Session.Caps().Has(engine.CapIndexes) {
		if idx, ierr := engine.IndexesOf(ctx, t.Session, schema, table); ierr == nil {
			for _, x := range idx {
				out.Indexes = append(out.Indexes, IndexInfo{
					Name: x.Name, Columns: x.Columns, Unique: x.Unique,
					Primary: x.Primary, Type: x.Type, Predicate: x.Predicate,
				})
			}
		} else if !errors.Is(ierr, engine.ErrUnsupported) {
			out.Warnings = append(out.Warnings, "indexes: "+RedactDSN(ierr.Error()))
		}
	}
	if t.Session.Caps().Has(engine.CapForeignKeys) {
		if fks, ferr := engine.ForeignKeysOf(ctx, t.Session, schema, table); ferr == nil {
			for _, fk := range fks {
				out.ForeignKeys = append(out.ForeignKeys, ForeignKeyInfo{
					Column: fk.Column, RefSchema: fk.RefSchema,
					RefTable: fk.RefTable, RefColumn: fk.RefColumn,
				})
			}
		} else if !errors.Is(ferr, engine.ErrUnsupported) {
			out.Warnings = append(out.Warnings, "foreign keys: "+RedactDSN(ferr.Error()))
		}
	}
	out.Evidence = t.evidence("describe_table", schema, table, "", 0, 0)
	return out, nil
}

func (t *ReadOnlyToolbox) TableDDL(ctx context.Context, schema, table, kind string) (TableDDLOutput, error) {
	out := TableDDLOutput{}
	if t == nil || t.Session == nil {
		return out, errors.New("no active datasource")
	}
	if strings.TrimSpace(table) == "" {
		return out, errors.New("table is required")
	}
	if !t.Session.Caps().Has(engine.CapObjectDDL) {
		return out, errors.New("datasource does not support DDL")
	}
	kinds := []engine.ObjectKind{engine.ObjectTable}
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "", "table":
	case "view":
		kinds = []engine.ObjectKind{engine.ObjectView}
	case "materialized-view", "materialized_view":
		kinds = []engine.ObjectKind{engine.ObjectMaterializedView}
	default:
		return out, fmt.Errorf("unknown kind %q", kind)
	}
	if kind == "" {
		kinds = append(kinds, engine.ObjectView, engine.ObjectMaterializedView)
	}
	var lastErr error
	for _, k := range kinds {
		ddl, err := engine.ObjectDDLOf(ctx, t.Session, schema, engine.DBObject{Kind: k, Name: table, Schema: schema})
		if err != nil {
			lastErr = err
			continue
		}
		out.Kind = k.String()
		out.DDL = ddl
		if len(out.DDL) > ReadOnlyMaxDDLBytes {
			out.DDL = aiToolClipN(out.DDL, ReadOnlyMaxDDLBytes)
			out.Truncated = true
		}
		out.Evidence = t.evidence("table_ddl", schema, table, "", 0, 0)
		return out, nil
	}
	return out, lastErr
}

func (t *ReadOnlyToolbox) TableStats(ctx context.Context, schema, table string) (TableStatsOutput, error) {
	out := TableStatsOutput{}
	if t == nil || t.Session == nil {
		return out, errors.New("no active datasource")
	}
	if strings.TrimSpace(table) == "" {
		return out, errors.New("table is required")
	}
	if !t.Session.Caps().Has(engine.CapObjectStats) {
		return out, errors.New("datasource does not support table statistics")
	}
	stats, err := engine.ObjectStatsOf(ctx, t.Session, schema, engine.ObjectTable, table)
	if err != nil {
		return out, err
	}
	if stats == nil {
		return out, errors.New("datasource returned no statistics")
	}
	out.Rows, out.Columns = stats.Rows, stats.Columns
	out.DataBytes, out.IndexBytes = stats.DataBytes, stats.IndexBytes
	for _, x := range stats.Extra {
		out.Extra = append(out.Extra, ExtraStat{Key: x.Key, Value: x.Value})
	}
	out.SQL = stats.SQL
	out.ExactRowsSQL = stats.ExactRowsSQL
	out.Evidence = t.evidence("table_stats", schema, table, "", 0, 0)
	return out, nil
}

func (t *ReadOnlyToolbox) RunQuery(ctx context.Context, sqlText string, maxRows, offset int) (QueryOutput, error) {
	return t.runQuery(ctx, sqlText, maxRows, offset, "run_query")
}

// FetchMore 按 run_query 返回的 nextCursor 读取下一页。
func (t *ReadOnlyToolbox) FetchMore(ctx context.Context, cursorRaw string, maxRows int) (QueryOutput, error) {
	cursor, err := DecodeQueryCursor(cursorRaw)
	if err != nil {
		return QueryOutput{}, err
	}
	if cursor.Connection != "" && t != nil && t.ConnName != "" &&
		!strings.EqualFold(cursor.Connection, t.ConnName) {
		return QueryOutput{}, errors.New("query cursor belongs to another datasource")
	}
	return t.runQuery(ctx, cursor.SQL, maxRows, cursor.Offset, "fetch_more")
}

func (t *ReadOnlyToolbox) runQuery(ctx context.Context, sqlText string, maxRows, offset int, tool string) (out QueryOutput, err error) {
	start := time.Now()
	var rows int
	defer func() { t.addHistory(tool, sqlText, start, rows, err) }()
	if t == nil || t.Session == nil {
		return out, errors.New("no active datasource")
	}
	query, err := ReadOnlyStatement(sqlText)
	if err != nil {
		return out, err
	}
	maxRows = normalizeList(maxRows, ReadOnlyDefaultRows, ReadOnlyMaxRows)
	if offset < 0 {
		offset = 0
	}
	runSQL := query
	if offset > 0 {
		if !offsetCapable(query) {
			return out, errors.New("offset is only supported for SELECT/WITH/VALUES/TABLE queries")
		}
		var ok bool
		runSQL, ok = PageSQLFor(t.ConnKind, query, offset, maxRows+1)
		if !ok {
			return out, errors.New("offset is only supported for SELECT/WITH/VALUES/TABLE queries")
		}
	}
	res, err := t.Session.RunStatement(ctx, runSQL)
	if err != nil {
		return out, err
	}
	if res == nil || !res.IsQuery {
		return out, errors.New("statement did not produce a query result")
	}
	out = buildToolQueryOutput(res, maxRows, time.Since(start))
	out = t.maskQueryOutput(out)
	out.Offset = offset
	if out.Truncated && out.RowCount > 0 {
		out.NextOffset = offset + out.RowCount
		out.NextCursor = EncodeQueryCursor(QueryCursor{
			Connection: t.ConnName,
			SQL:        query,
			Offset:     out.NextOffset,
		})
	}
	rows = out.RowCount
	out.Evidence = t.evidence(tool, "", "", query, offset, out.RowCount)
	return out, nil
}

func offsetCapable(query string) bool {
	fields := strings.Fields(query)
	if len(fields) == 0 {
		return false
	}
	switch strings.ToUpper(fields[0]) {
	case "SELECT", "WITH", "VALUES", "TABLE":
		return true
	}
	return false
}

func (t *ReadOnlyToolbox) ExplainQuery(ctx context.Context, sqlText string) (out ExplainQueryOutput, err error) {
	start := time.Now()
	defer func() { t.addHistory("explain_query", sqlText, start, 0, err) }()
	if t == nil || t.Session == nil {
		return out, errors.New("no active datasource")
	}
	query, err := ReadOnlyStatement(sqlText)
	if err != nil {
		return out, err
	}
	if !t.Session.Caps().Has(engine.CapExplain) {
		return out, errors.New("datasource does not support EXPLAIN")
	}
	explainer, ok := t.Session.(engine.PlanExplainer)
	if !ok {
		return out, errors.New("datasource does not support EXPLAIN")
	}
	res, err := explainer.Explain(ctx, query, engine.ExplainOptions{})
	if err != nil {
		return out, err
	}
	out.Text, out.Truncated = aiToolText(res)
	if res != nil && t.ConnKind != "" {
		if nodes, perr := plan.Parse(t.ConnKind, res.Columns, res.Rows); perr == nil {
			out.Nodes = planNodeInfos(nodes)
		}
	}
	if len(out.Text) > ReadOnlyMaxTextBytes {
		out.Text = aiToolClipN(out.Text, ReadOnlyMaxTextBytes)
		out.Truncated = true
	}
	out.Evidence = t.evidence("explain_query", "", "", query, 0, 0)
	return out, nil
}

func (t *ReadOnlyToolbox) maskQueryOutput(out QueryOutput) QueryOutput {
	if t == nil || len(t.MaskColumns) == 0 || len(out.Rows) == 0 {
		return out
	}
	masked := make([]bool, len(out.Columns))
	for i, col := range out.Columns {
		for _, name := range t.MaskColumns {
			if strings.EqualFold(col.Name, name) {
				masked[i] = true
				break
			}
		}
	}
	for r := range out.Rows {
		for i, hide := range masked {
			if hide && i < len(out.Rows[r]) {
				out.Rows[r][i] = "[redacted]"
			}
		}
	}
	return out
}

func buildToolQueryOutput(res *engine.QueryResult, maxRows int, elapsed time.Duration) QueryOutput {
	out := QueryOutput{ElapsedMs: elapsed.Milliseconds(), Rows: [][]any{}}
	if res == nil {
		return out
	}
	for i, name := range res.Columns {
		col := ResultColumn{Name: name}
		if i < len(res.ColumnTypes) {
			col.Type = res.ColumnTypes[i]
		}
		out.Columns = append(out.Columns, col)
	}
	bytes := 0
	for rowIndex, raw := range res.Rows {
		if rowIndex >= maxRows {
			out.Truncated = true
			break
		}
		row := make([]any, len(raw))
		for i, v := range raw {
			row[i] = aiToolValue(v)
		}
		encoded, err := json.Marshal(row)
		if err == nil {
			if bytes+len(encoded) > ReadOnlyMaxResultBytes {
				out.Truncated = true
				break
			}
			bytes += len(encoded)
		}
		out.Rows = append(out.Rows, row)
	}
	out.RowCount = len(out.Rows)
	if res.Truncated || res.HasMore {
		out.Truncated = true
	}
	return out
}
