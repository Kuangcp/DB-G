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
	toolFetchMore       = "fetch_more"
	toolExplainQuery    = "explain_query"

	metadataTimeout = 5 * time.Second
)

type NoArgs struct{}

type ConnectionInfo = app.ConnectionInfo
type SkippedConnection = app.SkippedConnection
type ListConnectionsOutput = app.ListConnectionsOutput
type ListSchemasOutput = app.ListSchemasOutput
type ObjectInfo = app.ObjectInfo
type ListTablesOutput = app.ListTablesOutput
type SearchObjectsOutput = app.SearchObjectsOutput
type DescribeTableOutput = app.DescribeTableOutput
type ColumnInfo = app.ReadOnlyColumnInfo
type ForeignKeyInfo = app.ForeignKeyInfo
type IndexInfo = app.IndexInfo
type TableDDLOutput = app.TableDDLOutput
type ExtraStat = app.ExtraStat
type TableStatsOutput = app.TableStatsOutput
type QueryOutput = app.QueryOutput
type ResultColumn = app.ResultColumn
type ExplainQueryOutput = app.ExplainQueryOutput

type ListSchemasInput struct {
	Connection string `json:"connection" jsonschema:"datasource name from list_connections"`
}

type ListTablesInput struct {
	Connection string `json:"connection" jsonschema:"datasource name from list_connections"`
	Schema     string `json:"schema,omitempty" jsonschema:"optional schema/database"`
	Pattern    string `json:"pattern,omitempty" jsonschema:"optional case-insensitive name filter"`
	Limit      int    `json:"limit,omitempty" jsonschema:"maximum objects to return (default 500, max 2000)"`
	Offset     int    `json:"offset,omitempty" jsonschema:"pagination offset; use nextOffset from the previous page"`
}

type SearchObjectsInput struct {
	Connection string `json:"connection" jsonschema:"datasource name from list_connections"`
	Schema     string `json:"schema,omitempty" jsonschema:"optional schema/database"`
	Query      string `json:"query" jsonschema:"case-insensitive table/view name or comment fragment"`
	Limit      int    `json:"limit,omitempty" jsonschema:"maximum results (default 50, max 200)"`
	Offset     int    `json:"offset,omitempty" jsonschema:"pagination offset; use nextOffset from the previous page"`
}

type DescribeTableInput struct {
	Connection string `json:"connection" jsonschema:"datasource name from list_connections"`
	Schema     string `json:"schema,omitempty" jsonschema:"optional schema/database"`
	Table      string `json:"table" jsonschema:"table or view name"`
}

type TableDDLInput struct {
	Connection string `json:"connection" jsonschema:"datasource name from list_connections"`
	Schema     string `json:"schema,omitempty" jsonschema:"optional schema/database"`
	Table      string `json:"table" jsonschema:"table or view name"`
	Kind       string `json:"kind,omitempty" jsonschema:"table (default), view, or materialized-view"`
}

type TableStatsInput struct {
	Connection string `json:"connection" jsonschema:"datasource name from list_connections"`
	Schema     string `json:"schema,omitempty" jsonschema:"optional schema/database"`
	Table      string `json:"table" jsonschema:"table name"`
}

type RunQueryInput struct {
	Connection string `json:"connection" jsonschema:"datasource name from list_connections"`
	SQL        string `json:"sql" jsonschema:"one read-only SQL statement"`
	MaxRows    int    `json:"maxRows,omitempty" jsonschema:"maximum rows (default 100, max 200)"`
	Offset     int    `json:"offset,omitempty" jsonschema:"pagination offset; use nextOffset from the previous page"`
}

type FetchMoreInput struct {
	Cursor  string `json:"cursor" jsonschema:"nextCursor from a previous run_query/fetch_more result"`
	MaxRows int    `json:"maxRows,omitempty" jsonschema:"maximum rows (default 100, max 200)"`
}

type ExplainQueryInput struct {
	Connection string `json:"connection" jsonschema:"datasource name from list_connections"`
	SQL        string `json:"sql" jsonschema:"one read-only SQL statement to explain"`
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
		"List tables and views in a schema. Use search_objects and limit/offset for large schemas; nextOffset pages results."), m.listTables)

	addTool[SearchObjectsInput, SearchObjectsOutput](s, readOnlyTool(toolSearchObjects, "Search objects",
		"Search table/view names and comments by case-insensitive fragment; nextOffset pages results."), m.searchObjects)

	addTool[DescribeTableInput, DescribeTableOutput](s, readOnlyTool(toolDescribeTable, "Describe table",
		"Describe columns, primary key, foreign keys, and indexes of a table or view."), m.describeTable)

	addTool[TableDDLInput, TableDDLOutput](s, readOnlyTool(toolTableDDL, "Table DDL",
		"Return the CREATE statement for a table or view (truncated to 8 KiB)."), m.tableDDL)

	addTool[TableStatsInput, TableStatsOutput](s, readOnlyTool(toolTableStats, "Table statistics",
		"Return estimated row/column/byte statistics for a table when the datasource supports them."), m.tableStats)

	addTool[RunQueryInput, QueryOutput](s, readOnlyTool(toolRunQuery, "Run query",
		"Run exactly one read-only SQL statement. offset pages SELECT/WITH/VALUES/TABLE results; writes are rejected."), m.runQuery)

	addTool[FetchMoreInput, QueryOutput](s, readOnlyTool(toolFetchMore, "Fetch more",
		"Read the next page using the nextCursor returned by run_query or fetch_more."), m.fetchMore)

	addTool[ExplainQueryInput, ExplainQueryOutput](s, readOnlyTool(toolExplainQuery, "Explain query",
		"Run the datasource's EXPLAIN for one read-only SQL statement."), m.explainQuery)
}

// addTool 与 mcpgo.AddTool 相同，但把返回给客户端的错误统一脱敏。
// 驱动错误里可能带 DSN/密码，不能原样进 agent 上下文。
func addTool[In, Out any](s *mcpgo.Server, tool *mcpgo.Tool, h mcpgo.ToolHandlerFor[In, Out]) {
	mcpgo.AddTool[In, Out](s, tool, func(ctx context.Context, req *mcpgo.CallToolRequest, in In) (*mcpgo.CallToolResult, Out, error) {
		notifyToolProgress(ctx, req, tool.Name, 0, 1, tool.Name+" started")
		res, out, err := h(ctx, req, in)
		if err != nil {
			err = errors.New(app.RedactDSN(err.Error()))
			notifyToolProgress(ctx, req, tool.Name, 1, 1, tool.Name+" failed")
		} else {
			notifyToolProgress(ctx, req, tool.Name, 1, 1, tool.Name+" finished")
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
	prof, err = m.resolve(in.Connection)
	if err != nil {
		return nil, out, err
	}
	key := metadataKey(prof.ID, toolListSchemas)
	if cached, ok := cacheLookup[ListSchemasOutput](m, key); ok {
		if app.DebugEnabled() {
			app.LogDebug("mcp", "metadata cache hit", "tool", toolListSchemas, "conn", prof.Name)
		}
		return nil, cached, nil
	}
	qctx, prof, sess, cleanup, err := m.session(ctx, in.Connection, metadataTimeout)
	if err != nil {
		return nil, out, err
	}
	defer cleanup()
	out.Schemas, err = app.NewReadOnlyToolbox(sess, prof.ID, prof.Name, nil).ListSchemas(qctx)
	if err == nil {
		cacheStore(m, key, out)
	}
	return nil, out, err
}

func (m *Manager) listTables(ctx context.Context, req *mcpgo.CallToolRequest, in ListTablesInput) (res *mcpgo.CallToolResult, out ListTablesOutput, err error) {
	start := time.Now()
	var prof app.ConnProfile
	defer func() { m.audit(req, toolListTables, prof, "", start, len(out.Tables), err) }()
	prof, err = m.resolve(in.Connection)
	if err != nil {
		return nil, out, err
	}
	key := metadataKey(prof.ID, toolListTables, in.Schema,
		strings.ToLower(strings.TrimSpace(in.Pattern)), fmt.Sprint(in.Limit), fmt.Sprint(in.Offset))
	if cached, ok := cacheLookup[ListTablesOutput](m, key); ok {
		if app.DebugEnabled() {
			app.LogDebug("mcp", "metadata cache hit", "tool", toolListTables, "conn", prof.Name)
		}
		return nil, cached, nil
	}
	qctx, prof, sess, cleanup, err := m.session(ctx, in.Connection, metadataTimeout)
	if err != nil {
		return nil, out, err
	}
	defer cleanup()
	out, err = app.NewReadOnlyToolbox(sess, prof.ID, prof.Name, nil).ListTables(qctx, in.Schema, in.Pattern, in.Limit, in.Offset)
	if err == nil {
		cacheStore(m, key, out)
	}
	return nil, out, err
}

func (m *Manager) searchObjects(ctx context.Context, req *mcpgo.CallToolRequest, in SearchObjectsInput) (res *mcpgo.CallToolResult, out SearchObjectsOutput, err error) {
	start := time.Now()
	var prof app.ConnProfile
	defer func() { m.audit(req, toolSearchObjects, prof, "", start, len(out.Objects), err) }()
	prof, err = m.resolve(in.Connection)
	if err != nil {
		return nil, out, err
	}
	key := metadataKey(prof.ID, toolSearchObjects, in.Schema,
		strings.ToLower(strings.TrimSpace(in.Query)), fmt.Sprint(in.Limit), fmt.Sprint(in.Offset))
	if cached, ok := cacheLookup[SearchObjectsOutput](m, key); ok {
		if app.DebugEnabled() {
			app.LogDebug("mcp", "metadata cache hit", "tool", toolSearchObjects, "conn", prof.Name)
		}
		return nil, cached, nil
	}
	qctx, prof, sess, cleanup, err := m.session(ctx, in.Connection, metadataTimeout)
	if err != nil {
		return nil, out, err
	}
	defer cleanup()
	out, err = app.NewReadOnlyToolbox(sess, prof.ID, prof.Name, nil).SearchObjects(qctx, in.Schema, in.Query, in.Limit, in.Offset)
	if err == nil {
		cacheStore(m, key, out)
	}
	return nil, out, err
}

func (m *Manager) describeTable(ctx context.Context, req *mcpgo.CallToolRequest, in DescribeTableInput) (res *mcpgo.CallToolResult, out DescribeTableOutput, err error) {
	start := time.Now()
	var prof app.ConnProfile
	defer func() { m.audit(req, toolDescribeTable, prof, "", start, len(out.Columns), err) }()
	prof, err = m.resolve(in.Connection)
	if err != nil {
		return nil, out, err
	}
	key := metadataKey(prof.ID, toolDescribeTable, in.Schema, in.Table)
	if cached, ok := cacheLookup[DescribeTableOutput](m, key); ok {
		if app.DebugEnabled() {
			app.LogDebug("mcp", "metadata cache hit", "tool", toolDescribeTable, "conn", prof.Name)
		}
		return nil, cached, nil
	}
	qctx, prof, sess, cleanup, err := m.session(ctx, in.Connection, metadataTimeout)
	if err != nil {
		return nil, out, err
	}
	defer cleanup()
	out, err = app.NewReadOnlyToolbox(sess, prof.ID, prof.Name, nil).DescribeTable(qctx, in.Schema, in.Table)
	if err == nil {
		cacheStore(m, key, out)
	}
	return nil, out, err
}

func (m *Manager) tableDDL(ctx context.Context, req *mcpgo.CallToolRequest, in TableDDLInput) (res *mcpgo.CallToolResult, out TableDDLOutput, err error) {
	start := time.Now()
	var prof app.ConnProfile
	defer func() { m.audit(req, toolTableDDL, prof, "", start, 1, err) }()
	prof, err = m.resolve(in.Connection)
	if err != nil {
		return nil, out, err
	}
	key := metadataKey(prof.ID, toolTableDDL, in.Schema, in.Table, strings.ToLower(strings.TrimSpace(in.Kind)))
	if cached, ok := cacheLookup[TableDDLOutput](m, key); ok {
		if app.DebugEnabled() {
			app.LogDebug("mcp", "metadata cache hit", "tool", toolTableDDL, "conn", prof.Name)
		}
		return nil, cached, nil
	}
	qctx, prof, sess, cleanup, err := m.session(ctx, in.Connection, metadataTimeout)
	if err != nil {
		return nil, out, err
	}
	defer cleanup()
	out, err = app.NewReadOnlyToolbox(sess, prof.ID, prof.Name, nil).TableDDL(qctx, in.Schema, in.Table, in.Kind)
	if err == nil {
		cacheStore(m, key, out)
	}
	return nil, out, err
}

func (m *Manager) tableStats(ctx context.Context, req *mcpgo.CallToolRequest, in TableStatsInput) (res *mcpgo.CallToolResult, out TableStatsOutput, err error) {
	start := time.Now()
	var prof app.ConnProfile
	defer func() { m.audit(req, toolTableStats, prof, "", start, 1, err) }()
	prof, err = m.resolve(in.Connection)
	if err != nil {
		return nil, out, err
	}
	key := metadataKey(prof.ID, toolTableStats, in.Schema, in.Table)
	if cached, ok := cacheLookup[TableStatsOutput](m, key); ok {
		if app.DebugEnabled() {
			app.LogDebug("mcp", "metadata cache hit", "tool", toolTableStats, "conn", prof.Name)
		}
		return nil, cached, nil
	}
	qctx, prof, sess, cleanup, err := m.session(ctx, in.Connection, metadataTimeout)
	if err != nil {
		return nil, out, err
	}
	defer cleanup()
	out, err = app.NewReadOnlyToolbox(sess, prof.ID, prof.Name, nil).TableStats(qctx, in.Schema, in.Table)
	if err == nil {
		cacheStore(m, key, out)
	}
	return nil, out, err
}

func (m *Manager) runQuery(ctx context.Context, req *mcpgo.CallToolRequest, in RunQueryInput) (res *mcpgo.CallToolResult, out QueryOutput, err error) {
	start := time.Now()
	var prof app.ConnProfile
	defer func() { m.audit(req, toolRunQuery, prof, strings.TrimSpace(in.SQL), start, out.RowCount, err) }()
	prof, err = m.resolve(in.Connection)
	if err != nil {
		return nil, out, err
	}
	qctx, prof, sess, cleanup, err := m.session(ctx, in.Connection, 0)
	if err != nil {
		return nil, out, err
	}
	defer cleanup()
	out, err = app.NewReadOnlyToolbox(sess, prof.ID, prof.Name, nil).RunQuery(qctx, in.SQL, in.MaxRows, in.Offset)
	return nil, out, err
}

func (m *Manager) fetchMore(ctx context.Context, req *mcpgo.CallToolRequest, in FetchMoreInput) (res *mcpgo.CallToolResult, out QueryOutput, err error) {
	start := time.Now()
	var prof app.ConnProfile
	cursor, cerr := app.DecodeQueryCursor(in.Cursor)
	if cerr != nil {
		return nil, out, cerr
	}
	defer func() { m.audit(req, toolFetchMore, prof, cursor.SQL, start, out.RowCount, err) }()
	prof, err = m.resolve(cursor.Connection)
	if err != nil {
		return nil, out, err
	}
	qctx, prof, sess, cleanup, err := m.session(ctx, cursor.Connection, 0)
	if err != nil {
		return nil, out, err
	}
	defer cleanup()
	out, err = app.NewReadOnlyToolbox(sess, prof.ID, prof.Name, nil).FetchMore(qctx, in.Cursor, in.MaxRows)
	return nil, out, err
}

func (m *Manager) explainQuery(ctx context.Context, req *mcpgo.CallToolRequest, in ExplainQueryInput) (res *mcpgo.CallToolResult, out ExplainQueryOutput, err error) {
	start := time.Now()
	var prof app.ConnProfile
	defer func() { m.audit(req, toolExplainQuery, prof, strings.TrimSpace(in.SQL), start, 0, err) }()
	prof, err = m.resolve(in.Connection)
	if err != nil {
		return nil, out, err
	}
	qctx, prof, sess, cleanup, err := m.session(ctx, in.Connection, 0)
	if err != nil {
		return nil, out, err
	}
	defer cleanup()
	out, err = app.NewReadOnlyToolbox(sess, prof.ID, prof.Name, nil).ExplainQuery(qctx, in.SQL)
	return nil, out, err
}

func readOnlyStatement(raw string) (string, error) {
	return app.ReadOnlyStatement(raw)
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
