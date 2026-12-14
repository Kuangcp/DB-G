package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	mcpgo "github.com/modelcontextprotocol/go-sdk/mcp"

	"db-g/app"
)

const (
	resourceConnectionsURI = "db-g://connections"

	resourceSchemasTemplate    = "db-g://connections/{connection}/schemas"
	resourceTablesTemplate     = "db-g://connections/{connection}/tables"
	resourceSchemaTablesTemp   = "db-g://connections/{connection}/schemas/{schema}/tables"
	resourceTableTemplate      = "db-g://connections/{connection}/schemas/{schema}/tables/{table}"
	resourceTableDDLTemplate   = "db-g://connections/{connection}/schemas/{schema}/tables/{table}/ddl"
	resourceJSONMIME           = "application/json"
	resourceConnectionReadName = "connections"
)

func (m *Manager) registerResources(s *mcpgo.Server) {
	s.AddResource(&mcpgo.Resource{
		URI:         resourceConnectionsURI,
		Name:        resourceConnectionReadName,
		Title:       "Visible datasources",
		Description: "Datasources exposed to MCP, with name, kind and tags.",
		MIMEType:    resourceJSONMIME,
	}, m.readResource)

	s.AddResourceTemplate(&mcpgo.ResourceTemplate{
		URITemplate: resourceSchemasTemplate,
		Name:        "datasource_schemas",
		Title:       "Datasource schemas",
		Description: "Schemas/databases of an MCP-visible datasource as JSON.",
		MIMEType:    resourceJSONMIME,
	}, m.readResource)
	s.AddResourceTemplate(&mcpgo.ResourceTemplate{
		URITemplate: resourceTablesTemplate,
		Name:        "datasource_tables",
		Title:       "Datasource tables",
		Description: "Tables and views in the default schema of an MCP-visible datasource as JSON.",
		MIMEType:    resourceJSONMIME,
	}, m.readResource)
	s.AddResourceTemplate(&mcpgo.ResourceTemplate{
		URITemplate: resourceSchemaTablesTemp,
		Name:        "schema_tables",
		Title:       "Schema tables",
		Description: "Tables and views in one schema as JSON.",
		MIMEType:    resourceJSONMIME,
	}, m.readResource)
	s.AddResourceTemplate(&mcpgo.ResourceTemplate{
		URITemplate: resourceTableTemplate,
		Name:        "table_metadata",
		Title:       "Table metadata",
		Description: "Columns, primary key, foreign keys and indexes of a table or view as JSON.",
		MIMEType:    resourceJSONMIME,
	}, m.readResource)
	s.AddResourceTemplate(&mcpgo.ResourceTemplate{
		URITemplate: resourceTableDDLTemplate,
		Name:        "table_ddl",
		Title:       "Table DDL",
		Description: "CREATE statement of a table or view as JSON.",
		MIMEType:    resourceJSONMIME,
	}, m.readResource)
}

func (m *Manager) readResource(ctx context.Context, req *mcpgo.ReadResourceRequest) (result *mcpgo.ReadResourceResult, err error) {
	start := time.Now()
	uri := req.Params.URI
	var prof app.ConnProfile
	var rows int
	defer func() { m.auditResource(req, prof, uri, start, rows, err) }()
	if uri == resourceConnectionsURI {
		profiles, skipped := m.allowedProfiles()
		out := app.ListConnectionsOutput{Connections: []app.ConnectionInfo{}, Skipped: skipped}
		for _, p := range profiles {
			info := app.ConnectionInfo{Name: p.Name, Kind: p.Kind}
			for _, tag := range p.Tags {
				info.Tags = append(info.Tags, tag.Label)
			}
			out.Connections = append(out.Connections, info)
		}
		return jsonResource(uri, out)
	}

	u, perr := url.Parse(uri)
	if perr != nil || u.Scheme != "db-g" || u.Host != resourceConnectionReadName {
		return nil, mcpgo.ResourceNotFoundError(uri)
	}
	parts, perr := resourcePathParts(u)
	if perr != nil || len(parts) < 2 {
		return nil, mcpgo.ResourceNotFoundError(uri)
	}
	connName := parts[0]
	prof, err = m.resolve(connName)
	if err != nil {
		return nil, mcpgo.ResourceNotFoundError(uri)
	}

	qctx, gotProf, sess, cleanup, err := m.session(ctx, connName, metadataTimeout)
	if err != nil {
		return nil, resourceError(err)
	}
	prof = gotProf
	defer cleanup()
	tools := app.NewReadOnlyToolbox(sess, prof.ID, prof.Name, nil)

	switch {
	case len(parts) == 2 && parts[1] == "schemas":
		schemas, err := tools.ListSchemas(qctx)
		if err != nil {
			return nil, resourceError(err)
		}
		rows = len(schemas)
		return jsonResource(uri, app.ListSchemasOutput{Schemas: schemas})
	case len(parts) == 2 && parts[1] == "tables":
		out, err := tools.ListTables(qctx, "", "", app.ReadOnlyDefaultList, 0)
		if err != nil {
			return nil, resourceError(err)
		}
		rows = len(out.Tables)
		return jsonResource(uri, out)
	case len(parts) == 4 && parts[1] == "schemas" && parts[3] == "tables":
		out, err := tools.ListTables(qctx, parts[2], "", app.ReadOnlyDefaultList, 0)
		if err != nil {
			return nil, resourceError(err)
		}
		rows = len(out.Tables)
		return jsonResource(uri, out)
	case len(parts) == 5 && parts[1] == "schemas" && parts[3] == "tables":
		out, err := tools.DescribeTable(qctx, parts[2], parts[4])
		if err != nil {
			return nil, resourceError(err)
		}
		rows = len(out.Columns)
		return jsonResource(uri, out)
	case len(parts) == 6 && parts[1] == "schemas" && parts[3] == "tables" && parts[5] == "ddl":
		out, err := tools.TableDDL(qctx, parts[2], parts[4], "")
		if err != nil {
			// Views need an explicit kind; retry once before surfacing the error.
			out, err = tools.TableDDL(qctx, parts[2], parts[4], "view")
		}
		if err != nil {
			return nil, resourceError(err)
		}
		rows = 1
		return jsonResource(uri, out)
	}
	return nil, mcpgo.ResourceNotFoundError(uri)
}

func resourcePathParts(u *url.URL) ([]string, error) {
	raw := strings.TrimPrefix(u.EscapedPath(), "/")
	if raw == "" {
		return nil, nil
	}
	parts := strings.Split(raw, "/")
	for i := range parts {
		p, err := url.PathUnescape(parts[i])
		if err != nil || p == "" {
			return nil, fmt.Errorf("invalid resource path")
		}
		parts[i] = p
	}
	return parts, nil
}

func (m *Manager) auditResource(req *mcpgo.ReadResourceRequest, prof app.ConnProfile, uri string, start time.Time, rows int, err error) {
	if m == nil || prof.ID == "" {
		return
	}
	dur := time.Since(start).Milliseconds()
	entry := app.HistoryEntry{
		ConnID: prof.ID, ConnName: prof.Name, SQL: uri, DurMS: dur,
		OK: err == nil, Rows: rows, Source: "mcp", Tool: "resource",
	}
	if req != nil {
		entry.Client = m.clientNameForSession(req.Session)
	}
	if err != nil {
		entry.Err = app.RedactDSN(err.Error())
	}
	if m.history != nil {
		if herr := m.history.Add(entry); herr != nil {
			app.LogWarn("mcp", "resource audit write failed", "uri", uri, "err", herr.Error())
		}
	}
	if err != nil {
		app.LogWarn("mcp", "resource failed", "conn", prof.Name, "uri", uri,
			"dur_ms", dur, "err", entry.Err)
		return
	}
	app.LogInfo("mcp", "resource ok", "conn", prof.Name, "uri", uri,
		"dur_ms", dur, "rows", rows)
}

func resourceError(err error) error {
	if err == nil {
		return nil
	}
	return errors.New(app.RedactDSN(err.Error()))
}

func jsonResource(uri string, v any) (*mcpgo.ReadResourceResult, error) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return &mcpgo.ReadResourceResult{Contents: []*mcpgo.ResourceContents{{
		URI:      uri,
		MIMEType: resourceJSONMIME,
		Text:     string(data),
	}}}, nil
}
