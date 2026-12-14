package app

import (
	"encoding/json"

	"db-g/ai"
)

// ToolDefinition 是 agent/MCP 共用的一只只读工具定义。
// SingleSchema 是绑定当前连接时使用的参数 schema；MultiSchema 额外接受 connection。
type ToolDefinition struct {
	Name          string
	Description   string
	SingleSchema  json.RawMessage
	MultiSchema   json.RawMessage
	Cacheable     bool
	NeedsApproval bool
	ReadOnly      bool
}

const connectionArgSchema = `{"type":"string"}`

var readOnlyToolDefinitions = []ToolDefinition{
	{
		Name:         "list_connections",
		Description:  "List datasources available to this agent; names are the only identifiers accepted by tools that take a connection.",
		SingleSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{}}`),
		MultiSchema:  json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{}}`),
		ReadOnly:     true,
	},
	{
		Name:         "list_schemas",
		Description:  "List schemas/databases in a datasource. Returns an empty list for single-schema sources.",
		SingleSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{}}`),
		MultiSchema:  json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"connection":` + connectionArgSchema + `}}`),
		Cacheable:    true,
		ReadOnly:     true,
	},
	{
		Name:         "list_tables",
		Description:  "List tables and views; use pattern or search_objects for large schemas; nextOffset pages results.",
		SingleSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"schema":{"type":"string"},"pattern":{"type":"string"},"limit":{"type":"integer","minimum":1},"offset":{"type":"integer","minimum":0}}}`),
		MultiSchema:  json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"connection":{"type":"string"},"schema":{"type":"string"},"pattern":{"type":"string"},"limit":{"type":"integer","minimum":1},"offset":{"type":"integer","minimum":0}}}`),
		Cacheable:    true,
		ReadOnly:     true,
	},
	{
		Name:         "search_objects",
		Description:  "Search table/view names, comments, and column names/comments by case-insensitive fragment; nextOffset pages results.",
		SingleSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"schema":{"type":"string"},"query":{"type":"string"},"limit":{"type":"integer","minimum":1},"offset":{"type":"integer","minimum":0}},"required":["query"]}`),
		MultiSchema:  json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"connection":{"type":"string"},"schema":{"type":"string"},"query":{"type":"string"},"limit":{"type":"integer","minimum":1},"offset":{"type":"integer","minimum":0}},"required":["query"]}`),
		Cacheable:    true,
		ReadOnly:     true,
	},
	{
		Name:         "describe_table",
		Description:  "Describe columns, primary key, foreign keys, and indexes of a table or view.",
		SingleSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"schema":{"type":"string"},"table":{"type":"string"}},"required":["table"]}`),
		MultiSchema:  json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"connection":{"type":"string"},"schema":{"type":"string"},"table":{"type":"string"}},"required":["table"]}`),
		Cacheable:    true,
		ReadOnly:     true,
	},
	{
		Name:         "table_ddl",
		Description:  "Return the CREATE statement for a table or view (truncated to 8 KiB).",
		SingleSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"schema":{"type":"string"},"table":{"type":"string"},"kind":{"type":"string","enum":["table","view","materialized-view"]}},"required":["table"]}`),
		MultiSchema:  json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"connection":{"type":"string"},"schema":{"type":"string"},"table":{"type":"string"},"kind":{"type":"string","enum":["table","view","materialized-view"]}},"required":["table"]}`),
		Cacheable:    true,
		ReadOnly:     true,
	},
	{
		Name:          "table_stats",
		Description:   "Return estimated row/column/byte statistics for a table when supported.",
		SingleSchema:  json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"schema":{"type":"string"},"table":{"type":"string"}},"required":["table"]}`),
		MultiSchema:   json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"connection":{"type":"string"},"schema":{"type":"string"},"table":{"type":"string"}},"required":["table"]}`),
		Cacheable:     true,
		NeedsApproval: true,
		ReadOnly:      true,
	},
	{
		Name:          "run_query",
		Description:   "Run exactly one read-only SQL statement; offset pages SELECT/WITH/VALUES/TABLE queries.",
		SingleSchema:  json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"sql":{"type":"string"},"maxRows":{"type":"integer","minimum":1,"maximum":200},"offset":{"type":"integer","minimum":0}},"required":["sql"]}`),
		MultiSchema:   json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"connection":{"type":"string"},"sql":{"type":"string"},"maxRows":{"type":"integer","minimum":1,"maximum":200},"offset":{"type":"integer","minimum":0}},"required":["sql"]}`),
		NeedsApproval: true,
		ReadOnly:      true,
	},
	{
		Name:          "fetch_more",
		Description:   "Read the next page using the nextCursor from a prior run_query/fetch_more result.",
		SingleSchema:  json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"cursor":{"type":"string"},"maxRows":{"type":"integer","minimum":1,"maximum":200}},"required":["cursor"]}`),
		MultiSchema:   json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"connection":{"type":"string"},"cursor":{"type":"string"},"maxRows":{"type":"integer","minimum":1,"maximum":200}},"required":["cursor"]}`),
		NeedsApproval: true,
		ReadOnly:      true,
	},
	{
		Name:          "explain_query",
		Description:   "Run the datasource EXPLAIN for one read-only SQL statement; returns raw text and structured plan nodes.",
		SingleSchema:  json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"sql":{"type":"string"}},"required":["sql"]}`),
		MultiSchema:   json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"connection":{"type":"string"},"sql":{"type":"string"}},"required":["sql"]}`),
		NeedsApproval: true,
		ReadOnly:      true,
	},
}

var loadSkillDefinition = ToolDefinition{
	Name:         "load_skill",
	Description:  "Load the full instructions for an available skill by name.",
	SingleSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"name":{"type":"string"}},"required":["name"]}`),
	MultiSchema:  json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"name":{"type":"string"}},"required":["name"]}`),
	ReadOnly:     true,
}

var toolDefinitionsByName = func() map[string]ToolDefinition {
	out := make(map[string]ToolDefinition, len(readOnlyToolDefinitions)+1)
	for _, def := range readOnlyToolDefinitions {
		out[def.Name] = def
	}
	out[loadSkillDefinition.Name] = loadSkillDefinition
	return out
}()

// ToolSpecs 返回统一的只读工具定义；multi 为 true 时每个工具额外接受 connection。
func ToolSpecs(multi bool, skills *SkillSet) []ai.ToolSpec {
	out := make([]ai.ToolSpec, 0, len(readOnlyToolDefinitions)+1)
	for _, def := range readOnlyToolDefinitions {
		schema := def.SingleSchema
		if multi {
			schema = def.MultiSchema
		}
		out = append(out, ai.ToolSpec{Name: def.Name, Description: def.Description, Parameters: schema})
	}
	if skills != nil && skills.ModelCount() > 0 {
		schema := loadSkillDefinition.SingleSchema
		if multi {
			schema = loadSkillDefinition.MultiSchema
		}
		out = append(out, ai.ToolSpec{Name: loadSkillDefinition.Name, Description: loadSkillDefinition.Description, Parameters: schema})
	}
	return out
}

// ToolDefinitionFor 返回工具定义；未知工具返回 false。
func ToolDefinitionFor(name string) (ToolDefinition, bool) {
	def, ok := toolDefinitionsByName[name]
	return def, ok
}

// ToolNeedsApproval 报告工具是否需要在执行前询问用户。
func ToolNeedsApproval(name string) bool {
	def, ok := toolDefinitionsByName[name]
	return ok && def.NeedsApproval
}

// ToolCacheable 报告工具结果是否可在一次调查内缓存。
func ToolCacheable(name string) bool {
	def, ok := toolDefinitionsByName[name]
	return ok && def.Cacheable
}

// ToolDescription 返回工具描述；MCP 与 native agent 共用。
func ToolDescription(name string) string {
	return toolDefinitionsByName[name].Description
}

// ToolReadOnly 报告工具是否只读。
func ToolReadOnly(name string) bool {
	def, ok := toolDefinitionsByName[name]
	return ok && def.ReadOnly
}
