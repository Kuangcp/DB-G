package engine

import (
	"context"
	"fmt"
	"sync"
)

// Profile 描述一个数据源连接的静态配置。
type Profile struct {
	Kind     string // 数据源 kind：sqlite/rqlite/mysql/mariadb/tidb/postgres/timescaledb/neon/supabase/clickhouse/redis
	Name     string // 展示名
	DSN      string // sqlite：文件路径或 ":memory:"
	Host     string // mysql：主机
	Port     int    // mysql：端口
	User     string // mysql：用户
	Password string // mysql：密码
	Database string // mysql：数据库（可空）
	Protocol string // clickhouse：连接协议，"native"（默认）/ "http" / "https"
	Params   string // 额外连接参数，key=value，见 Params
	// TLS 是所有网络数据源共用的传输层加密开关；SQLite 本地文件忽略。
	// ClickHouse 的 https 协议隐含 TLS。
	TLS         bool
	TLSCA       string // CA 证书文件路径（PEM）；空 = 系统根证书
	TLSInsecure bool   // 跳过证书链与主机名校验（仅自签调试用）
	// ReadOnly 要求驱动在打开会话时施加只读限制（MCP/只读连接用）。
	// 它不属于 ConnProfile，也不会写回连接档案。
	ReadOnly bool
	// Options 是插件声明的连接字段合并值；秘密字段由宿主解密后一并放入。
	Options map[string]string
}

// Session 是协议无关的数据源会话契约；实现由 driver 包提供。
//
// 并发契约：同一 Session 上的 RunStatement 由驱动内部串行化；调用方可以并发提交，
// 但会排队。取消只通过传给 RunStatement 的 context 完成，驱动不得依赖会话级取消槽。
// Close 时若仍有语句在跑，驱动应尽量让 Close 返回而不是永久阻塞。
type Session interface {
	Open(ctx context.Context) error
	Close() error
	RunStatement(ctx context.Context, sql string) (*QueryResult, error)
	Caps() Capabilities
}

// ServerInfo 是已连接数据源的运行时信息（结果区底栏展示用）。
type ServerInfo struct {
	Database string // 当前数据库/文件
	Version  string // 数据源版本
}

// ServerInfoer 是可选能力接口：返回当前数据库名与服务器版本。
// 打开连接后 UI 异步查询一次，失败只把版本留空，不影响会话。
type ServerInfoer interface {
	ServerInfo(ctx context.Context) (ServerInfo, error)
}

// Column 是一个表的列元数据（列目录用）。
type Column struct {
	Name       string
	Type       string
	Nullable   bool
	PrimaryKey bool
	Generated  bool   // 生成列/物化列：整库导出时不能写入
	Comment    string // 数据库里的列备注；没有则为空
}

// SchemaColumnLister 是可选能力接口：按 schema/库 + 表名列出列。
// 多 schema 数据源必须实现它，否则未选默认库时无法取列（MySQL 的 "未选择数据库"）。
type SchemaColumnLister interface {
	ColumnsIn(ctx context.Context, schema, table string) ([]Column, error)
}

// Index 是一个索引的元数据（表视图结构页用）。
type Index struct {
	Name      string
	Columns   []string // 按索引定义顺序；含前缀长度/排序方向
	Unique    bool
	Primary   bool
	Type      string // btree/hash/gin/…；没有类型概念时为空
	Predicate string // 部分索引的 WHERE 条件；没有则为空
}

// SchemaIndexLister 是可选能力接口：按 schema/库 + 表名列出索引。
type SchemaIndexLister interface {
	IndexesIn(ctx context.Context, schema, table string) ([]Index, error)
}

// ForeignKey 是一个列的外键指向（供 AI 检索时做一跳扩展）。
type ForeignKey struct {
	Column    string
	RefSchema string
	RefTable  string
	RefColumn string
}

// ForeignKeyer 是可选能力接口：列出一个表的外键。
// 只在 AI 组装上下文时按需调用，不进入普通补全/对象树的热路径。
type ForeignKeyer interface {
	ForeignKeys(ctx context.Context, schema, table string) ([]ForeignKey, error)
}

// SchemaSwitcher 是可选能力接口：切换会话的当前 schema/库。
// MySQL 用 USE <库>，PostgreSQL 用 SET search_path，ClickHouse 用 USE <库>。
type SchemaSwitcher interface {
	UseSchema(ctx context.Context, schema string) error
	ActiveSchema(ctx context.Context) (string, error)
}

// Tx 是一次显式事务：Exec 返回影响行数，Commit/Rollback 结束事务。
type Tx interface {
	Exec(ctx context.Context, query string, args ...any) (int64, error)
	Commit() error
	Rollback() error
}

// Transactional 是可选能力接口：会话能否开显式事务（写操作提交用）。
type Transactional interface {
	Begin(ctx context.Context) (Tx, error)
}

// SequenceValue 是导出后需要推进的序列当前值。
type SequenceValue struct {
	Schema    string
	Name      string
	Last      int64
	Increment int64 // 序列步长；0 按 1 处理
	Called    bool
	// RestoreSQL 是驱动提供的方言推进语句；为空时 app 使用 PostgreSQL setval。
	RestoreSQL string
}

// SequenceValuer 是可选能力接口：整库导出数据后把序列推进到当前值，
// 避免重放后自增主键从初始值开始。
type SequenceValuer interface {
	SequenceValues(ctx context.Context, schema string) ([]SequenceValue, error)
}

// SequenceRestorer 是可选能力接口：把 SequenceValue 转成方言专用的推进 SQL。
// 不实现时 app.DumpDB 沿用 PostgreSQL 的 setval。
type SequenceRestorer interface {
	RestoreSequenceSQL(v SequenceValue) string
}

// SchemaObjectDDLer 是可选能力接口：按对象所在 schema/库取 DDL。
// 多 schema 数据源用它，避免把其他库的对象拿到当前库去查。
// 传 DBObject 而不是裸名字：PG 的触发器按表重名、例程支持重载，都需要 owner/signature 定位。
type SchemaObjectDDLer interface {
	ObjectDDLIn(ctx context.Context, schema string, obj DBObject) (string, error)
}

// ExplainOptions 控制执行计划的生成方式。
type ExplainOptions struct {
	Analyze bool // 真实执行查询并收集实际耗时/行数（只允许 SELECT）
	Buffers bool // PostgreSQL：ANALYZE 时附带 buffer 统计
}

// PlanExplainer 是可选能力接口：返回数据源原生的 EXPLAIN 结果。
// 结果由 ai/plan 按 kind 解析成统一计划树；解析失败时 UI 回退显示原始结果。
type PlanExplainer interface {
	Explain(ctx context.Context, sql string, opts ExplainOptions) (*QueryResult, error)
}

// RowStreamer 是可选能力接口：把查询结果逐行流式交给调用方（全量导出用）。
// onColumns 在开始前给出列名；onRow 每行调用一次，返回错误即中止。
type RowStreamer interface {
	Stream(ctx context.Context, query string, onColumns func([]string) error, onRow func([]any) error) error
}

// Factory 创建未打开的会话。
type Factory func(p Profile) (Session, error)

type registration struct {
	meta     DriverMeta
	factory  Factory
	external bool // 由插件宿主在运行时注册，卸载时可以移除
}

var (
	regMu    sync.RWMutex
	registry = map[string]registration{}
)

func registerLocked(kind string, meta DriverMeta, f Factory, external bool) {
	meta.Kind = kind
	registry[kind] = registration{meta: meta.Normalized(), factory: f, external: external}
	driverOrder = append(driverOrder, kind)
}

// Register 注册数据源元数据与工厂，由 driver 包 init() 调用；重复注册 panic。
func Register(kind string, meta DriverMeta, f Factory) {
	regMu.Lock()
	defer regMu.Unlock()
	if _, dup := registry[kind]; dup {
		panic("engine: duplicate Register " + kind)
	}
	registerLocked(kind, meta, f, false)
}

// RegisterExternal 注册插件在运行时发现的数据源。与内置 Register 不同：
// 可以重复调用（同 kind 覆盖元数据与工厂），也可以被 RemoveExternal 卸载；
// 内置 kind 不能被插件覆盖。返回错误由宿主记录并跳过该插件。
func RegisterExternal(kind string, meta DriverMeta, f Factory) error {
	regMu.Lock()
	defer regMu.Unlock()
	if kind == "" {
		return fmt.Errorf("engine: empty external kind")
	}
	if f == nil {
		return fmt.Errorf("engine: nil factory for external kind %q", kind)
	}
	if old, ok := registry[kind]; ok {
		if !old.external {
			return fmt.Errorf("engine: kind %q is built in", kind)
		}
		meta.Kind = kind
		registry[kind] = registration{meta: meta.Normalized(), factory: f, external: true}
		return nil
	}
	registerLocked(kind, meta, f, true)
	return nil
}

// RemoveExternal 移除一个插件注册的 kind；内置 kind 与未知 kind 返回 false。
func RemoveExternal(kind string) bool {
	regMu.Lock()
	defer regMu.Unlock()
	r, ok := registry[kind]
	if !ok || !r.external {
		return false
	}
	delete(registry, kind)
	for i, k := range driverOrder {
		if k == kind {
			driverOrder = append(driverOrder[:i], driverOrder[i+1:]...)
			break
		}
	}
	return true
}

// ExternalRegistered 报告 kind 是否由插件运行时注册。
func ExternalRegistered(kind string) bool {
	regMu.RLock()
	defer regMu.RUnlock()
	r, ok := registry[kind]
	return ok && r.external
}

// Registered 报告某种数据源的工厂是否已注册：程序没有链接对应的 driver 包时
// 它就是 false，Open 会报 unknown kind。
func Registered(kind string) bool {
	regMu.RLock()
	defer regMu.RUnlock()
	_, ok := registry[kind]
	return ok
}

// Open 按 Profile.Kind 创建未打开的会话。
func Open(p Profile) (Session, error) {
	regMu.RLock()
	r, ok := registry[p.Kind]
	regMu.RUnlock()
	if !ok {
		return nil, NewUserError(ErrPluginNotInstalled, p.Kind)
	}
	return r.factory(p)
}
