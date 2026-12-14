package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mcpgo "github.com/modelcontextprotocol/go-sdk/mcp"

	"db-g/app"
	_ "db-g/driver/sqlite"
	"db-g/engine"
)

type authTransport struct{ token string }

func (t authTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+t.token)
	return http.DefaultTransport.RoundTrip(req)
}

func structured[T any](t *testing.T, res *mcpgo.CallToolResult) T {
	t.Helper()
	if res == nil {
		t.Fatal("nil tool result")
	}
	var out T
	if res.StructuredContent != nil {
		raw, err := json.Marshal(res.StructuredContent)
		if err == nil {
			if err := json.Unmarshal(raw, &out); err == nil {
				return out
			}
		}
	}
	// Older SDK paths may only populate text content.
	if len(res.Content) > 0 {
		if text, ok := res.Content[0].(*mcpgo.TextContent); ok {
			if err := json.Unmarshal([]byte(text.Text), &out); err == nil {
				return out
			}
		}
	}
	t.Fatalf("decode structured content: %+v", res)
	return out
}

func TestManagerReadOnlyToolsAndAudit(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "app.db")
	if err := os.WriteFile(dbPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	sess, err := engine.Open(engine.Profile{Kind: "sqlite", Name: "seed", DSN: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	if err := sess.Open(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := sess.RunStatement(t.Context(), "CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT)"); err != nil {
		t.Fatal(err)
	}
	if _, err := sess.RunStatement(t.Context(), "INSERT INTO users (id, name) VALUES (1, 'alice'), (2, 'bob'), (3, 'carol')"); err != nil {
		t.Fatal(err)
	}
	if _, err := sess.RunStatement(t.Context(), "CREATE TABLE orders (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	_ = sess.Close()

	store := app.LoadStore(filepath.Join(dir, "connections.json"))
	prof, err := store.AddProfile(app.ConnProfile{Name: "dev", Kind: "sqlite", Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	history := app.OpenHistory(filepath.Join(dir, "history"))
	mgr := NewManager(store, history, "test")
	if err := mgr.Apply(Config{Enabled: true, Port: 0, Allow: []string{prof.ID}, Token: "secret"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Close)
	status := mgr.Status()
	if !status.Running || status.URL == "" {
		t.Fatalf("status = %+v", status)
	}

	// No token -> 401 before MCP framing.
	resp, err := http.Get(status.URL)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthorized status = %d", resp.StatusCode)
	}

	progress := make(chan *mcpgo.ProgressNotificationParams, 8)
	client := mcpgo.NewClient(&mcpgo.Implementation{Name: "test-client", Version: "1"}, &mcpgo.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, req *mcpgo.ProgressNotificationClientRequest) {
			if req != nil && req.Params != nil {
				select {
				case progress <- req.Params:
				default:
				}
			}
		},
	})
	cs, err := client.Connect(t.Context(), &mcpgo.StreamableClientTransport{
		Endpoint:   status.URL,
		HTTPClient: &http.Client{Transport: authTransport{token: "secret"}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	tools, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	wantTools := map[string]bool{
		toolListConnections: true, toolListSchemas: true, toolListTables: true,
		toolSearchObjects: true, toolDescribeTable: true, toolTableDDL: true,
		toolTableStats: true, toolRunQuery: true, toolFetchMore: true, toolExplainQuery: true,
	}
	for _, tool := range tools.Tools {
		delete(wantTools, tool.Name)
		if tool.Description != app.ToolDescription(tool.Name) {
			t.Fatalf("tool %s description drifted: %q", tool.Name, tool.Description)
		}
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Fatalf("tool %s must be annotated read-only: %+v", tool.Name, tool.Annotations)
		}
	}
	if len(wantTools) != 0 {
		t.Fatalf("missing tools: %v", wantTools)
	}

	if _, err := cs.CallTool(t.Context(), &mcpgo.CallToolParams{
		Name:      toolListSchemas,
		Arguments: map[string]any{"connection": "dev"},
		Meta:      mcpgo.Meta{"progressToken": "progress-1"},
	}); err != nil {
		t.Fatal(err)
	}
	var updates []*mcpgo.ProgressNotificationParams
	for len(updates) < 2 {
		select {
		case update := <-progress:
			updates = append(updates, update)
		case <-time.After(time.Second):
			t.Fatalf("progress updates = %+v", updates)
		}
	}
	if updates[0].ProgressToken != "progress-1" || updates[0].Progress != 0 ||
		updates[1].Progress != 1 || updates[1].Total != 1 {
		t.Fatalf("progress updates = %+v", updates)
	}

	conns := structured[ListConnectionsOutput](t, mustCall(t, cs, toolListConnections, nil))
	if len(conns.Connections) != 1 || conns.Connections[0].Name != "dev" {
		t.Fatalf("connections = %+v", conns)
	}

	resources, err := cs.ListResources(t.Context(), nil)
	if err != nil || len(resources.Resources) != 1 || resources.Resources[0].URI != resourceConnectionsURI {
		t.Fatalf("resources = %+v err=%v", resources, err)
	}
	templates, err := cs.ListResourceTemplates(t.Context(), nil)
	if err != nil || len(templates.ResourceTemplates) != 5 {
		t.Fatalf("resource templates = %+v err=%v", templates, err)
	}
	resourceConns := structured[ListConnectionsOutput](t, readResourceAsTool(t, cs, resourceConnectionsURI))
	if len(resourceConns.Connections) != 1 || resourceConns.Connections[0].Name != "dev" {
		t.Fatalf("connections resource = %+v", resourceConns)
	}
	resourceTables := structured[ListTablesOutput](t, readResourceAsTool(t, cs, "db-g://connections/dev/tables"))
	if len(resourceTables.Tables) != 2 {
		t.Fatalf("tables resource = %+v", resourceTables)
	}
	resourceTable := structured[DescribeTableOutput](t, readResourceAsTool(t, cs, "db-g://connections/dev/schemas/main/tables/users"))
	if len(resourceTable.Columns) != 2 || resourceTable.Table != "users" {
		t.Fatalf("table resource = %+v", resourceTable)
	}
	resourceDDL := structured[TableDDLOutput](t, readResourceAsTool(t, cs, "db-g://connections/dev/schemas/main/tables/users/ddl"))
	if !strings.Contains(strings.ToUpper(resourceDDL.DDL), "CREATE TABLE") {
		t.Fatalf("ddl resource = %+v", resourceDDL)
	}
	if _, err := cs.ReadResource(t.Context(), &mcpgo.ReadResourceParams{URI: "db-g://connections/nope/schemas"}); err == nil {
		t.Fatal("unallowed resource must fail")
	}
	var sawResourceAudit bool
	for _, call := range history.List(prof.ID, 100) {
		if call.Source == "mcp" && call.Tool == "resource" && call.SQL == "db-g://connections/dev/tables" {
			sawResourceAudit = true
			break
		}
	}
	if !sawResourceAudit {
		t.Fatalf("resource read missing from audit: %+v", history.List(prof.ID, 100))
	}

	prompts, err := cs.ListPrompts(t.Context(), nil)
	if err != nil || len(prompts.Prompts) != 3 {
		t.Fatalf("prompts = %+v err=%v", prompts, err)
	}
	investigate, err := cs.GetPrompt(t.Context(), &mcpgo.GetPromptParams{
		Name: "investigate_database", Arguments: map[string]string{"question": "why did orders drop?", "connection": "dev"},
	})
	if err != nil || len(investigate.Messages) != 1 {
		t.Fatalf("investigate prompt = %+v err=%v", investigate, err)
	}
	if text, ok := investigate.Messages[0].Content.(*mcpgo.TextContent); !ok || !strings.Contains(text.Text, "why did orders drop?") {
		t.Fatalf("investigate message = %+v", investigate.Messages[0].Content)
	}
	if _, err := cs.GetPrompt(t.Context(), &mcpgo.GetPromptParams{Name: "investigate_database"}); err == nil {
		t.Fatal("missing prompt argument must fail")
	}
	if overview, err := cs.GetPrompt(t.Context(), &mcpgo.GetPromptParams{Name: "schema_overview"}); err != nil || len(overview.Messages) != 1 {
		t.Fatalf("schema overview prompt = %+v err=%v", overview, err)
	}

	connCompletion, err := cs.Complete(t.Context(), &mcpgo.CompleteParams{
		Ref:      &mcpgo.CompleteReference{Type: "ref/prompt", Name: promptInvestigate},
		Argument: mcpgo.CompleteParamsArgument{Name: "connection", Value: "D"},
	})
	if err != nil || len(connCompletion.Completion.Values) != 1 || connCompletion.Completion.Values[0] != "dev" {
		t.Fatalf("connection completion = %+v err=%v", connCompletion, err)
	}
	tableCompletion, err := cs.Complete(t.Context(), &mcpgo.CompleteParams{
		Ref:      &mcpgo.CompleteReference{Type: "ref/resource", URI: resourceTableTemplate},
		Argument: mcpgo.CompleteParamsArgument{Name: "table", Value: "u"},
		Context:  &mcpgo.CompleteContext{Arguments: map[string]string{"connection": "dev", "schema": "main"}},
	})
	if err != nil || len(tableCompletion.Completion.Values) != 1 || tableCompletion.Completion.Values[0] != "users" {
		t.Fatalf("table completion = %+v err=%v", tableCompletion, err)
	}
	resourceConnCompletion, err := cs.Complete(t.Context(), &mcpgo.CompleteParams{
		Ref:      &mcpgo.CompleteReference{Type: "ref/resource", URI: resourceSchemasTemplate},
		Argument: mcpgo.CompleteParamsArgument{Name: "connection", Value: "de"},
	})
	if err != nil || len(resourceConnCompletion.Completion.Values) != 1 || resourceConnCompletion.Completion.Total != 1 {
		t.Fatalf("resource connection completion = %+v err=%v", resourceConnCompletion, err)
	}
	if _, err := cs.Complete(t.Context(), &mcpgo.CompleteParams{
		Ref:      &mcpgo.CompleteReference{Type: "ref/prompt", Name: "missing"},
		Argument: mcpgo.CompleteParamsArgument{Name: "connection"},
	}); err == nil {
		t.Fatal("unknown prompt completion must fail")
	}

	tables := structured[ListTablesOutput](t, mustCall(t, cs, toolListTables, map[string]any{"connection": "dev"}))
	if len(tables.Tables) != 2 {
		t.Fatalf("tables = %+v", tables)
	}
	tablePage := structured[ListTablesOutput](t, mustCall(t, cs, toolListTables, map[string]any{
		"connection": "dev", "limit": 1, "offset": 0,
	}))
	if len(tablePage.Tables) != 1 || !tablePage.Truncated || tablePage.NextOffset != 1 {
		t.Fatalf("table page = %+v", tablePage)
	}

	desc := structured[DescribeTableOutput](t, mustCall(t, cs, toolDescribeTable, map[string]any{
		"connection": "dev", "table": "users",
	}))
	if len(desc.Columns) != 2 || desc.PrimaryKey[0] != "id" {
		t.Fatalf("describe = %+v", desc)
	}

	ddl := structured[TableDDLOutput](t, mustCall(t, cs, toolTableDDL, map[string]any{
		"connection": "dev", "table": "users",
	}))
	if !strings.Contains(strings.ToUpper(ddl.DDL), "CREATE TABLE") {
		t.Fatalf("ddl = %q", ddl.DDL)
	}

	found := structured[SearchObjectsOutput](t, mustCall(t, cs, toolSearchObjects, map[string]any{
		"connection": "dev", "query": "us",
	}))
	if len(found.Objects) != 1 || found.Objects[0].Name != "users" {
		t.Fatalf("search = %+v", found)
	}

	stats := structured[TableStatsOutput](t, mustCall(t, cs, toolTableStats, map[string]any{
		"connection": "dev", "table": "users",
	}))
	if len(stats.SQL) == 0 || len(stats.Extra) == 0 {
		t.Fatalf("stats missing driver output: %+v", stats)
	}

	q := structured[QueryOutput](t, mustCall(t, cs, toolRunQuery, map[string]any{
		"connection": "dev", "sql": "SELECT id, name FROM users",
	}))
	if q.RowCount != 3 || len(q.Rows) != 3 || q.Rows[0][1] != "alice" {
		t.Fatalf("query = %+v", q)
	}
	page := structured[QueryOutput](t, mustCall(t, cs, toolRunQuery, map[string]any{
		"connection": "dev", "sql": "SELECT id, name FROM users ORDER BY id", "maxRows": 1, "offset": 1,
	}))
	if page.RowCount != 1 || page.Offset != 1 || page.NextOffset != 2 || !page.Truncated || page.NextCursor == "" {
		t.Fatalf("page = %+v", page)
	}
	more := structured[QueryOutput](t, mustCall(t, cs, toolFetchMore, map[string]any{
		"cursor": page.NextCursor,
	}))
	if more.RowCount != 1 || more.Offset != 2 || !strings.Contains(more.Rows[0][1].(string), "carol") {
		t.Fatalf("fetch more = %+v", more)
	}

	explain := structured[ExplainQueryOutput](t, mustCall(t, cs, toolExplainQuery, map[string]any{
		"connection": "dev", "sql": "SELECT * FROM users",
	}))
	if strings.TrimSpace(explain.Text) == "" {
		t.Fatal("empty explain output")
	}

	write := mustCall(t, cs, toolRunQuery, map[string]any{
		"connection": "dev", "sql": "DELETE FROM users",
	})
	if !write.IsError {
		t.Fatalf("write must be rejected: %+v", write)
	}

	calls := history.List(prof.ID, 50)
	var sawQuery, sawRejected bool
	for _, call := range calls {
		if call.Source != "mcp" {
			continue
		}
		if call.Tool == toolRunQuery && call.OK && strings.Contains(call.SQL, "SELECT id") {
			sawQuery = true
		}
		if call.Tool == toolRunQuery && !call.OK && strings.Contains(call.SQL, "DELETE") {
			sawRejected = true
		}
	}
	if !sawQuery || !sawRejected {
		t.Fatalf("audit missing query=%v rejected=%v: %+v", sawQuery, sawRejected, calls)
	}
}

func readResourceAsTool(t *testing.T, cs *mcpgo.ClientSession, uri string) *mcpgo.CallToolResult {
	t.Helper()
	res, err := cs.ReadResource(t.Context(), &mcpgo.ReadResourceParams{URI: uri})
	if err != nil {
		t.Fatalf("read resource %s: %v", uri, err)
	}
	if len(res.Contents) != 1 {
		t.Fatalf("resource contents = %+v", res.Contents)
	}
	return &mcpgo.CallToolResult{Content: []mcpgo.Content{&mcpgo.TextContent{Text: res.Contents[0].Text}}}
}

func mustCall(t *testing.T, cs *mcpgo.ClientSession, name string, args map[string]any) *mcpgo.CallToolResult {
	t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	res, err := cs.CallTool(t.Context(), &mcpgo.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return res
}

func TestManagerRejectsUnallowedConnection(t *testing.T) {
	dir := t.TempDir()
	store := app.LoadStore(filepath.Join(dir, "connections.json"))
	path := filepath.Join(dir, "x.db")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddProfile(app.ConnProfile{Name: "hidden", Kind: "sqlite", Path: path}); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(store, app.OpenHistory(filepath.Join(dir, "history")), "test")
	if _, err := mgr.resolve("hidden"); err == nil {
		// Empty allow list must expose nothing.
		t.Fatal("resolve must reject an empty allow list")
	}
}

func TestClientConfig(t *testing.T) {
	raw, err := ClientConfig(17831, "tok")
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		MCPServers map[string]struct {
			Type    string            `json:"type"`
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}
	srv := cfg.MCPServers["db-g"]
	if srv.Type != "http" || !strings.HasSuffix(srv.URL, "/mcp") ||
		srv.Headers["Authorization"] != "Bearer tok" {
		t.Fatalf("config = %+v", srv)
	}
}

func TestOriginValidation(t *testing.T) {
	m := &Manager{cfg: Config{Port: 17831}}
	r := &http.Request{Header: http.Header{"Origin": {"http://127.0.0.1:17831"}}}
	if !m.originOK(r) {
		t.Fatal("loopback origin must pass")
	}
	r.Header.Set("Origin", "http://evil.example:17831")
	if m.originOK(r) {
		t.Fatal("remote origin must fail")
	}
}

func TestReadOnlyStatement(t *testing.T) {
	if _, err := readOnlyStatement("SELECT 1"); err != nil {
		t.Fatal(err)
	}
	if _, err := readOnlyStatement("DELETE FROM t"); err == nil {
		t.Fatal("write must be rejected")
	}
}

func TestManagerMetadataCacheInvalidatedOnForget(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "cache.db")
	if err := os.WriteFile(dbPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	seed, err := engine.Open(engine.Profile{Kind: "sqlite", Name: "seed", DSN: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	if err := seed.Open(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := seed.RunStatement(t.Context(), "CREATE TABLE users (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	_ = seed.Close()

	store := app.LoadStore(filepath.Join(dir, "connections.json"))
	prof, err := store.AddProfile(app.ConnProfile{Name: "cache", Kind: "sqlite", Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(store, app.OpenHistory(filepath.Join(dir, "history")), "test")
	if err := mgr.Apply(Config{Enabled: true, Port: 0, Allow: []string{prof.ID}, Token: "cache-token"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Close)
	status := mgr.Status()
	client := mcpgo.NewClient(&mcpgo.Implementation{Name: "cache-test"}, nil)
	cs, err := client.Connect(t.Context(), &mcpgo.StreamableClientTransport{
		Endpoint: status.URL, HTTPClient: &http.Client{Transport: authTransport{token: "cache-token"}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	tables := structured[ListTablesOutput](t, mustCall(t, cs, toolListTables, map[string]any{"connection": "cache"}))
	if len(tables.Tables) != 1 || tables.Tables[0].Name != "users" {
		t.Fatalf("initial tables = %+v", tables)
	}

	// 外部建表后，60 秒 TTL 内应继续返回缓存。
	write, err := engine.Open(engine.Profile{Kind: "sqlite", Name: "write", DSN: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	if err := write.Open(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := write.RunStatement(t.Context(), "CREATE TABLE orders (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	_ = write.Close()
	cached := structured[ListTablesOutput](t, mustCall(t, cs, toolListTables, map[string]any{"connection": "cache"}))
	if len(cached.Tables) != 1 {
		t.Fatalf("cache hit expected, got %+v", cached)
	}

	mgr.Forget(prof.ID)
	refreshed := structured[ListTablesOutput](t, mustCall(t, cs, toolListTables, map[string]any{"connection": "cache"}))
	if len(refreshed.Tables) != 2 {
		t.Fatalf("forget should refresh metadata: %+v", refreshed)
	}
}
