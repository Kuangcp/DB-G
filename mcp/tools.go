package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	mcpgo "github.com/modelcontextprotocol/go-sdk/mcp"

	"db-g/app"
	"db-g/engine"
)

const (
	toolListConnections = "list_connections"
	toolListSchemas     = "list_schemas"
	toolListTables      = "list_tables"
	toolSearchObjects   = "search_objects"
	toolDescribeTable   = "describe_table"
	toolTableDDL        = "table_ddl"
	toolTableStats      = "table_stats"
	toolRunQuery        = "run_query"
	toolExplainQuery    = "explain_query"

	metadataTimeout = 5 * time.Second
	defaultListSize = 500
	maxListSize     = 2000
	defaultSearch   = 50
	maxSearch       = 200
	maxDDLBytes     = 8 << 10
)

type NoArgs struct{}

type ConnectionInfo struct {
	Name string   `json:"name"`
	Kind string   `json:"kind"`
	Tags []string `json:"tags,omitempty"`
}

type SkippedConnection struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

type ListConnectionsOutput struct {
	Connections []ConnectionInfo    `json:"connections"`
	Skipped     []SkippedConnection `json:"skipped,omitempty"`
}

type ListSchemasInput struct {
	Connection string `json:"connection" jsonschema:"datasource name from list_connections"`
}

type ListSchemasOutput struct {
	Schemas []string `json:"schemas"`
}

type ListTablesInput struct {
	Connection string `json:"connection" jsonschema:"datasource name from list_connections"`
	Schema     string `json:"schema,omitempty" jsonschema:"optional schema/database"`
	Pattern    string `json:"pattern,omitempty" jsonschema:"optional case-insensitive name filter"`
	Limit      int    `json:"limit,omitempty" jsonschema:"maximum objects to return (default 500, max 2000)"`
}

type ObjectInfo struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Schema string `json:"schema,omitempty"`
}

type ListTablesOutput struct {
	Tables    []ObjectInfo `json:"tables"`
	Truncated bool         `json:"truncated"`
}

type SearchObjectsInput struct {
	Connection string `json:"connection" jsonschema:"datasource name from list_connections"`
	Schema     string `json:"schema,omitempty" jsonschema:"optional schema/database"`
	Query      string `json:"query" jsonschema:"case-insensitive table/view name or comment fragment"`
	Limit      int    `json:"limit,omitempty" jsonschema:"maximum results (default 50, max 200)"`
}

type SearchObjectsOutput struct {
	Objects   []ObjectInfo `json:"objects"`
	Truncated bool         `json:"truncated"`
}

type DescribeTableInput struct {
	Connection string `json:"connection" jsonschema:"datasource name from list_connections"`
	Schema     string `json:"schema,omitempty" jsonschema:"optional schema/database"`
	Table      string `json:"table" jsonschema:"table or view name"`
}

type ColumnInfo struct {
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
	Schema      string           `json:"schema,omitempty"`
	Table       string           `json:"table"`
	Columns     []ColumnInfo     `json:"columns"`
	PrimaryKey  []string         `json:"primaryKey,omitempty"`
	ForeignKeys []ForeignKeyInfo `json:"foreignKeys,omitempty"`
	Indexes     []IndexInfo      `json:"indexes,omitempty"`
	Warnings    []string         `json:"warnings,omitempty"`
}

type TableDDLInput struct {
	Connection string `json:"connection" jsonschema:"datasource name from list_connections"`
	Schema     string `json:"schema,omitempty" jsonschema:"optional schema/database"`
	Table      string `json:"table" jsonschema:"table or view name"`
	Kind       string `json:"kind,omitempty" jsonschema:"table (default), view, or materialized-view"`
}

type TableDDLOutput struct {
	Kind      string `json:"kind"`
	DDL       string `json:"ddl"`
	Truncated bool   `json:"truncated"`
}

type TableStatsInput struct {
	Connection string `json:"connection" jsonschema:"datasource name from list_connections"`
	Schema     string `json:"schema,omitempty" jsonschema:"optional schema/database"`
	Table      string `json:"table" jsonschema:"table name"`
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
}

type RunQueryInput struct {
	Connection string `json:"connection" jsonschema:"datasource name from list_connections"`
	SQL        string `json:"sql" jsonschema:"one read-only SQL statement"`
	MaxRows    int    `json:"maxRows,omitempty" jsonschema:"maximum rows (default 100, max 200)"`
}

type ExplainQueryInput struct {
	Connection string `json:"connection" jsonschema:"datasource name from list_connections"`
	SQL        string `json:"sql" jsonschema:"one read-only SQL statement to explain"`
}

type ExplainQueryOutput struct {
	Text      string `json:"text"`
	Truncated bool   `json:"truncated"`
}

// readOnlyTool marks every tool as read-only so MCP clients/permission layers can
// distinguish db-g's data plane from generic tools.
func readOnlyTool(name, title, description string) *mcpgo.Tool {
	no := false
	return &mcpgo.Tool{
		Name:        name,
		Description: description,
		Annotations: &mcpgo.ToolAnnotations{
			Title:           title,
			ReadOnlyHint:    true,
			DestructiveHint: &no,
			OpenWorldHint:   &no,
			IdempotentHint:  true,
		},
	}
}

func (m *Manager) registerTools(s *mcpgo.Server) {
	addTool[NoArgs, ListConnectionsOutput](s, readOnlyTool(toolListConnections, "List connections",
		"List datasources exposed to MCP. Names are the only identifiers accepted by other tools."), m.listConnections)

	addTool[ListSchemasInput, ListSchemasOutput](s, readOnlyTool(toolListSchemas, "List schemas",
		"List schemas/databases of a datasource. Returns an empty list for single-schema sources."), m.listSchemas)

	addTool[ListTablesInput, ListTablesOutput](s, readOnlyTool(toolListTables, "List tables",
		"List tables and views in a schema. Use search_objects for large schemas."), m.listTables)

	addTool[SearchObjectsInput, SearchObjectsOutput](s, readOnlyTool(toolSearchObjects, "Search objects",
		"Search table/view names and comments by case-insensitive fragment."), m.searchObjects)

	addTool[DescribeTableInput, DescribeTableOutput](s, readOnlyTool(toolDescribeTable, "Describe table",
		"Describe columns, primary key, foreign keys, and indexes of a table or view."), m.describeTable)

	addTool[TableDDLInput, TableDDLOutput](s, readOnlyTool(toolTableDDL, "Table DDL",
		"Return the CREATE statement for a table or view (truncated to 8 KiB)."), m.tableDDL)

	addTool[TableStatsInput, TableStatsOutput](s, readOnlyTool(toolTableStats, "Table statistics",
		"Return estimated row/column/byte statistics for a table when the datasource supports them."), m.tableStats)

	addTool[RunQueryInput, QueryOutput](s, readOnlyTool(toolRunQuery, "Run query",
		"Run exactly one read-only SQL statement (SELECT/SHOW/DESCRIBE/EXPLAIN). Writes are rejected."), m.runQuery)

	addTool[ExplainQueryInput, ExplainQueryOutput](s, readOnlyTool(toolExplainQuery, "Explain query",
		"Run the datasource's EXPLAIN for one read-only SQL statement."), m.explainQuery)
}

// addTool 与 mcpgo.AddTool 相同，但把返回给客户端的错误统一脱敏。
// 驱动错误里可能带 DSN/密码，不能原样进 agent 上下文。
func addTool[In, Out any](s *mcpgo.Server, tool *mcpgo.Tool, h mcpgo.ToolHandlerFor[In, Out]) {
	mcpgo.AddTool[In, Out](s, tool, func(ctx context.Context, req *mcpgo.CallToolRequest, in In) (*mcpgo.CallToolResult, Out, error) {
		res, out, err := h(ctx, req, in)
		if err != nil {
			err = errors.New(app.RedactDSN(err.Error()))
		}
		return res, out, err
	})
}

func (m *Manager) listConnections(_ context.Context, req *mcpgo.CallToolRequest, _ NoArgs) (res *mcpgo.CallToolResult, out ListConnectionsOutput, err error) {
	start := time.Now()
	defer func() { m.audit(req, toolListConnections, app.ConnProfile{}, "", start, len(out.Connections), err) }()
	profiles, skipped := m.allowedProfiles()
	for _, p := range profiles {
		info := ConnectionInfo{Name: p.Name, Kind: p.Kind}
		for _, tag := range p.Tags {
			info.Tags = append(info.Tags, tag.Label)
		}
		out.Connections = append(out.Connections, info)
	}
	out.Skipped = skipped
	return nil, out, nil
}

func (m *Manager) listSchemas(ctx context.Context, req *mcpgo.CallToolRequest, in ListSchemasInput) (res *mcpgo.CallToolResult, out ListSchemasOutput, err error) {
	start := time.Now()
	var prof app.ConnProfile
	defer func() { m.audit(req, toolListSchemas, prof, "", start, len(out.Schemas), err) }()
	qctx, prof, sess, cleanup, err := m.session(ctx, in.Connection, metadataTimeout)
	if err != nil {
		return nil, out, err
	}
	defer cleanup()
	if l, ok := sess.(engine.SchemaLister); ok {
		out.Schemas, err = l.Schemas(qctx)
		if err != nil {
			return nil, out, err
		}
	}
	if out.Schemas == nil {
		out.Schemas = []string{}
	}
	return nil, out, nil
}

func (m *Manager) listTables(ctx context.Context, req *mcpgo.CallToolRequest, in ListTablesInput) (res *mcpgo.CallToolResult, out ListTablesOutput, err error) {
	start := time.Now()
	var prof app.ConnProfile
	defer func() { m.audit(req, toolListTables, prof, "", start, len(out.Tables), err) }()
	limit := in.Limit
	if limit <= 0 {
		limit = defaultListSize
	}
	if limit > maxListSize {
		limit = maxListSize
	}
	qctx, prof, sess, cleanup, err := m.session(ctx, in.Connection, metadataTimeout)
	if err != nil {
		return nil, out, err
	}
	defer cleanup()
	if !sess.Caps().Has(engine.CapObjects) {
		return nil, out, errors.New("datasource does not support object listing")
	}
	pattern := strings.ToLower(strings.TrimSpace(in.Pattern))
	for _, kind := range []engine.ObjectKind{engine.ObjectTable, engine.ObjectView} {
		objs, err := engine.ObjectsOf(qctx, sess, in.Schema, kind)
		if err != nil {
			return nil, out, err
		}
		for _, o := range objs {
			if pattern != "" && !strings.Contains(strings.ToLower(o.Name), pattern) {
				continue
			}
			if len(out.Tables) >= limit {
				out.Truncated = true
				return nil, out, nil
			}
			out.Tables = append(out.Tables, ObjectInfo{Kind: o.Kind.String(), Name: o.Name, Schema: o.Schema})
		}
	}
	return nil, out, nil
}

func (m *Manager) searchObjects(ctx context.Context, req *mcpgo.CallToolRequest, in SearchObjectsInput) (res *mcpgo.CallToolResult, out SearchObjectsOutput, err error) {
	start := time.Now()
	var prof app.ConnProfile
	defer func() { m.audit(req, toolSearchObjects, prof, "", start, len(out.Objects), err) }()
	query := strings.ToLower(strings.TrimSpace(in.Query))
	if query == "" {
		return nil, out, errors.New("query is required")
	}
	limit := in.Limit
	if limit <= 0 {
		limit = defaultSearch
	}
	if limit > maxSearch {
		limit = maxSearch
	}
	qctx, prof, sess, cleanup, err := m.session(ctx, in.Connection, metadataTimeout)
	if err != nil {
		return nil, out, err
	}
	defer cleanup()
	if !sess.Caps().Has(engine.CapObjects) {
		return nil, out, errors.New("datasource does not support object listing")
	}
	for _, kind := range []engine.ObjectKind{engine.ObjectTable, engine.ObjectView} {
		objs, err := engine.ObjectsOf(qctx, sess, in.Schema, kind)
		if err != nil {
			return nil, out, err
		}
		for _, o := range objs {
			haystack := strings.ToLower(o.Name + " " + o.Comment)
			if !strings.Contains(haystack, query) {
				continue
			}
			if len(out.Objects) >= limit {
				out.Truncated = true
				return nil, out, nil
			}
			out.Objects = append(out.Objects, ObjectInfo{Kind: o.Kind.String(), Name: o.Name, Schema: o.Schema})
		}
	}
	return nil, out, nil
}

func (m *Manager) describeTable(ctx context.Context, req *mcpgo.CallToolRequest, in DescribeTableInput) (res *mcpgo.CallToolResult, out DescribeTableOutput, err error) {
	start := time.Now()
	var prof app.ConnProfile
	defer func() { m.audit(req, toolDescribeTable, prof, "", start, len(out.Columns), err) }()
	if strings.TrimSpace(in.Table) == "" {
		return nil, out, errors.New("table is required")
	}
	qctx, prof, sess, cleanup, err := m.session(ctx, in.Connection, metadataTimeout)
	if err != nil {
		return nil, out, err
	}
	defer cleanup()
	if !sess.Caps().Has(engine.CapColumns) {
		return nil, out, errors.New("datasource does not support column listing")
	}
	out.Schema, out.Table = in.Schema, in.Table
	cols, err := engine.ColumnsOf(qctx, sess, in.Schema, in.Table)
	if err != nil {
		return nil, out, err
	}
	for _, c := range cols {
		out.Columns = append(out.Columns, ColumnInfo{
			Name: c.Name, Type: c.Type, Nullable: c.Nullable,
			PrimaryKey: c.PrimaryKey, Generated: c.Generated, Comment: c.Comment,
		})
		if c.PrimaryKey {
			out.PrimaryKey = append(out.PrimaryKey, c.Name)
		}
	}
	if sess.Caps().Has(engine.CapIndexes) {
		if idx, ierr := engine.IndexesOf(qctx, sess, in.Schema, in.Table); ierr == nil {
			for _, x := range idx {
				out.Indexes = append(out.Indexes, IndexInfo{
					Name: x.Name, Columns: x.Columns, Unique: x.Unique,
					Primary: x.Primary, Type: x.Type, Predicate: x.Predicate,
				})
			}
		} else if !errors.Is(ierr, engine.ErrUnsupported) {
			out.Warnings = append(out.Warnings, "indexes: "+app.RedactDSN(ierr.Error()))
		}
	}
	if sess.Caps().Has(engine.CapForeignKeys) {
		if fks, ferr := engine.ForeignKeysOf(qctx, sess, in.Schema, in.Table); ferr == nil {
			for _, fk := range fks {
				out.ForeignKeys = append(out.ForeignKeys, ForeignKeyInfo{
					Column: fk.Column, RefSchema: fk.RefSchema,
					RefTable: fk.RefTable, RefColumn: fk.RefColumn,
				})
			}
		} else if !errors.Is(ferr, engine.ErrUnsupported) {
			out.Warnings = append(out.Warnings, "foreign keys: "+app.RedactDSN(ferr.Error()))
		}
	}
	return nil, out, nil
}

func (m *Manager) tableDDL(ctx context.Context, req *mcpgo.CallToolRequest, in TableDDLInput) (res *mcpgo.CallToolResult, out TableDDLOutput, err error) {
	start := time.Now()
	var prof app.ConnProfile
	defer func() { m.audit(req, toolTableDDL, prof, "", start, 1, err) }()
	if strings.TrimSpace(in.Table) == "" {
		return nil, out, errors.New("table is required")
	}
	qctx, prof, sess, cleanup, err := m.session(ctx, in.Connection, metadataTimeout)
	if err != nil {
		return nil, out, err
	}
	defer cleanup()
	if !sess.Caps().Has(engine.CapObjectDDL) {
		return nil, out, errors.New("datasource does not support DDL")
	}
	kinds := []engine.ObjectKind{engine.ObjectTable}
	switch strings.ToLower(strings.TrimSpace(in.Kind)) {
	case "", "table":
	case "view":
		kinds = []engine.ObjectKind{engine.ObjectView}
	case "materialized-view", "materialized_view":
		kinds = []engine.ObjectKind{engine.ObjectMaterializedView}
	default:
		return nil, out, fmt.Errorf("unknown kind %q", in.Kind)
	}
	if in.Kind == "" {
		kinds = append(kinds, engine.ObjectView, engine.ObjectMaterializedView)
	}
	var lastErr error
	for _, kind := range kinds {
		ddl, derr := engine.ObjectDDLOf(qctx, sess, in.Schema, engine.DBObject{
			Kind: kind, Name: in.Table, Schema: in.Schema,
		})
		if derr != nil {
			lastErr = derr
			continue
		}
		out.Kind = kind.String()
		out.DDL = ddl
		if len(out.DDL) > maxDDLBytes {
			out.DDL = truncateString(out.DDL, maxDDLBytes)
			out.Truncated = true
		}
		return nil, out, nil
	}
	return nil, out, lastErr
}

func (m *Manager) tableStats(ctx context.Context, req *mcpgo.CallToolRequest, in TableStatsInput) (res *mcpgo.CallToolResult, out TableStatsOutput, err error) {
	start := time.Now()
	var prof app.ConnProfile
	defer func() { m.audit(req, toolTableStats, prof, "", start, 1, err) }()
	if strings.TrimSpace(in.Table) == "" {
		return nil, out, errors.New("table is required")
	}
	qctx, prof, sess, cleanup, err := m.session(ctx, in.Connection, metadataTimeout)
	if err != nil {
		return nil, out, err
	}
	defer cleanup()
	if !sess.Caps().Has(engine.CapObjectStats) {
		return nil, out, errors.New("datasource does not support table statistics")
	}
	stats, err := engine.ObjectStatsOf(qctx, sess, in.Schema, engine.ObjectTable, in.Table)
	if err != nil {
		return nil, out, err
	}
	if stats == nil {
		return nil, out, errors.New("datasource returned no statistics")
	}
	out.Rows, out.Columns = stats.Rows, stats.Columns
	out.DataBytes, out.IndexBytes = stats.DataBytes, stats.IndexBytes
	for _, x := range stats.Extra {
		out.Extra = append(out.Extra, ExtraStat{Key: x.Key, Value: x.Value})
	}
	out.SQL = stats.SQL
	out.ExactRowsSQL = stats.ExactRowsSQL
	return nil, out, nil
}

func (m *Manager) runQuery(ctx context.Context, req *mcpgo.CallToolRequest, in RunQueryInput) (res *mcpgo.CallToolResult, out QueryOutput, err error) {
	start := time.Now()
	var prof app.ConnProfile
	defer func() { m.audit(req, toolRunQuery, prof, strings.TrimSpace(in.SQL), start, out.RowCount, err) }()
	prof, err = m.resolve(in.Connection)
	if err != nil {
		return nil, out, err
	}
	query, err := readOnlyStatement(in.SQL)
	if err != nil {
		return nil, out, err
	}
	qctx, prof, sess, cleanup, err := m.session(ctx, in.Connection, 0)
	if err != nil {
		return nil, out, err
	}
	defer cleanup()
	queryStart := time.Now()
	table, err := sess.RunStatement(qctx, query)
	if err != nil {
		return nil, out, err
	}
	if table == nil || !table.IsQuery {
		return nil, out, errors.New("statement did not produce a query result")
	}
	out = buildQueryOutput(table, in.MaxRows, time.Since(queryStart))
	return nil, out, nil
}

func (m *Manager) explainQuery(ctx context.Context, req *mcpgo.CallToolRequest, in ExplainQueryInput) (res *mcpgo.CallToolResult, out ExplainQueryOutput, err error) {
	start := time.Now()
	var prof app.ConnProfile
	defer func() { m.audit(req, toolExplainQuery, prof, strings.TrimSpace(in.SQL), start, 0, err) }()
	prof, err = m.resolve(in.Connection)
	if err != nil {
		return nil, out, err
	}
	query, err := readOnlyStatement(in.SQL)
	if err != nil {
		return nil, out, err
	}
	qctx, prof, sess, cleanup, err := m.session(ctx, in.Connection, 0)
	if err != nil {
		return nil, out, err
	}
	defer cleanup()
	if !sess.Caps().Has(engine.CapExplain) {
		return nil, out, errors.New("datasource does not support EXPLAIN")
	}
	explainer, ok := sess.(engine.PlanExplainer)
	if !ok {
		return nil, out, errors.New("datasource does not support EXPLAIN")
	}
	table, err := explainer.Explain(qctx, query, engine.ExplainOptions{})
	if err != nil {
		return nil, out, err
	}
	out.Text, out.Truncated = resultText(table, maxTextBytes)
	return nil, out, nil
}

func readOnlyStatement(raw string) (string, error) {
	stmts := app.SplitStatements(raw)
	if len(stmts) != 1 {
		return "", errors.New("read-only mode allows exactly one statement")
	}
	query := strings.TrimSpace(raw[stmts[0].Start:stmts[0].End])
	if issue := app.ReadOnlyIssue(query); issue != "" {
		return "", errors.New(issue)
	}
	return query, nil
}

func queryTimeout(prof app.ConnProfile) time.Duration {
	d := time.Duration(prof.QueryTimeout) * time.Second
	if d <= 0 || d > 30*time.Second {
		d = 30 * time.Second
	}
	return d
}

// session resolves a datasource name and borrows a read-only session.
func (m *Manager) session(ctx context.Context, name string, timeout time.Duration) (context.Context, app.ConnProfile, engine.Session, func(), error) {
	prof, err := m.resolve(name)
	if err != nil {
		return nil, app.ConnProfile{}, nil, nil, err
	}
	if timeout <= 0 {
		timeout = queryTimeout(prof)
	}
	m.mu.Lock()
	pool := m.pool
	m.mu.Unlock()
	if pool == nil {
		return nil, prof, nil, nil, errors.New("mcp server is not running")
	}
	sess, release, err := pool.acquire(ctx, prof)
	if err != nil {
		return nil, prof, nil, nil, err
	}
	qctx, cancel := context.WithTimeout(ctx, timeout)
	cleanup := func() {
		cancel()
		release()
	}
	return qctx, prof, sess, cleanup, nil
}

func (m *Manager) allowedProfiles() ([]app.ConnProfile, []SkippedConnection) {
	cfg := m.config()
	if m.store == nil || len(cfg.Allow) == 0 {
		return nil, nil
	}
	allow := make(map[string]bool, len(cfg.Allow))
	for _, id := range cfg.Allow {
		allow[id] = true
	}
	all := m.store.List()
	counts := map[string]int{}
	for _, p := range all {
		if allow[p.ID] && Eligible(p) {
			counts[p.Name]++
		}
	}
	out := make([]app.ConnProfile, 0, len(counts))
	var skipped []SkippedConnection
	for _, p := range all {
		if !allow[p.ID] {
			continue
		}
		if !Eligible(p) {
			skipped = append(skipped, SkippedConnection{Name: p.Name, Reason: "not a supported read-only SQL datasource"})
			continue
		}
		if counts[p.Name] > 1 {
			skipped = append(skipped, SkippedConnection{Name: p.Name, Reason: "duplicate datasource name; rename it first"})
			continue
		}
		out = append(out, p)
	}
	return out, skipped
}

func (m *Manager) resolve(name string) (app.ConnProfile, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return app.ConnProfile{}, errors.New("connection is required")
	}
	profiles, skipped := m.allowedProfiles()
	for _, p := range profiles {
		if p.Name == name {
			return p, nil
		}
	}
	for _, s := range skipped {
		if s.Name == name {
			return app.ConnProfile{}, errors.New(s.Reason)
		}
	}
	return app.ConnProfile{}, fmt.Errorf("datasource %q is not allowed for MCP", name)
}

func (m *Manager) audit(req *mcpgo.CallToolRequest, tool string, prof app.ConnProfile, sql string, start time.Time, rows int, err error) {
	dur := time.Since(start).Milliseconds()
	entry := app.HistoryEntry{
		ConnID: prof.ID, ConnName: prof.Name, SQL: sql, DurMS: dur,
		OK: err == nil, Rows: rows, Source: "mcp", Client: m.clientName(req), Tool: tool,
	}
	if err != nil {
		entry.Err = app.RedactDSN(err.Error())
	}
	if m.history != nil {
		if herr := m.history.Add(entry); herr != nil {
			app.LogWarn("mcp", "audit write failed", "tool", tool, "err", herr.Error())
		}
	}
	if err != nil {
		app.LogWarn("mcp", "tool failed", "tool", tool, "conn", prof.Name,
			"dur_ms", dur, "err", entry.Err)
		return
	}
	app.LogInfo("mcp", "tool ok", "tool", tool, "conn", prof.Name,
		"dur_ms", dur, "rows", rows)
}
