package mcp

import (
	"context"
	"fmt"
	"strings"
	"time"

	mcpgo "github.com/modelcontextprotocol/go-sdk/mcp"

	"db-g/app"
)

const (
	completionLimit   = 100
	completionTimeout = 2 * time.Second
)

// complete 实现 MCP completion/complete：prompt 的 connection 参数，
// 以及资源模板的 connection/schema/table 变量。所有值都来自当前 allowlist。
func (m *Manager) complete(ctx context.Context, req *mcpgo.CompleteRequest) (*mcpgo.CompleteResult, error) {
	if req == nil || req.Params == nil || req.Params.Ref == nil {
		return nil, fmt.Errorf("completion request is missing a reference")
	}
	params := req.Params
	ref := params.Ref
	name := strings.TrimSpace(params.Argument.Name)
	value := params.Argument.Value
	contextArgs := map[string]string{}
	if params.Context != nil {
		contextArgs = params.Context.Arguments
	}

	var values []string
	switch ref.Type {
	case "ref/prompt":
		if !knownPrompt(ref.Name) {
			return nil, fmt.Errorf("unknown prompt %q", ref.Name)
		}
		if name == "connection" {
			values = m.connectionNames()
		}
	case "ref/resource":
		if !knownResourceTemplate(ref.URI) {
			return nil, fmt.Errorf("unknown resource template %q", ref.URI)
		}
		switch name {
		case "connection":
			values = m.connectionNames()
		case "schema":
			if resourceTemplateHas(ref.URI, "schema") {
				name := strings.TrimSpace(contextArgs["connection"])
				values = m.schemasForCompletion(ctx, name)
			}
		case "table":
			if resourceTemplateHas(ref.URI, "table") {
				conn := strings.TrimSpace(contextArgs["connection"])
				schema := strings.TrimSpace(contextArgs["schema"])
				values = m.tablesForCompletion(ctx, conn, schema)
			}
		}
	default:
		return nil, fmt.Errorf("unsupported completion reference type %q", ref.Type)
	}

	values, total := filterCompletions(values, value)
	return &mcpgo.CompleteResult{Completion: mcpgo.CompletionResultDetails{
		Values:  values,
		Total:   total,
		HasMore: total > len(values),
	}}, nil
}

func (m *Manager) connectionNames() []string {
	profiles, _ := m.allowedProfiles()
	names := make([]string, 0, len(profiles))
	for _, p := range profiles {
		names = append(names, p.Name)
	}
	return names
}

func (m *Manager) schemasForCompletion(ctx context.Context, name string) []string {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	prof, err := m.resolve(name)
	if err != nil {
		return nil
	}
	key := metadataKey(prof.ID, "completion_schemas")
	if out, ok := cacheLookup[app.ListSchemasOutput](m, key); ok {
		return out.Schemas
	}
	qctx, _, sess, cleanup, err := m.session(ctx, name, completionTimeout)
	if err != nil {
		return nil
	}
	defer cleanup()
	out, err := app.NewReadOnlyToolbox(sess, prof.ID, prof.Name, nil).ListSchemas(qctx)
	if err != nil {
		return nil
	}
	cacheStore(m, key, app.ListSchemasOutput{Schemas: out})
	return out
}

func (m *Manager) tablesForCompletion(ctx context.Context, name, schema string) []string {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	prof, err := m.resolve(name)
	if err != nil {
		return nil
	}
	schema = strings.TrimSpace(schema)
	key := metadataKey(prof.ID, "completion_tables", schema)
	if out, ok := cacheLookup[app.ListTablesOutput](m, key); ok {
		return tableNames(out.Tables)
	}
	qctx, _, sess, cleanup, err := m.session(ctx, name, completionTimeout)
	if err != nil {
		return nil
	}
	defer cleanup()
	out, err := app.NewReadOnlyToolbox(sess, prof.ID, prof.Name, nil).ListTables(qctx, schema, "", app.ReadOnlyMaxList, 0)
	if err != nil {
		return nil
	}
	cacheStore(m, key, out)
	return tableNames(out.Tables)
}

func tableNames(objects []app.ObjectInfo) []string {
	names := make([]string, 0, len(objects))
	for _, o := range objects {
		names = append(names, o.Name)
	}
	return names
}

func filterCompletions(all []string, prefix string) ([]string, int) {
	prefix = strings.ToLower(strings.TrimSpace(prefix))
	values := make([]string, 0, min(len(all), completionLimit))
	total := 0
	for _, v := range all {
		if prefix != "" && !strings.HasPrefix(strings.ToLower(v), prefix) {
			continue
		}
		total++
		if len(values) < completionLimit {
			values = append(values, v)
		}
	}
	return values, total
}

func knownPrompt(name string) bool {
	switch name {
	case promptInvestigate, promptDiagnoseQuery, promptSchemaOverview:
		return true
	}
	return false
}

func knownResourceTemplate(uri string) bool {
	switch uri {
	case resourceSchemasTemplate, resourceTablesTemplate, resourceSchemaTablesTemp,
		resourceTableTemplate, resourceTableDDLTemplate:
		return true
	}
	return false
}

func resourceTemplateHas(uri, variable string) bool {
	return strings.Contains(uri, "{"+variable+"}")
}
