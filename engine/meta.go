package engine

import "sort"

// ConsoleSyntax 是控制台正文的语法：SQL 语句或一行一条命令。
// 零值故意是 SyntaxSQL，旧驱动不填也不需要改。
type ConsoleSyntax int

const (
	SyntaxSQL ConsoleSyntax = iota
	SyntaxCommands
	// SyntaxDocument 把整个缓冲区作为一条查询文档执行（JSON DSL、PromQL）。
	SyntaxDocument
	// SyntaxRequests 把空行分隔的多条请求文档按光标执行当前一条或按选区执行全部
	// （Elasticsearch REST 控制台）。
	SyntaxRequests
	// SyntaxNone 表示该数据源没有控制台，只提供资源浏览。
	SyntaxNone
)

// DriverMeta 是数据源的展示/方言元数据。驱动在 Register 时提供，
// UI 不再按 kind 散落 switch；插件可通过 Icon/BrandColor 声明图标。
type DriverMeta struct {
	Console         ConsoleSyntax // 控制台语法；零值 = SQL
	Kind            string
	Order           int            // 展示顺序，小的在前
	Label           string         // 数据源名称（品牌名，不翻译）
	DefaultPort     int            // 0 = 无端口概念（SQLite）
	DefaultProtocol string         // ClickHouse: native/http/https；其他为空
	Protocols       []string       // 可选协议；空 = 固定
	ProtocolPorts   map[string]int // 各协议默认端口（可选）
	NoDatabase      bool           // 只有一个库的数据源（rqlite）不在连接弹窗显示库名
	DatabaseIndex   bool           // “数据库”字段是数字编号（Redis 0–15），UI 用不同标签
	// LocalFile 表示 DSN 是本地文件路径（SQLite、DuckDB 插件）：连接弹窗只显示
	// 路径与浏览按钮，隐藏主机/端口/用户名/密码/库名与 TLS。
	LocalFile bool
	// AllowMissingFile 表示打开连接时可以创建尚不存在的文件（DuckDB）；
	// 为 false 时路径必须存在。
	AllowMissingFile bool
	// DSNOptions 表示 LocalFile 数据源也接受 key=value 连接参数（DuckDB）。
	DSNOptions bool
	// NoSchema 表示数据源没有 schema/库切换（SQLite、rqlite）；导出/导入不显示
	// schema 选择。DuckDB 这类本地文件仍有 schema，保持 false。
	NoSchema    bool
	CountExpr   string // 统计总行数用的表达式；空 = COUNT(*)
	QuoteIdent  func(string) string
	ObjectTypes []ObjectType // 对象树支持的类型与 DDL 能力；空 = 内置默认（表/视图/索引）
	Monitor     bool         // 是否有监控仪表盘入口；不需要先建连即可判断
	// Dump 表示支持整库 SQL 导出/导入。关系型驱动在 init 里打开；
	// 命令式数据源（Redis）与暂不支持的驱动保持 false。
	Dump bool
	// ResourceExport 表示资源类数据源支持把当前范围导出为配置文件。
	ResourceExport bool
	// TableDDLIncludesIndexes 表示表的 CREATE 语句已经包含索引（MySQL 的
	// SHOW CREATE TABLE）；整库导出时不能再单独输出索引对象。
	TableDDLIncludesIndexes bool
	// QueryLabel 是控制台占位/标签（如 JSON query）。
	QueryLabel string
	// QuerySyntax 是查询语言提示：sql/json/text；仅用于编辑器提示与高亮降级。
	QuerySyntax string
	// Fields 是插件声明的连接表单字段；非空时替换标准 Host/Port/User/Database 表单。
	Fields []ConnField
	// ExtraFields 是在标准连接字段之后追加的插件专用字段（如命名实例、service/SID）。
	ExtraFields []ConnField
	// Caps 是插件声明的静态能力；连接后以 Session.Caps 为准。
	Caps Capabilities
	// Icon 是插件声明的单色剪影；nil 时用宿主内置图标/通用插件图标。
	Icon *IconSpec
	// BrandColor 是 #RRGGBB 品牌色；空时用主题中性色。
	BrandColor string
}

// IconSpec 是插件声明的最小单色图标：只允许 SVG path 数据，不读任意 SVG 文件。
type IconSpec struct {
	ViewBox string  `json:"viewBox"`
	Path    string  `json:"path"`
	Stroke  float32 `json:"stroke,omitempty"`
}

// AllFields 返回插件声明的全部连接字段（Fields 在前，ExtraFields 在后）；返回值只读。
func (m DriverMeta) AllFields() []ConnField {
	if len(m.ExtraFields) == 0 {
		return m.Fields
	}
	if len(m.Fields) == 0 {
		return m.ExtraFields
	}
	out := make([]ConnField, 0, len(m.Fields)+len(m.ExtraFields))
	out = append(out, m.Fields...)
	out = append(out, m.ExtraFields...)
	return out
}

// Normalized 返回填好默认值的元数据副本。
func (m DriverMeta) Normalized() DriverMeta {
	if m.Label == "" {
		m.Label = m.Kind
	}
	if m.CountExpr == "" {
		m.CountExpr = "COUNT(*)"
	}
	if m.QuoteIdent == nil {
		m.QuoteIdent = func(s string) string { return `"` + s + `"` }
	}
	if len(m.ObjectTypes) == 0 {
		m.ObjectTypes = []ObjectType{
			{Kind: ObjectTable, DDL: true},
			{Kind: ObjectView, DDL: true},
			{Kind: ObjectIndex},
		}
	}
	return m
}

var driverOrder []string

// Meta 返回某种数据源的元数据。
func Meta(kind string) (DriverMeta, bool) {
	regMu.RLock()
	r, ok := registry[kind]
	regMu.RUnlock()
	if !ok {
		return DriverMeta{}, false
	}
	return r.meta, true
}

// DriverMetas 返回全部已注册数据源的元数据，按 Order、Label 排序。
func DriverMetas() []DriverMeta {
	regMu.RLock()
	out := make([]DriverMeta, 0, len(driverOrder))
	for _, kind := range driverOrder {
		if r, ok := registry[kind]; ok {
			out = append(out, r.meta)
		}
	}
	regMu.RUnlock()
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Order != out[j].Order {
			return out[i].Order < out[j].Order
		}
		return out[i].Label < out[j].Label
	})
	return out
}
