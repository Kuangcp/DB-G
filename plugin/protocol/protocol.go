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

// ProtocolVersion 是宿主与插件共同实现的协议版本。
const ProtocolVersion = 1

// 方法名。v1 只覆盖基础 SQL 会话；目录/计划/流式方法按 manifest 能力位逐步启用。
const (
	MethodHello        = "hello"
	MethodPing         = "ping"
	MethodShutdown     = "shutdown"
	MethodCancel       = "cancel"
	MethodSessionOpen  = "session.open"
	MethodSessionClose = "session.close"

	MethodSessionRun     = "session.run"
	MethodSessionExplain = "session.explain"
	MethodServerInfo     = "server.info"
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
	Kind        string `json:"kind"`
	Name        string `json:"name,omitempty"`
	DSN         string `json:"dsn,omitempty"`
	Host        string `json:"host,omitempty"`
	Port        int    `json:"port,omitempty"`
	User        string `json:"user,omitempty"`
	Password    string `json:"password,omitempty"`
	Database    string `json:"database,omitempty"`
	Protocol    string `json:"protocol,omitempty"`
	Params      string `json:"params,omitempty"`
	TLS         bool   `json:"tls,omitempty"`
	TLSCA       string `json:"tlsca,omitempty"`
	TLSInsecure bool   `json:"tlsInsecure,omitempty"`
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
}

// ExplainParams 生成执行计划。
type ExplainParams struct {
	SessionID string `json:"sessionId"`
	SQL       string `json:"sql"`
	Analyze   bool   `json:"analyze,omitempty"`
	Buffers   bool   `json:"buffers,omitempty"`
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
