package mcp

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	mcpgo "github.com/modelcontextprotocol/go-sdk/mcp"

	"db-g/app"
	_ "db-g/driver/clickhouse"
	_ "db-g/driver/mysql"
	_ "db-g/driver/postgres"
	_ "db-g/driver/sqlite"
	"db-g/engine"
	"db-g/internal/integration"
)

type mcpDriverCase struct {
	name           string
	profile        func(t *testing.T) app.ConnProfile
	ddl            func(table string) string
	insert         func(table string) string
	write          func(table string) string
	rawWrite       func(table string) string
	ignoreWriteErr bool // clickhouse-go reports DDL/DML as a bad connection after applying it
}

func TestMCPReadOnlyDrivers(t *testing.T) {
	cases := []mcpDriverCase{
		{
			name: "sqlite",
			profile: func(t *testing.T) app.ConnProfile {
				dir := t.TempDir()
				path := filepath.Join(dir, "mcp.db")
				if err := os.WriteFile(path, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				return app.ConnProfile{Name: "mcp-sqlite", Kind: "sqlite", Path: path}
			},
			ddl: func(table string) string {
				return fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY, name TEXT)", table)
			},
			insert: func(table string) string {
				return fmt.Sprintf("INSERT INTO %s (id, name) VALUES (1, 'alice'), (2, 'bob'), (3, 'carol')", table)
			},
			write: func(table string) string { return fmt.Sprintf("DELETE FROM %s", table) },
			rawWrite: func(table string) string {
				return fmt.Sprintf("INSERT INTO %s (id, name) VALUES (99, 'raw')", table)
			},
		},
		{
			name:    "mysql",
			profile: mysqlIntegrationProfile,
			ddl: func(table string) string {
				return fmt.Sprintf("CREATE TABLE %s (id INT PRIMARY KEY, name VARCHAR(64))", table)
			},
			insert: func(table string) string {
				return fmt.Sprintf("INSERT INTO %s (id, name) VALUES (1, 'alice'), (2, 'bob'), (3, 'carol')", table)
			},
			write: func(table string) string { return fmt.Sprintf("DELETE FROM %s", table) },
			rawWrite: func(table string) string {
				return fmt.Sprintf("INSERT INTO %s (id, name) VALUES (99, 'raw')", table)
			},
		},
		{
			name:    "postgres",
			profile: postgresIntegrationProfile,
			ddl: func(table string) string {
				return fmt.Sprintf("CREATE TABLE %s (id INT PRIMARY KEY, name TEXT)", table)
			},
			insert: func(table string) string {
				return fmt.Sprintf("INSERT INTO %s (id, name) VALUES (1, 'alice'), (2, 'bob'), (3, 'carol')", table)
			},
			write: func(table string) string { return fmt.Sprintf("DELETE FROM %s", table) },
			rawWrite: func(table string) string {
				return fmt.Sprintf("INSERT INTO %s (id, name) VALUES (99, 'raw')", table)
			},
		},
		{
			name:           "clickhouse",
			ignoreWriteErr: true,
			profile:        clickhouseIntegrationProfile,
			ddl: func(table string) string {
				return fmt.Sprintf("CREATE TABLE %s (id Int32, name String) ENGINE=Memory", table)
			},
			insert: func(table string) string {
				return fmt.Sprintf("INSERT INTO %s (id, name) VALUES (1, 'alice'), (2, 'bob'), (3, 'carol')", table)
			},
			write: func(table string) string { return fmt.Sprintf("DELETE FROM %s", table) },
			rawWrite: func(table string) string {
				return fmt.Sprintf("INSERT INTO %s (id, name) VALUES (99, 'raw')", table)
			},
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			runMCPReadOnlyCase(t, tc)
		})
	}
}

func runMCPReadOnlyCase(t *testing.T, tc mcpDriverCase) {
	t.Helper()
	profile := tc.profile(t)
	if !app.SupportsReadOnly(profile) {
		t.Fatalf("driver %s is not eligible for MCP read-only", profile.Kind)
	}
	table := fmt.Sprintf("mcp_it_%d", time.Now().UnixNano())
	seed, err := engine.Open(app.EngineProfile(profile, false))
	if err != nil {
		t.Fatal(err)
	}
	if err := seed.Open(t.Context()); err != nil {
		integration.SkipOrFailf(t, "%s unavailable: %v", tc.name, err)
	}
	t.Cleanup(func() { _ = seed.Close() })
	t.Cleanup(func() {
		cleanup, err := engine.Open(app.EngineProfile(profile, false))
		if err != nil {
			return
		}
		defer cleanup.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := cleanup.Open(ctx); err != nil {
			return
		}
		_, _ = cleanup.RunStatement(ctx, "DROP TABLE IF EXISTS "+table)
	})
	if _, err := seed.RunStatement(t.Context(), tc.ddl(table)); err != nil && !tc.ignoreWriteErr {
		t.Fatalf("create table: %v", err)
	}
	if _, err := seed.RunStatement(t.Context(), tc.insert(table)); err != nil && !tc.ignoreWriteErr {
		t.Fatalf("seed row: %v", err)
	}
	if res, err := seed.RunStatement(t.Context(), "SELECT id, name FROM "+table+" WHERE id = 1"); err != nil || res == nil || len(res.Rows) != 1 {
		t.Fatalf("seed verification failed: res=%+v err=%v", res, err)
	}

	dir := t.TempDir()
	store := app.LoadStore(filepath.Join(dir, "connections.json"))
	prof, err := store.AddProfile(profile)
	if err != nil {
		t.Fatal(err)
	}
	history := app.OpenHistory(filepath.Join(dir, "history"))
	mgr := NewManager(store, history, "test")
	if err := mgr.Apply(Config{Enabled: true, Port: 0, Allow: []string{prof.ID}, Token: "mcp-it-token"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Close)
	status := mgr.Status()
	if !status.Running || status.URL == "" {
		t.Fatalf("status = %+v", status)
	}

	client := mcpgo.NewClient(&mcpgo.Implementation{Name: "mcp-it", Version: "1"}, nil)
	cs, err := client.Connect(t.Context(), &mcpgo.StreamableClientTransport{
		Endpoint:   status.URL,
		HTTPClient: &http.Client{Transport: authTransport{token: "mcp-it-token"}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	conns := structured[ListConnectionsOutput](t, mustCall(t, cs, toolListConnections, nil))
	foundConn := false
	for _, c := range conns.Connections {
		if c.Name == prof.Name {
			foundConn = true
		}
	}
	if !foundConn {
		t.Fatalf("connection %q not listed: %+v", prof.Name, conns)
	}

	tables := structured[ListTablesOutput](t, mustCall(t, cs, toolListTables, map[string]any{
		"connection": prof.Name,
	}))
	foundTable := false
	for _, obj := range tables.Tables {
		if obj.Name == table {
			foundTable = true
			break
		}
	}
	if !foundTable {
		t.Fatalf("table %q not listed: %+v", table, tables)
	}

	desc := structured[DescribeTableOutput](t, mustCall(t, cs, toolDescribeTable, map[string]any{
		"connection": prof.Name, "table": table,
	}))
	if len(desc.Columns) < 2 {
		t.Fatalf("columns: %+v", desc)
	}
	cols := map[string]bool{}
	for _, c := range desc.Columns {
		cols[c.Name] = true
	}
	if !cols["id"] || !cols["name"] {
		t.Fatalf("columns: %+v", desc.Columns)
	}

	ddl := structured[TableDDLOutput](t, mustCall(t, cs, toolTableDDL, map[string]any{
		"connection": prof.Name, "table": table,
	}))
	if !strings.Contains(strings.ToUpper(ddl.DDL), "CREATE") || !strings.Contains(ddl.DDL, table) {
		t.Fatalf("ddl: %+v", ddl)
	}

	q := structured[QueryOutput](t, mustCall(t, cs, toolRunQuery, map[string]any{
		"connection": prof.Name, "sql": "SELECT id, name FROM " + table + " ORDER BY id",
	}))
	if q.RowCount != 3 || len(q.Rows) != 3 || fmt.Sprint(q.Rows[0][1]) != "alice" {
		t.Fatalf("query: %+v", q)
	}
	page := structured[QueryOutput](t, mustCall(t, cs, toolRunQuery, map[string]any{
		"connection": prof.Name, "sql": "SELECT id, name FROM " + table + " ORDER BY id",
		"maxRows": 1, "offset": 1,
	}))
	if page.RowCount != 1 || page.Offset != 1 || page.NextOffset != 2 || !page.Truncated {
		t.Fatalf("query page: %+v", page)
	}

	explain := structured[ExplainQueryOutput](t, mustCall(t, cs, toolExplainQuery, map[string]any{
		"connection": prof.Name, "sql": "SELECT id, name FROM " + table,
	}))
	if strings.TrimSpace(explain.Text) == "" {
		t.Fatalf("explain empty: %+v", explain)
	}

	write := mustCall(t, cs, toolRunQuery, map[string]any{
		"connection": prof.Name, "sql": tc.write(table),
	})
	if !write.IsError {
		t.Fatalf("write must be rejected: %+v", write)
	}

	// MCP 只读会话本身也必须挡住写操作，不能只依赖 SQL 分类器。
	sess := pooledSession(mgr, prof.ID)
	if sess == nil {
		t.Fatal("MCP did not open a pooled session")
	}
	_, rawErr := sess.RunStatement(t.Context(), tc.rawWrite(table))
	rawRows, rawQueryErr := sess.RunStatement(t.Context(), "SELECT id FROM "+table+" WHERE id = 99")
	if rawQueryErr != nil {
		t.Fatalf("verify raw write: %v", rawQueryErr)
	}
	if rawRows != nil && len(rawRows.Rows) != 0 {
		t.Fatalf("read-only session persisted raw write (err=%v): %+v", rawErr, rawRows.Rows)
	}

	calls := history.List(prof.ID, 100)
	sawRead, sawRejected := false, false
	for _, call := range calls {
		if call.Source != "mcp" {
			continue
		}
		switch call.Tool {
		case toolRunQuery:
			if call.OK && strings.Contains(call.SQL, "SELECT id, name") {
				sawRead = true
			}
			if !call.OK {
				sawRejected = true
			}
		}
	}
	if !sawRead || !sawRejected {
		t.Fatalf("audit read=%v rejected=%v: %+v", sawRead, sawRejected, calls)
	}
}

func pooledSession(m *Manager, id string) engine.Session {
	if m == nil || m.pool == nil {
		return nil
	}
	m.pool.mu.Lock()
	defer m.pool.mu.Unlock()
	if e := m.pool.entries[id]; e != nil {
		return e.session
	}
	return nil
}

func mysqlIntegrationProfile(t *testing.T) app.ConnProfile {
	t.Helper()
	host := os.Getenv("DB_G_MYSQL_HOST")
	if host == "" {
		integration.SkipOrFail(t, "DB_G_MYSQL_HOST 未设置")
	}
	return app.ConnProfile{
		Name: "mcp-mysql", Kind: "mysql", Host: host,
		Port: envPort("DB_G_MYSQL_PORT", 3306),
		User: os.Getenv("DB_G_MYSQL_USER"), Password: os.Getenv("DB_G_MYSQL_PASSWORD"),
		Database: os.Getenv("DB_G_MYSQL_DATABASE"),
	}
}

func postgresIntegrationProfile(t *testing.T) app.ConnProfile {
	t.Helper()
	host := os.Getenv("DB_G_PG_HOST")
	if host == "" {
		integration.SkipOrFail(t, "DB_G_PG_HOST 未设置")
	}
	return app.ConnProfile{
		Name: "mcp-postgres", Kind: "postgres", Host: host,
		Port: envPort("DB_G_PG_PORT", 5432),
		User: os.Getenv("DB_G_PG_USER"), Password: os.Getenv("DB_G_PG_PASSWORD"),
		Database: os.Getenv("DB_G_PG_DATABASE"),
	}
}

func clickhouseIntegrationProfile(t *testing.T) app.ConnProfile {
	t.Helper()
	host := os.Getenv("DB_G_CK_HOST")
	if host == "" {
		integration.SkipOrFail(t, "DB_G_CK_HOST 未设置")
	}
	protocol := os.Getenv("DB_G_CK_PROTOCOL")
	port := 9000
	switch protocol {
	case "http":
		port = 8123
	case "https":
		port = 8443
	}
	return app.ConnProfile{
		Name: "mcp-clickhouse", Kind: "clickhouse", Host: host,
		Port: envPort("DB_G_CK_PORT", port), Protocol: protocol,
		User: os.Getenv("DB_G_CK_USER"), Password: os.Getenv("DB_G_CK_PASSWORD"),
		Database: os.Getenv("DB_G_CK_DATABASE"),
	}
}

func envPort(name string, fallback int) int {
	if v := os.Getenv(name); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}
