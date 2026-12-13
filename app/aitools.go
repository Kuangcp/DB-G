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
	aiToolTimeout     = 30 * time.Second
	aiToolMaxRows     = 100
	aiToolRowsLimit   = 200
	aiToolCellBytes   = 4 << 10
	aiToolTextBytes   = 16 << 10
	aiToolResultBytes = 8 << 10
	aiToolTableLimit  = 200
)

var aiToolSchemas = map[string]json.RawMessage{
	"list_tables":    json.RawMessage(`{"type":"object","properties":{"schema":{"type":"string"},"pattern":{"type":"string"},"limit":{"type":"integer","minimum":1,"maximum":200}}}`),
	"describe_table": json.RawMessage(`{"type":"object","properties":{"schema":{"type":"string"},"table":{"type":"string"}},"required":["table"]}`),
	"run_query":      json.RawMessage(`{"type":"object","properties":{"sql":{"type":"string"},"maxRows":{"type":"integer","minimum":1,"maximum":200}},"required":["sql"]}`),
	"explain_query":  json.RawMessage(`{"type":"object","properties":{"sql":{"type":"string"}},"required":["sql"]}`),
}

// ReadOnlyToolbox 是 AI agent 的只读数据库工具集。Session 由 UI 在发起请求时捕获，
// 工具只执行 SELECT/元数据查询；写操作与 DDL 永远不暴露。
type ReadOnlyToolbox struct {
	Session  engine.Session
	ConnID   string
	ConnName string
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

// ReadOnlyToolSpecsWithSkills 在只读 DB 工具后追加 load_skill（有可见技能时）。
func ReadOnlyToolSpecsWithSkills(skills *SkillSet) []ai.ToolSpec {
	specs := []ai.ToolSpec{
		{Name: "list_tables", Description: "List tables and views in the current datasource. Use pattern to narrow large schemas.", Parameters: aiToolSchemas["list_tables"]},
		{Name: "describe_table", Description: "Describe columns, primary key, foreign keys, and indexes of a table or view.", Parameters: aiToolSchemas["describe_table"]},
		{Name: "run_query", Description: "Run exactly one read-only SQL statement and return up to 200 rows.", Parameters: aiToolSchemas["run_query"]},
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
	case "list_tables":
		return t.listTables(ctx, call.Arguments)
	case "describe_table":
		return t.describeTable(ctx, call.Arguments)
	case "run_query":
		return t.runQuery(ctx, call.Arguments)
	case "explain_query":
		return t.explainQuery(ctx, call.Arguments)
	default:
		return "", fmt.Errorf("unknown tool %q", call.Name)
	}
}

type aiTableInfo struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Schema string `json:"schema,omitempty"`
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

func (t *ReadOnlyToolbox) listTables(ctx context.Context, raw string) (string, error) {
	var args struct {
		Schema  string `json:"schema"`
		Pattern string `json:"pattern"`
		Limit   int    `json:"limit"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return "", err
	}
	if !t.Session.Caps().Has(engine.CapObjects) {
		return "", errors.New("datasource does not support object listing")
	}
	limit := args.Limit
	if limit <= 0 {
		limit = aiToolTableLimit
	}
	if limit > aiToolTableLimit {
		limit = aiToolTableLimit
	}
	pattern := strings.ToLower(strings.TrimSpace(args.Pattern))
	out := struct {
		Tables    []aiTableInfo `json:"tables"`
		Truncated bool          `json:"truncated"`
	}{}
	for _, kind := range []engine.ObjectKind{engine.ObjectTable, engine.ObjectView} {
		objs, err := engine.ObjectsOf(ctx, t.Session, args.Schema, kind)
		if err != nil {
			return "", err
		}
		for _, o := range objs {
			if pattern != "" && !strings.Contains(strings.ToLower(o.Name), pattern) {
				continue
			}
			if len(out.Tables) >= limit {
				out.Truncated = true
				break
			}
			out.Tables = append(out.Tables, aiTableInfo{Kind: o.Kind.String(), Name: o.Name, Schema: o.Schema})
		}
		if out.Truncated {
			break
		}
	}
	return marshalToolOutput(out)
}

type aiColumnInfo struct {
	Name       string `json:"name"`
	Type       string `json:"type,omitempty"`
	Nullable   bool   `json:"nullable"`
	PrimaryKey bool   `json:"primaryKey"`
}

type aiIndexInfo struct {
	Name    string   `json:"name"`
	Columns []string `json:"columns"`
	Unique  bool     `json:"unique"`
	Primary bool     `json:"primary"`
}

type aiForeignKeyInfo struct {
	Column    string `json:"column"`
	RefSchema string `json:"refSchema,omitempty"`
	RefTable  string `json:"refTable"`
	RefColumn string `json:"refColumn"`
}

func (t *ReadOnlyToolbox) describeTable(ctx context.Context, raw string) (string, error) {
	var args struct {
		Schema string `json:"schema"`
		Table  string `json:"table"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return "", err
	}
	if strings.TrimSpace(args.Table) == "" {
		return "", errors.New("table is required")
	}
	if !t.Session.Caps().Has(engine.CapColumns) {
		return "", errors.New("datasource does not support column listing")
	}
	out := struct {
		Schema      string             `json:"schema,omitempty"`
		Table       string             `json:"table"`
		Columns     []aiColumnInfo     `json:"columns"`
		PrimaryKey  []string           `json:"primaryKey,omitempty"`
		ForeignKeys []aiForeignKeyInfo `json:"foreignKeys,omitempty"`
		Indexes     []aiIndexInfo      `json:"indexes,omitempty"`
	}{Schema: args.Schema, Table: args.Table}
	cols, err := engine.ColumnsOf(ctx, t.Session, args.Schema, args.Table)
	if err != nil {
		return "", err
	}
	for _, c := range cols {
		out.Columns = append(out.Columns, aiColumnInfo{
			Name: c.Name, Type: c.Type, Nullable: c.Nullable, PrimaryKey: c.PrimaryKey,
		})
		if c.PrimaryKey {
			out.PrimaryKey = append(out.PrimaryKey, c.Name)
		}
	}
	if t.Session.Caps().Has(engine.CapForeignKeys) {
		if fks, ferr := engine.ForeignKeysOf(ctx, t.Session, args.Schema, args.Table); ferr == nil {
			for _, fk := range fks {
				out.ForeignKeys = append(out.ForeignKeys, aiForeignKeyInfo{
					Column: fk.Column, RefSchema: fk.RefSchema, RefTable: fk.RefTable, RefColumn: fk.RefColumn,
				})
			}
		}
	}
	if t.Session.Caps().Has(engine.CapIndexes) {
		if idx, ierr := engine.IndexesOf(ctx, t.Session, args.Schema, args.Table); ierr == nil {
			for _, x := range idx {
				out.Indexes = append(out.Indexes, aiIndexInfo{
					Name: x.Name, Columns: x.Columns, Unique: x.Unique, Primary: x.Primary,
				})
			}
		}
	}
	return marshalToolOutput(out)
}

func (t *ReadOnlyToolbox) runQuery(ctx context.Context, raw string) (out string, err error) {
	start := time.Now()
	var sqlText string
	var rows int
	defer func() { t.addHistory("run_query", sqlText, start, rows, err) }()

	var args struct {
		SQL     string `json:"sql"`
		MaxRows int    `json:"maxRows"`
	}
	if err = decodeToolArgs(raw, &args); err != nil {
		return "", err
	}
	sqlText = strings.TrimSpace(args.SQL)
	stmts := SplitStatements(sqlText)
	if len(stmts) != 1 {
		return "", errors.New("run_query accepts exactly one statement")
	}
	sqlText = strings.TrimSpace(sqlText[stmts[0].Start:stmts[0].End])
	if issue := ReadOnlyIssue(sqlText); issue != "" {
		return "", errors.New(issue)
	}
	maxRows := args.MaxRows
	if maxRows <= 0 {
		maxRows = aiToolMaxRows
	}
	if maxRows > aiToolRowsLimit {
		maxRows = aiToolRowsLimit
	}
	res, err := t.Session.RunStatement(ctx, sqlText)
	if err != nil {
		return "", err
	}
	if res == nil || !res.IsQuery {
		return "", errors.New("statement did not produce a query result")
	}
	result := struct {
		Columns   []string `json:"columns"`
		Rows      [][]any  `json:"rows"`
		RowCount  int      `json:"rowCount"`
		Truncated bool     `json:"truncated"`
	}{Columns: res.Columns}
	for i, row := range res.Rows {
		if i >= maxRows {
			result.Truncated = true
			break
		}
		vals := make([]any, len(row))
		for j, v := range row {
			vals[j] = aiToolValue(v)
		}
		result.Rows = append(result.Rows, vals)
	}
	result.RowCount = len(result.Rows)
	if res.Truncated || res.HasMore {
		result.Truncated = true
	}
	for {
		data, merr := json.Marshal(result)
		if merr != nil {
			return "", merr
		}
		if len(data) <= aiToolResultBytes || len(result.Rows) <= 1 {
			rows = len(result.Rows)
			return string(data), nil
		}
		result.Rows = result.Rows[:len(result.Rows)-1]
		result.RowCount = len(result.Rows)
		result.Truncated = true
	}
}

func (t *ReadOnlyToolbox) explainQuery(ctx context.Context, raw string) (out string, err error) {
	start := time.Now()
	var sqlText string
	defer func() { t.addHistory("explain_query", sqlText, start, 0, err) }()

	var args struct {
		SQL string `json:"sql"`
	}
	if err = decodeToolArgs(raw, &args); err != nil {
		return "", err
	}
	sqlText = strings.TrimSpace(args.SQL)
	stmts := SplitStatements(sqlText)
	if len(stmts) != 1 {
		return "", errors.New("explain_query accepts exactly one statement")
	}
	sqlText = strings.TrimSpace(sqlText[stmts[0].Start:stmts[0].End])
	if issue := ReadOnlyIssue(sqlText); issue != "" {
		return "", errors.New(issue)
	}
	if !t.Session.Caps().Has(engine.CapExplain) {
		return "", errors.New("datasource does not support EXPLAIN")
	}
	explainer, ok := t.Session.(engine.PlanExplainer)
	if !ok {
		return "", errors.New("datasource does not support EXPLAIN")
	}
	res, err := explainer.Explain(ctx, sqlText, engine.ExplainOptions{})
	if err != nil {
		return "", err
	}
	text, truncated := aiToolText(res)
	result := struct {
		Text      string `json:"text"`
		Truncated bool   `json:"truncated"`
	}{Text: text, Truncated: truncated}
	return marshalToolOutput(result)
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
