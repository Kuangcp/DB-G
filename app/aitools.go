package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"db-g/ai"
	"db-g/engine"
)

const (
	aiToolTimeout   = 30 * time.Second
	aiToolCellBytes = 4 << 10
	aiToolTextBytes = 16 << 10
)

var aiToolSchemas = map[string]json.RawMessage{
	"list_connections": json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{}}`),
	"list_schemas":     json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{}}`),
	"list_tables":      json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"schema":{"type":"string"},"pattern":{"type":"string"},"limit":{"type":"integer","minimum":1},"offset":{"type":"integer","minimum":0}}}`),
	"search_objects":   json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"schema":{"type":"string"},"query":{"type":"string"},"limit":{"type":"integer","minimum":1},"offset":{"type":"integer","minimum":0}},"required":["query"]}`),
	"describe_table":   json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"schema":{"type":"string"},"table":{"type":"string"}},"required":["table"]}`),
	"table_ddl":        json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"schema":{"type":"string"},"table":{"type":"string"},"kind":{"type":"string","enum":["table","view","materialized-view"]}},"required":["table"]}`),
	"table_stats":      json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"schema":{"type":"string"},"table":{"type":"string"}},"required":["table"]}`),
	"run_query":        json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"sql":{"type":"string"},"maxRows":{"type":"integer","minimum":1,"maximum":200},"offset":{"type":"integer","minimum":0}},"required":["sql"]}`),
	"fetch_more":       json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"cursor":{"type":"string"},"maxRows":{"type":"integer","minimum":1,"maximum":200}},"required":["cursor"]}`),
	"explain_query":    json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"sql":{"type":"string"}},"required":["sql"]}`),
	"load_skill":       json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"name":{"type":"string"}},"required":["name"]}`),
}

// ReadOnlyToolbox 是 AI agent 的只读数据库工具集。Session 由 UI 在发起请求时捕获，
// 工具只执行 SELECT/元数据查询；写操作与 DDL 永远不暴露。
type ReadOnlyToolbox struct {
	Session  engine.Session
	ConnID   string
	ConnName string
	ConnKind string
	// History 写入 AI 工具查询的审计记录；nil 时不落盘。
	History *History
	// Skills 是可按需加载的技能；nil 时不暴露 load_skill。
	Skills *SkillSet
}

// NewReadOnlyToolbox 创建工具集；session 为 nil 时 Specs 返回空，agent 退化为普通聊天。
func NewReadOnlyToolbox(session engine.Session, connID, connName string, history *History) *ReadOnlyToolbox {
	return &ReadOnlyToolbox{Session: session, ConnID: connID, ConnName: connName, History: history}
}

// ReadOnlyToolSpecs 返回固定工具定义；不依赖会话，UI 可提前估算 token。
func ReadOnlyToolSpecs() []ai.ToolSpec {
	return ReadOnlyToolSpecsWithSkills(nil)
}

// ReadOnlyToolSpecsWithSkills 返回与 MCP 对齐的只读工具面；当前连接由 agent 隐式绑定。
func ReadOnlyToolSpecsWithSkills(skills *SkillSet) []ai.ToolSpec {
	specs := []ai.ToolSpec{
		{Name: "list_connections", Description: "List the datasource bound to this agent session.", Parameters: aiToolSchemas["list_connections"]},
		{Name: "list_schemas", Description: "List schemas/databases in the current datasource. Returns an empty list for single-schema sources.", Parameters: aiToolSchemas["list_schemas"]},
		{Name: "list_tables", Description: "List tables and views. Use pattern or search_objects for large schemas; nextOffset pages results.", Parameters: aiToolSchemas["list_tables"]},
		{Name: "search_objects", Description: "Search table/view names and comments by case-insensitive fragment; nextOffset pages results.", Parameters: aiToolSchemas["search_objects"]},
		{Name: "describe_table", Description: "Describe columns, primary key, foreign keys, and indexes of a table or view.", Parameters: aiToolSchemas["describe_table"]},
		{Name: "table_ddl", Description: "Return the CREATE statement for a table or view (truncated to 8 KiB).", Parameters: aiToolSchemas["table_ddl"]},
		{Name: "table_stats", Description: "Return estimated row/column/byte statistics for a table when supported.", Parameters: aiToolSchemas["table_stats"]},
		{Name: "run_query", Description: "Run exactly one read-only SQL statement. offset pages SELECT/WITH/VALUES/TABLE queries.", Parameters: aiToolSchemas["run_query"]},
		{Name: "fetch_more", Description: "Read the next page using the nextCursor from a prior run_query/fetch_more result.", Parameters: aiToolSchemas["fetch_more"]},
		{Name: "explain_query", Description: "Run the datasource EXPLAIN for one read-only SQL statement.", Parameters: aiToolSchemas["explain_query"]},
	}
	if skills != nil && skills.ModelCount() > 0 {
		specs = append(specs, ai.ToolSpec{
			Name: "load_skill", Description: "Load the full instructions for an available skill by name.",
			Parameters: aiToolSchemas["load_skill"],
		})
	}
	return specs
}

// Specs 返回暴露给模型的工具定义；没有会话时为空。
func (t *ReadOnlyToolbox) Specs() []ai.ToolSpec {
	if t == nil || t.Session == nil {
		return nil
	}
	return ReadOnlyToolSpecsWithSkills(t.Skills)
}

// Execute 执行一个工具调用，返回给模型的文本结果。
func (t *ReadOnlyToolbox) Execute(ctx context.Context, call ai.ToolCall) (string, error) {
	if t == nil {
		return "", errors.New("no tool context")
	}
	if call.Name == "load_skill" {
		return t.loadSkill(call.Arguments)
	}
	if t.Session == nil {
		return "", errors.New("no active datasource")
	}
	ctx, cancel := context.WithTimeout(ctx, aiToolTimeout)
	defer cancel()
	switch call.Name {
	case "list_connections":
		return marshalToolOutput(t.ListConnections())
	case "list_schemas":
		out, err := t.ListSchemas(ctx)
		if err != nil {
			return "", err
		}
		return marshalToolOutput(ListSchemasOutput{Schemas: out})
	case "list_tables":
		var args struct {
			Schema  string `json:"schema"`
			Pattern string `json:"pattern"`
			Limit   int    `json:"limit"`
			Offset  int    `json:"offset"`
		}
		if err := decodeToolArgs(call.Arguments, &args); err != nil {
			return "", err
		}
		out, err := t.ListTables(ctx, args.Schema, args.Pattern, args.Limit, args.Offset)
		if err != nil {
			return "", err
		}
		return marshalToolOutput(out)
	case "search_objects":
		var args struct {
			Schema string `json:"schema"`
			Query  string `json:"query"`
			Limit  int    `json:"limit"`
			Offset int    `json:"offset"`
		}
		if err := decodeToolArgs(call.Arguments, &args); err != nil {
			return "", err
		}
		out, err := t.SearchObjects(ctx, args.Schema, args.Query, args.Limit, args.Offset)
		if err != nil {
			return "", err
		}
		return marshalToolOutput(out)
	case "describe_table":
		var args struct {
			Schema string `json:"schema"`
			Table  string `json:"table"`
		}
		if err := decodeToolArgs(call.Arguments, &args); err != nil {
			return "", err
		}
		out, err := t.DescribeTable(ctx, args.Schema, args.Table)
		if err != nil {
			return "", err
		}
		return marshalToolOutput(out)
	case "table_ddl":
		var args struct {
			Schema string `json:"schema"`
			Table  string `json:"table"`
			Kind   string `json:"kind"`
		}
		if err := decodeToolArgs(call.Arguments, &args); err != nil {
			return "", err
		}
		out, err := t.TableDDL(ctx, args.Schema, args.Table, args.Kind)
		if err != nil {
			return "", err
		}
		return marshalToolOutput(out)
	case "table_stats":
		var args struct {
			Schema string `json:"schema"`
			Table  string `json:"table"`
		}
		if err := decodeToolArgs(call.Arguments, &args); err != nil {
			return "", err
		}
		out, err := t.TableStats(ctx, args.Schema, args.Table)
		if err != nil {
			return "", err
		}
		return marshalToolOutput(out)
	case "run_query":
		var args struct {
			SQL     string `json:"sql"`
			MaxRows int    `json:"maxRows"`
			Offset  int    `json:"offset"`
		}
		if err := decodeToolArgs(call.Arguments, &args); err != nil {
			return "", err
		}
		out, err := t.RunQuery(ctx, args.SQL, args.MaxRows, args.Offset)
		if err != nil {
			return "", err
		}
		return marshalToolOutput(out)
	case "fetch_more":
		var args struct {
			Cursor  string `json:"cursor"`
			MaxRows int    `json:"maxRows"`
		}
		if err := decodeToolArgs(call.Arguments, &args); err != nil {
			return "", err
		}
		out, err := t.FetchMore(ctx, args.Cursor, args.MaxRows)
		if err != nil {
			return "", err
		}
		return marshalToolOutput(out)
	case "explain_query":
		var args struct {
			SQL string `json:"sql"`
		}
		if err := decodeToolArgs(call.Arguments, &args); err != nil {
			return "", err
		}
		out, err := t.ExplainQuery(ctx, args.SQL)
		if err != nil {
			return "", err
		}
		return marshalToolOutput(out)
	default:
		return "", fmt.Errorf("unknown tool %q", call.Name)
	}
}

func (t *ReadOnlyToolbox) loadSkill(raw string) (string, error) {
	var args struct {
		Name string `json:"name"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return "", err
	}
	if t.Skills == nil {
		return "", errors.New("no skills are available")
	}
	return t.Skills.Load(args.Name)
}

func (t *ReadOnlyToolbox) addHistory(tool, sqlText string, start time.Time, rows int, err error) {
	if t == nil || t.History == nil || strings.TrimSpace(sqlText) == "" {
		return
	}
	entry := HistoryEntry{
		ConnID: t.ConnID, ConnName: t.ConnName, SQL: sqlText,
		DurMS: time.Since(start).Milliseconds(), OK: err == nil, Rows: rows,
		Source: "ai", Tool: tool,
	}
	if err != nil {
		entry.Err = RedactDSN(err.Error())
	}
	if herr := t.History.Add(entry); herr != nil {
		LogWarn("ai", "tool history write failed", "tool", tool, "err", herr.Error())
	}
}

// ToolInputError 表示模型给出的工具参数不是合法 JSON；agent 会把它回灌一次并允许重试。
type ToolInputError struct {
	Err error
}

func (e *ToolInputError) Error() string {
	if e == nil || e.Err == nil {
		return "invalid tool arguments"
	}
	return "invalid tool arguments: " + e.Err.Error()
}

func (e *ToolInputError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func decodeToolArgs(raw string, dst any) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = "{}"
	}
	if err := json.Unmarshal([]byte(raw), dst); err != nil {
		return &ToolInputError{Err: err}
	}
	return nil
}

func marshalToolOutput(v any) (string, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func aiToolValue(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		return aiToolClip(x)
	case []byte:
		if utf8.Valid(x) {
			return aiToolClip(string(x))
		}
		return map[string]string{"$base64": aiToolClipBytes(x)}
	case time.Time:
		return x.Format(time.RFC3339Nano)
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return fmt.Sprint(x)
		}
		return x
	case float32:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return fmt.Sprint(f)
		}
		return x
	default:
		return x
	}
}

func aiToolClip(s string) string {
	return aiToolClipN(s, aiToolCellBytes)
}

func aiToolClipN(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

func aiToolClipBytes(b []byte) string {
	const rawBytes = 3 << 10
	if len(b) > rawBytes {
		b = b[:rawBytes]
	}
	return fmt.Sprintf("%x…", b)
}

func aiToolText(res *engine.QueryResult) (string, bool) {
	if res == nil {
		return "", false
	}
	var b strings.Builder
	for _, row := range res.Rows {
		for i, v := range row {
			if i > 0 {
				b.WriteByte('\t')
			}
			switch x := aiToolValue(v).(type) {
			case nil:
				b.WriteString("NULL")
			case string:
				b.WriteString(x)
			default:
				data, err := json.Marshal(x)
				if err != nil {
					b.WriteString("<?>")
				} else {
					b.Write(data)
				}
			}
		}
		b.WriteByte('\n')
		if b.Len() > aiToolTextBytes {
			return aiToolClipN(b.String(), aiToolTextBytes), true
		}
	}
	return b.String(), false
}
