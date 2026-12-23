// Package protocol 定义 db-g 与 sidecar 插件之间的 stdio JSONL 协议。
//
// 插件进程只依赖本包与标准库；宿主把 engine.Profile/QueryResult 转成这里的
// wire 类型。协议版本变化必须显式递增 ProtocolVersion，宿主拒绝不兼容版本。
package protocol

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"time"
)

// Version 是 JSON-RPC 版本字段。
const Version = "2.0"

// ProtocolVersion 是当前宿主与插件 SDK 实现的协议版本。
const ProtocolVersion = 2

// 方法名。v1 只覆盖基础 SQL 会话；目录/计划/流式方法按 manifest 能力位逐步启用。
const (
	MethodHello        = "hello"
	MethodPing         = "ping"
	MethodShutdown     = "shutdown"
	MethodCancel       = "cancel"
	MethodSessionOpen  = "session.open"
	MethodSessionClose = "session.close"

	MethodSessionRun     = "session.run"
	MethodSessionStream  = "session.stream"
	MethodSessionExplain = "session.explain"
	MethodServerInfo     = "server.info"

	MethodStreamChunk = "stream.chunk"
	MethodStreamAck   = "stream.ack"

	MethodSchemaList      = "schema.list"
	MethodSchemaUse       = "schema.use"
	MethodSchemaActive    = "schema.active"
	MethodObjectsCounts   = "objects.counts"
	MethodObjectsPage     = "objects.page"
	MethodColumnsList     = "columns.list"
	MethodIndexesList     = "indexes.list"
	MethodDDLGet          = "ddl.get"
	MethodStatsGet        = "stats.get"
	MethodForeignKeysList = "foreignkeys.list"
	MethodSequenceValues  = "sequence.values"

	MethodResourcesRoots    = "resources.roots"
	MethodResourcesChildren = "resources.children"
	MethodResourcesDetail   = "resources.detail"
	MethodResourcesAction   = "resources.action"
	MethodResourcesExport   = "resources.export"
	MethodRecordsPage       = "records.page"
	MethodRecordsDetail     = "records.detail"
	MethodHealthGet         = "health.get"

	MethodTxBegin    = "tx.begin"
	MethodTxExec     = "tx.exec"
	MethodTxCommit   = "tx.commit"
	MethodTxRollback = "tx.rollback"

	// MethodToolRun 执行一次无状态的插件工具动作；工具没有会话。
	MethodToolRun = "tool.run"
)

// Request 是宿主发往插件的 JSON-RPC 请求。
type Request struct {
	Version string          `json:"jsonrpc"`
	ID      int64           `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// Notification 是无需响应的通知（cancel/shutdown）。
type Notification struct {
	Version string          `json:"jsonrpc"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// Response 是插件返回的 JSON-RPC 响应。
type Response struct {
	Version string          `json:"jsonrpc"`
	ID      int64           `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// Message 是宿主解码任意一行时使用的宽松形态：请求、响应、通知共用。
type Message struct {
	Version string          `json:"jsonrpc"`
	ID      *int64          `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// RPCError 是协议错误。Code 优先复用 engine.ErrorCode 的字符串值。
type RPCError struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable,omitempty"`
}

func (e *RPCError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message == "" {
		return e.Code
	}
	return e.Code + ": " + e.Message
}

// NewRequest 构造请求；params 为 nil 时不带 params。
func NewRequest(id int64, method string, params any) (Request, error) {
	raw, err := marshalParams(params)
	if err != nil {
		return Request{}, err
	}
	return Request{Version: Version, ID: id, Method: method, Params: raw}, nil
}

// NewNotification 构造通知。
func NewNotification(method string, params any) (Notification, error) {
	raw, err := marshalParams(params)
	if err != nil {
		return Notification{}, err
	}
	return Notification{Version: Version, Method: method, Params: raw}, nil
}

func marshalParams(params any) (json.RawMessage, error) {
	if params == nil {
		return nil, nil
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	return raw, nil
}

// HelloParams 是握手请求。
type HelloParams struct {
	Protocol    int    `json:"protocol"`
	CoreVersion string `json:"coreVersion"`
	OS          string `json:"os"`
	Arch        string `json:"arch"`
}

// HelloResult 是握手响应。
type HelloResult struct {
	PluginID      string   `json:"pluginId"`
	PluginVersion string   `json:"pluginVersion"`
	Protocol      int      `json:"protocol"`
	Kinds         []string `json:"kinds,omitempty"`
}

// Profile 是 engine.Profile 的 wire 形态；字段变化必须保持向后兼容。
type Profile struct {
	Kind        string            `json:"kind"`
	Name        string            `json:"name,omitempty"`
	DSN         string            `json:"dsn,omitempty"`
	Host        string            `json:"host,omitempty"`
	Port        int               `json:"port,omitempty"`
	User        string            `json:"user,omitempty"`
	Password    string            `json:"password,omitempty"`
	Database    string            `json:"database,omitempty"`
	Protocol    string            `json:"protocol,omitempty"`
	Params      string            `json:"params,omitempty"`
	TLS         bool              `json:"tls,omitempty"`
	TLSCA       string            `json:"tlsca,omitempty"`
	TLSInsecure bool              `json:"tlsInsecure,omitempty"`
	Options     map[string]string `json:"options,omitempty"`
}

// OpenParams 打开一个插件内会话。
type OpenParams struct {
	SessionID string  `json:"sessionId"`
	Profile   Profile `json:"profile"`
}

// SessionParams 是只带会话 id 的通用请求。
type SessionParams struct {
	SessionID string `json:"sessionId"`
}

// RunParams 执行一条语句。分页与预算由宿主 context 解析后下发。
type RunParams struct {
	SessionID   string `json:"sessionId"`
	SQL         string `json:"sql"`
	PageSize    int    `json:"pageSize,omitempty"`
	BudgetBytes int    `json:"budgetBytes,omitempty"`
	TimeoutMS   int64  `json:"timeoutMs,omitempty"`
}

// ExplainParams 生成执行计划。
type ExplainParams struct {
	SessionID string `json:"sessionId"`
	SQL       string `json:"sql"`
	Analyze   bool   `json:"analyze,omitempty"`
	Buffers   bool   `json:"buffers,omitempty"`
	TimeoutMS int64  `json:"timeoutMs,omitempty"`
}

// CancelParams 取消某个请求。
type CancelParams struct {
	ID int64 `json:"id"`
}

// QueryResult 是 engine.QueryResult 的 wire 形态。
type QueryResult struct {
	Columns         []string  `json:"columns,omitempty"`
	ColumnTypes     []string  `json:"columnTypes,omitempty"`
	Rows            [][]Value `json:"rows,omitempty"`
	Truncated       bool      `json:"truncated,omitempty"`
	IsQuery         bool      `json:"isQuery,omitempty"`
	Affected        int64     `json:"affected,omitempty"`
	ExecDurationMS  int64     `json:"execMs,omitempty"`
	FetchDurationMS int64     `json:"fetchMs,omitempty"`
	HasMore         bool      `json:"hasMore,omitempty"`
}

// ServerInfoResult 是底栏展示的数据源信息。
type ServerInfoResult struct {
	Database string `json:"database,omitempty"`
	Version  string `json:"version,omitempty"`
}

// SchemaParams 是 schema 相关请求的通用参数。
type SchemaParams struct {
	SessionID string `json:"sessionId"`
	Schema    string `json:"schema,omitempty"`
}

// SchemaListResult 返回可切换的 schema/库列表与当前值。
type SchemaListResult struct {
	Schemas []string `json:"schemas"`
	Active  string   `json:"active,omitempty"`
}

// ActiveSchemaResult 返回当前 schema。
type ActiveSchemaResult struct {
	Schema string `json:"schema,omitempty"`
}

// Object 是对象树条目的 wire 形态；Kind 用 engine.ObjectKind.String()。
type Object struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Schema    string `json:"schema,omitempty"`
	Owner     string `json:"owner,omitempty"`
	Signature string `json:"signature,omitempty"`
	Comment   string `json:"comment,omitempty"`
}

// ObjectsPageParams 分页枚举某类对象。
type ObjectsPageParams struct {
	SessionID string `json:"sessionId"`
	Schema    string `json:"schema,omitempty"`
	Kind      string `json:"kind"`
	Offset    int    `json:"offset,omitempty"`
	Limit     int    `json:"limit,omitempty"`
}

// ObjectsResult 返回对象列表。
type ObjectsResult struct {
	Objects []Object `json:"objects"`
}

// ObjectCountsResult 返回各对象类型数量。
type ObjectCountsResult struct {
	Counts map[string]int `json:"counts"`
}

// Column 是列元数据的 wire 形态。
type Column struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	Nullable   bool   `json:"nullable,omitempty"`
	PrimaryKey bool   `json:"primaryKey,omitempty"`
	Generated  bool   `json:"generated,omitempty"`
	Comment    string `json:"comment,omitempty"`
}

// ColumnsResult 返回表的列。
type ColumnsResult struct {
	Columns []Column `json:"columns"`
}

// Index 是索引元数据的 wire 形态。
type Index struct {
	Name      string   `json:"name"`
	Columns   []string `json:"columns,omitempty"`
	Unique    bool     `json:"unique,omitempty"`
	Primary   bool     `json:"primary,omitempty"`
	Type      string   `json:"type,omitempty"`
	Predicate string   `json:"predicate,omitempty"`
}

// IndexesResult 返回表的索引。
type IndexesResult struct {
	Indexes []Index `json:"indexes"`
}

// ObjectsParams 是 schema + 表名的通用参数。
type ObjectsParams struct {
	SessionID string `json:"sessionId"`
	Schema    string `json:"schema,omitempty"`
	Table     string `json:"table"`
	Kind      string `json:"kind,omitempty"`
}

// DDLParams 取对象 DDL。
type DDLParams struct {
	SessionID string `json:"sessionId"`
	Schema    string `json:"schema,omitempty"`
	Object    Object `json:"object"`
}

// DDLResult 返回 DDL 文本。
type DDLResult struct {
	SQL string `json:"sql"`
}

// ObjectStat 是数据源特有统计项。
type ObjectStat struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// ObjectStatsResult 是统计结果；指针字段区分“未知”和 0。
type ObjectStatsResult struct {
	Rows         *int64       `json:"rows,omitempty"`
	Columns      *int64       `json:"columns,omitempty"`
	DataBytes    *int64       `json:"dataBytes,omitempty"`
	IndexBytes   *int64       `json:"indexBytes,omitempty"`
	Extra        []ObjectStat `json:"extra,omitempty"`
	SQL          []string     `json:"sql,omitempty"`
	ExactRowsSQL string       `json:"exactRowsSQL,omitempty"`
}

// ForeignKey 是外键的 wire 形态。
type ForeignKey struct {
	Column    string `json:"column"`
	RefSchema string `json:"refSchema,omitempty"`
	RefTable  string `json:"refTable"`
	RefColumn string `json:"refColumn,omitempty"`
}

// ForeignKeysResult 返回表的外键。
type ForeignKeysResult struct {
	Keys []ForeignKey `json:"keys"`
}

// SequenceValue 是导出后需要推进的序列。
type SequenceValue struct {
	Name       string `json:"name"`
	Schema     string `json:"schema,omitempty"`
	Last       int64  `json:"last"`
	Increment  int64  `json:"increment,omitempty"`
	Called     bool   `json:"called,omitempty"`
	RestoreSQL string `json:"restoreSql,omitempty"`
}

// SequenceValuesResult 返回 schema 下已有值的序列。
type SequenceValuesResult struct {
	Values []SequenceValue `json:"values"`
}

// TxBeginResult 返回事务 id。
type TxBeginResult struct {
	TxID string `json:"txId"`
}

// TxParams 定位一个插件侧事务。
type TxParams struct {
	SessionID string `json:"sessionId"`
	TxID      string `json:"txId"`
}

// TxExecParams 在事务中执行一条写语句。
type TxExecParams struct {
	SessionID string  `json:"sessionId"`
	TxID      string  `json:"txId"`
	SQL       string  `json:"sql"`
	Args      []Value `json:"args,omitempty"`
	TimeoutMS int64   `json:"timeoutMs,omitempty"`
}

// TxExecResult 返回事务内语句的影响行数。
type TxExecResult struct {
	Affected int64 `json:"affected"`
}

// StreamParams 开始流式读取一条查询。
type StreamParams struct {
	SessionID  string `json:"sessionId"`
	SQL        string `json:"sql"`
	ChunkRows  int    `json:"chunkRows,omitempty"`
	ChunkBytes int    `json:"chunkBytes,omitempty"`
	TimeoutMS  int64  `json:"timeoutMs,omitempty"`
}

// StreamChunk 是流式查询的一批行；Columns 只在首批携带。
type StreamChunk struct {
	RequestID int64     `json:"requestId"`
	Columns   []string  `json:"columns,omitempty"`
	Rows      [][]Value `json:"rows"`
	Bytes     int64     `json:"bytes,omitempty"`
}

// StreamAck 是宿主对一批数据的确认（v1 插件可以忽略）。
type StreamAck struct {
	RequestID int64 `json:"requestId"`
}

// StreamResult 是流式查询的最终结果。
type StreamResult struct {
	Rows int64 `json:"rows"`
}

// Value 是带标签的 JSON 值，解决 int64/time/bytes/嵌套类型的无损传输。
type Value struct {
	T string           `json:"t"`
	V string           `json:"v,omitempty"`
	B bool             `json:"b,omitempty"`
	A []Value          `json:"a,omitempty"`
	M map[string]Value `json:"m,omitempty"`
}

// 值类型标签。
const (
	TypeNull   = "null"
	TypeString = "str"
	TypeInt    = "int"
	TypeFloat  = "float"
	TypeBool   = "bool"
	TypeBytes  = "bytes"
	TypeTime   = "time"
	TypeArray  = "arr"
	TypeMap    = "map"
)

// EncodeValue 把数据库驱动返回的任意值转成 wire 值。
func EncodeValue(v any) Value {
	switch t := v.(type) {
	case nil:
		return Value{T: TypeNull}
	case string:
		return Value{T: TypeString, V: t}
	case []byte:
		return Value{T: TypeBytes, V: base64.StdEncoding.EncodeToString(t)}
	case time.Time:
		return Value{T: TypeTime, V: t.Format(time.RFC3339Nano)}
	case bool:
		return Value{T: TypeBool, B: t}
	case int:
		return Value{T: TypeInt, V: strconv.FormatInt(int64(t), 10)}
	case int8:
		return Value{T: TypeInt, V: strconv.FormatInt(int64(t), 10)}
	case int16:
		return Value{T: TypeInt, V: strconv.FormatInt(int64(t), 10)}
	case int32:
		return Value{T: TypeInt, V: strconv.FormatInt(int64(t), 10)}
	case int64:
		return Value{T: TypeInt, V: strconv.FormatInt(t, 10)}
	case uint:
		return Value{T: TypeInt, V: strconv.FormatUint(uint64(t), 10)}
	case uint8:
		return Value{T: TypeInt, V: strconv.FormatUint(uint64(t), 10)}
	case uint16:
		return Value{T: TypeInt, V: strconv.FormatUint(uint64(t), 10)}
	case uint32:
		return Value{T: TypeInt, V: strconv.FormatUint(uint64(t), 10)}
	case uint64:
		return Value{T: TypeInt, V: strconv.FormatUint(t, 10)}
	case float32:
		return Value{T: TypeFloat, V: strconv.FormatFloat(float64(t), 'g', -1, 32)}
	case float64:
		return Value{T: TypeFloat, V: strconv.FormatFloat(t, 'g', -1, 64)}
	case []any:
		out := make([]Value, len(t))
		for i, item := range t {
			out[i] = EncodeValue(item)
		}
		return Value{T: TypeArray, A: out}
	case map[string]any:
		out := make(map[string]Value, len(t))
		for k, item := range t {
			out[k] = EncodeValue(item)
		}
		return Value{T: TypeMap, M: out}
	default:
		// 不丢数据：未知类型保留可读文本，驱动升级后可在插件侧补编码。
		return Value{T: TypeString, V: fmt.Sprint(v)}
	}
}

// EncodeRow 编码一行。
func EncodeRow(row []any) []Value {
	out := make([]Value, len(row))
	for i, v := range row {
		out[i] = EncodeValue(v)
	}
	return out
}

// DecodeValue 把 wire 值还原成 Go 值。
func DecodeValue(v Value) (any, error) {
	switch v.T {
	case "", TypeNull:
		return nil, nil
	case TypeString:
		return v.V, nil
	case TypeInt:
		n, err := strconv.ParseInt(v.V, 10, 64)
		if err == nil {
			return n, nil
		}
		u, uerr := strconv.ParseUint(v.V, 10, 64)
		if uerr != nil {
			return nil, fmt.Errorf("protocol: invalid int %q", v.V)
		}
		return u, nil
	case TypeFloat:
		f, err := strconv.ParseFloat(v.V, 64)
		if err != nil {
			return nil, fmt.Errorf("protocol: invalid float %q", v.V)
		}
		return f, nil
	case TypeBool:
		return v.B, nil
	case TypeBytes:
		b, err := base64.StdEncoding.DecodeString(v.V)
		if err != nil {
			return nil, fmt.Errorf("protocol: invalid bytes: %w", err)
		}
		return b, nil
	case TypeTime:
		t, err := time.Parse(time.RFC3339Nano, v.V)
		if err != nil {
			return nil, fmt.Errorf("protocol: invalid time %q", v.V)
		}
		return t, nil
	case TypeArray:
		out := make([]any, len(v.A))
		for i, item := range v.A {
			got, err := DecodeValue(item)
			if err != nil {
				return nil, err
			}
			out[i] = got
		}
		return out, nil
	case TypeMap:
		out := make(map[string]any, len(v.M))
		for k, item := range v.M {
			got, err := DecodeValue(item)
			if err != nil {
				return nil, err
			}
			out[k] = got
		}
		return out, nil
	default:
		return nil, fmt.Errorf("protocol: unknown value type %q", v.T)
	}
}

// DecodeRow 解码一行。
func DecodeRow(values []Value) ([]any, error) {
	out := make([]any, len(values))
	for i, v := range values {
		got, err := DecodeValue(v)
		if err != nil {
			return nil, err
		}
		out[i] = got
	}
	return out, nil
}

// 资源与记录协议（v2）。

// ResourceAction 是资源节点上的右键操作。
type ResourceAction struct {
	ID          string            `json:"id"`
	Label       string            `json:"label"`
	Labels      map[string]string `json:"labels,omitempty"`
	Destructive bool              `json:"destructive,omitempty"`
}

// Resource 是资源树节点的 wire 形态。
type Resource struct {
	ID          string           `json:"id"`
	Parent      string           `json:"parent,omitempty"`
	Kind        string           `json:"kind"`
	Name        string           `json:"name"`
	Label       string           `json:"label,omitempty"`
	HasChildren bool             `json:"hasChildren,omitempty"`
	Badge       string           `json:"badge,omitempty"`
	Actions     []ResourceAction `json:"actions,omitempty"`
}

// ResourcePage 是一页资源节点。
type ResourcePage struct {
	Resources []Resource `json:"resources,omitempty"`
	Cursor    string     `json:"cursor,omitempty"`
	Done      bool       `json:"done,omitempty"`
}

// Property 是资源/记录的只读属性。
type Property struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Value string `json:"value"`
}

// ResourceDetail 是资源详情。
type ResourceDetail struct {
	Properties []Property `json:"properties,omitempty"`
}

// ResourceActionResult 是资源右键操作结果。
type ResourceActionResult struct {
	Title      string     `json:"title,omitempty"`
	Properties []Property `json:"properties,omitempty"`
	Body       []byte     `json:"body,omitempty"`
	Truncated  bool       `json:"truncated,omitempty"`
	Refresh    bool       `json:"refresh,omitempty"`
}

// RecordPage 是一页记录；Rows 使用 tagged Value 编码。
type RecordPage struct {
	Columns []string  `json:"columns,omitempty"`
	Rows    [][]Value `json:"rows,omitempty"`
	IDs     []string  `json:"ids,omitempty"`
	Cursor  string    `json:"cursor,omitempty"`
	Done    bool      `json:"done,omitempty"`
	Total   int64     `json:"total,omitempty"`
}

// RecordDetail 是单条记录的完整内容；Body 是原始 JSON/文本字节。
type RecordDetail struct {
	Columns   []string `json:"columns,omitempty"`
	Row       []Value  `json:"row,omitempty"`
	Body      []byte   `json:"body,omitempty"`
	Truncated bool     `json:"truncated,omitempty"`
}

// ToolRunParams 是一次工具动作的输入：UI 值控件快照 + 动作 id。
type ToolRunParams struct {
	ToolID    string         `json:"toolId"`
	ActionID  string         `json:"actionId"`
	Values    map[string]any `json:"values,omitempty"`
	TimeoutMS int64          `json:"timeoutMs,omitempty"`
}

// ToolRunResult 是工具动作要回写到 UI 的值控件。
type ToolRunResult struct {
	Values map[string]any `json:"values,omitempty"`
}

// Health 是连接健康检查结果。
type Health struct {
	Status   string     `json:"status"`
	Version  string     `json:"version,omitempty"`
	Message  string     `json:"message,omitempty"`
	Duration int64      `json:"durationMs,omitempty"`
	Extras   []Property `json:"extras,omitempty"`
}

// ResourcesRootsParams 取资源根节点。
type ResourcesRootsParams struct {
	SessionID string `json:"sessionId"`
	TimeoutMS int64  `json:"timeoutMs,omitempty"`
}

// ResourcesRootsResult 返回资源根节点。
type ResourcesRootsResult struct {
	Resources []Resource `json:"resources,omitempty"`
}

// ResourcesChildrenParams 取子资源。
type ResourcesChildrenParams struct {
	SessionID string `json:"sessionId"`
	ID        string `json:"id,omitempty"`
	Cursor    string `json:"cursor,omitempty"`
	Filter    string `json:"filter,omitempty"`
	Limit     int    `json:"limit,omitempty"`
	TimeoutMS int64  `json:"timeoutMs,omitempty"`
}

// ResourceDetailParams 取资源详情。
type ResourceDetailParams struct {
	SessionID string `json:"sessionId"`
	ID        string `json:"id"`
	TimeoutMS int64  `json:"timeoutMs,omitempty"`
}

// ResourceActionParams 执行资源右键操作。
type ResourceActionParams struct {
	SessionID string `json:"sessionId"`
	ID        string `json:"id"`
	Action    string `json:"action"`
	TimeoutMS int64  `json:"timeoutMs,omitempty"`
}

// ResourceExportParams 取资源导出的一页。
type ResourceExportParams struct {
	SessionID  string `json:"sessionId"`
	ResourceID string `json:"resourceId,omitempty"`
	Cursor     string `json:"cursor,omitempty"`
	Format     string `json:"format,omitempty"`
	TimeoutMS  int64  `json:"timeoutMs,omitempty"`
}

// ResourceExportResult 是资源导出的一页原始输出字节。
type ResourceExportResult struct {
	Data    []byte `json:"data,omitempty"`
	Next    string `json:"next,omitempty"`
	Done    bool   `json:"done,omitempty"`
	Entries int    `json:"entries,omitempty"`
}

// RecordsPageParams 取资源下的一页记录。
type RecordsPageParams struct {
	SessionID  string `json:"sessionId"`
	ResourceID string `json:"resourceId"`
	Cursor     string `json:"cursor,omitempty"`
	Limit      int    `json:"limit,omitempty"`
	TimeoutMS  int64  `json:"timeoutMs,omitempty"`
}

// RecordsDetailParams 取单条记录详情。
type RecordsDetailParams struct {
	SessionID  string `json:"sessionId"`
	ResourceID string `json:"resourceId"`
	RecordID   string `json:"recordId"`
	TimeoutMS  int64  `json:"timeoutMs,omitempty"`
}

// HealthParams 取连接健康状态。
type HealthParams struct {
	SessionID string `json:"sessionId"`
	TimeoutMS int64  `json:"timeoutMs,omitempty"`
}

// 资源/记录相关的稳定错误码。
const (
	CodeResourceNotFound = "resource_not_found"
	CodeRecordNotFound   = "record_not_found"
	CodeStaleCursor      = "stale_cursor"
	CodeUnsupported      = "unsupported"
	CodeRecordTooLarge   = "record_too_large"
)
