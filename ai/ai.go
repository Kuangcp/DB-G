package ai

import (
	"context"
	"encoding/json"
)

// Role 是聊天消息角色。
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// Message 是一条聊天消息。
type Message struct {
	Role    Role
	Content string
	// ToolCalls 是 assistant 消息里的工具调用。
	ToolCalls []ToolCall
	// ToolCallID 是 role=tool 消息对应的调用 id。
	ToolCallID string
}

// ToolSpec 是暴露给模型的工具定义。
type ToolSpec struct {
	Name        string
	Description string
	Parameters  json.RawMessage // JSON Schema
}

// ToolCall 是模型请求执行的一次工具调用。
type ToolCall struct {
	ID        string
	Name      string
	Arguments string // 原始 JSON
}

// Request 是一次补全请求。
type Request struct {
	Model       string
	Messages    []Message
	Temperature float32
	MaxTokens   int
	// ReasoningEffort 透传给推理模型的 reasoning_effort（low/medium/high …）；
	// 空串表示使用服务端默认值。
	ReasoningEffort string
	// Tools 是本次请求可用的工具；nil 表示普通文本补全。
	Tools []ToolSpec
	// ToolChoice 是 auto/none/required；空串按 auto 处理。
	ToolChoice string
}

// EventKind 是流式事件类型。
type EventKind int

const (
	EventText EventKind = iota
	EventDone
	EventError
	EventUsage
	EventToolCall
)

// Usage 是模型返回的 token 用量（部分本地服务不返回）。
type Usage struct {
	PromptTokens     int
	CompletionTokens int
	TotalTokens      int
}

// Event 是 Provider 流里的一个事件。
type Event struct {
	Kind  EventKind
	Text  string
	Err   error
	Usage *Usage
	// ToolCall 由 EventToolCall 携带；流式协议在收齐参数后发出。
	ToolCall *ToolCall
}

// Provider 是一个聊天模型服务。实现必须支持取消：ctx 结束后关闭事件流。
type Provider interface {
	Models(ctx context.Context) ([]string, error)
	Stream(ctx context.Context, req Request) (<-chan Event, error)
}

// ConnInfo 是发给模型的连接信息（不含 DSN/密码）。
type ConnInfo struct {
	Kind     string
	Name     string
	Database string
}

// ColumnContext 是一列的可发送元数据。
type ColumnContext struct {
	Name       string
	Type       string
	Nullable   bool
	PrimaryKey bool
}

// TableContext 是一张表的可发送元数据。
type TableContext struct {
	Schema     string
	Name       string
	Comment    string
	Columns    []ColumnContext
	PrimaryKey []string
	// DDL 是可选的相关表建表/视图语句；默认不收集，开启后按预算裁剪。
	DDL string
	// References 是外键指向的表（只用于检索排序，不直接发给模型）。
	References []TableRef
}

// TableRef 是另一张表的引用（schema 可空）；Column/RefColumn 用于提示词标注外键。
type TableRef struct {
	Schema    string
	Name      string
	Column    string
	RefColumn string
}

// ResultColumn 是结果集的一列。
type ResultColumn struct {
	Name string
	Type string
}

// ResultContext 是当前结果集的形状；默认不发数据值，Sample 需用户开启。
type ResultContext struct {
	SQL         string
	Columns     []ResultColumn
	RowCount    int // 当前页已加载的行数
	Truncated   bool
	HasMore     bool
	ExecMillis  int64
	FetchMillis int64
	Sample      [][]string // 可选样本行，已在 UI 侧截断
}

// PlanContext 是当前打开的执行计划；Text 是统一计划树的可读文本。
type PlanContext struct {
	SQL     string
	Analyze bool
	Text    string
}

// HistoryItem 是一条可选的查询历史。
type HistoryItem struct {
	SQL  string
	OK   bool
	Err  string
	Rows int
}

// ErrorItem 是一条可选的执行错误。
type ErrorItem struct {
	SQL string
	Err string
}

// TableSample 是一组可选的样本行；第一期不默认发送。
type TableSample struct {
	Table   string
	Columns []string
	Rows    [][]string
}

// InstructionContext 是一份 AGENTS.md/项目说明。
type InstructionContext struct {
	Path      string
	Text      string
	Truncated bool
}

// SkillContext 是一个可按需加载的技能；正文不直接发送。
type SkillContext struct {
	Name        string
	Description string
	Path        string
}

// ContextSnapshot 是一次请求可用的上下文，由 UI 组装。
type ContextSnapshot struct {
	Connection ConnInfo
	Tables     []TableContext
	// Dialogue 是最近几轮对话（user/assistant），只用于 Chat；不包含本次问题。
	Dialogue []Message
	// DialogueSummary 是更早对话的确定性摘要，放在 system 消息里。
	DialogueSummary string
	// ToolEvidence 是最近几轮工具调用的摘要，供跨轮追问复用；正文可能已过期。
	ToolEvidence string
	ActiveSQL    string
	Selection    string
	Result       *ResultContext
	Plan         *PlanContext
	History      []HistoryItem
	Errors       []ErrorItem
	Samples      []TableSample
	// Instructions 是常驻项目说明（AGENTS.md 等）。
	Instructions []InstructionContext
	// Skills 是可按需加载的技能描述；正文由 load_skill 工具读取。
	Skills []SkillContext
	// Language 是界面语言（BCP 47 标签）；提示词据此要求模型用同语言回答。
	Language string
}

// Summary 是给 UI 显示的上下文摘要。
func (s ContextSnapshot) Summary() (tables, columns, rows int) {
	for _, t := range s.Tables {
		tables++
		columns += len(t.Columns)
	}
	for _, sample := range s.Samples {
		rows += len(sample.Rows)
	}
	return tables, columns, rows
}
