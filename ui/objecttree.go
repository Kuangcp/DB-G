package ui

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

// objectKindDef 是 UI 侧的对象类型定义：文案、图标，以及该连接是否支持 DDL。
type objectKindDef struct {
	kind  engine.ObjectKind
	label func() string
	icon  *ui.SVG
	ddl   bool
}

// objectKindDefs 只描述类型长什么样；某个数据源支持哪些类型由 DriverMeta.ObjectTypes 决定。
var objectKindDefs = []objectKindDef{
	{kind: engine.ObjectTable, label: locales.ObjectKindTable, icon: iconTable},
	{kind: engine.ObjectView, label: locales.ObjectKindView, icon: iconView},
	{kind: engine.ObjectIndex, label: locales.ObjectKindIndex, icon: iconIndex},
	{kind: engine.ObjectTrigger, label: locales.ObjectKindTrigger, icon: iconTrigger},
	{kind: engine.ObjectFunction, label: locales.ObjectKindFunction, icon: iconFunction},
	{kind: engine.ObjectProcedure, label: locales.ObjectKindProcedure, icon: iconProcedure},
	{kind: engine.ObjectSequence, label: locales.ObjectKindSequence, icon: iconSequence},
	{kind: engine.ObjectMaterializedView, label: locales.ObjectKindMaterializedView, icon: iconMaterializedView},
	{kind: engine.ObjectEvent, label: locales.ObjectKindEvent, icon: iconEvent},
	{kind: engine.ObjectDictionary, label: locales.ObjectKindDictionary, icon: iconDictionary},
}

func objectKindDefOf(kind engine.ObjectKind) (objectKindDef, bool) {
	for _, d := range objectKindDefs {
		if d.kind == kind {
			return d, true
		}
	}
	return objectKindDef{}, false
}

// objectKindsFor 返回某数据源声明支持的对象类型（含 DDL 能力），顺序沿用驱动顺序。
func objectKindsFor(connKind string) []objectKindDef {
	meta, ok := engine.Meta(connKind)
	if !ok {
		return nil
	}
	out := make([]objectKindDef, 0, len(meta.ObjectTypes))
	for _, ot := range meta.ObjectTypes {
		d, ok := objectKindDefOf(ot.Kind)
		if !ok {
			continue
		}
		d.ddl = ot.DDL
		out = append(out, d)
	}
	return out
}

func objectKindSupportsDDL(connKind string, kind engine.ObjectKind) bool {
	meta, ok := engine.Meta(connKind)
	if !ok {
		return false
	}
	for _, ot := range meta.ObjectTypes {
		if ot.Kind == kind {
			return ot.DDL
		}
	}
	return false
}

const (
	// objectFirstPage 是分组第一次展开时拉取的条数：大库先给用户 200 行可用内容。
	objectFirstPage = 200
	// objectPageSize 是自动渐进加载的步长；展开后视口接近尾部时再取一块。
	objectPageSize = 200
	// objectAutoLoadCap 是自动渐进加载的上限。到上限后只在用户点「继续加载」时继续。
	objectAutoLoadCap = 1000
	// objectManualPage 是手动「继续加载」每次拉取的条数。
	objectManualPage = 1000
	// objectMaxLoaded 是单个分组最多加载的条数（对齐 db-k 的 AUTO_LOAD_CAP），
	// 避免把 6 万张表全塞进内存和非虚拟化的树里。
	objectMaxLoaded = 5000
	// objectAutoRetries 是元数据请求遇到超时/网络错误时的自动重试次数。
	objectAutoRetries = 1
)

const (
	// metaQueryTimeout 是对象/计数/表详情等元数据查询的上限。远端大库（几万张表）
	// 的首个请求可能超过建连超时，不能拿建连超时当元数据超时。
	metaQueryTimeout = 20 * time.Second
	// schemaQueryTimeout 是 schema/库列表查询的上限。
	schemaQueryTimeout = 10 * time.Second
)

func kindKey(k engine.ObjectKind) string {
	return k.String()
}

// objectTreeKey 是对象缓存/计数/加载状态的键：连接 + schema（空 = 默认 schema）。
func objectTreeKey(connID, schema string) string {
	if schema == "" {
		return connID
	}
	return connID + "|" + schema
}

func objectGroupKey(base string, kind engine.ObjectKind) string {
	return base + "|" + kindKey(kind)
}

// groupOpen 是搜索期间强制展开的分组开关：搜索时返回新的 true 指针，
// 不污染用户平时折叠/展开的状态；搜索清空后恢复原来的 treeOpen。
func (a *root) groupOpen(key string, v bool) *bool {
	if a.objSearchActive() {
		open := true
		return &open
	}
	return a.tree.groupOpenPtr(key, v)
}

// groupOpenPtr 保留给测试与旧调用点；状态由 treeModel 持有。
func (a *root) groupOpenPtr(key string, v bool) *bool { return a.tree.groupOpenPtr(key, v) }

// objectKindIcon 返回对象类型的图标；未知类型返回 nil。
func objectKindIcon(k engine.ObjectKind) *ui.SVG {
	if d, ok := objectKindDefOf(k); ok {
		return d.icon
	}
	return nil
}

// objectKindColor 是对象树分组的图标颜色：不同类型用不同色相，靠主题色混合
// 得到，亮色/深色主题下都能看清。
func objectKindColor(k engine.ObjectKind) s.Color {
	c := ui.Current()
	t := themeOf(c)
	switch k {
	case engine.ObjectTable:
		return s.Palette.Accent
	case engine.ObjectView:
		return s.Palette.Success
	case engine.ObjectMaterializedView:
		return t.Success.Mix(t.Accent, 0.4)
	case engine.ObjectFunction:
		return s.Palette.Warning
	case engine.ObjectProcedure:
		return t.Warning.Mix(t.Danger, 0.45)
	case engine.ObjectSequence:
		return t.Accent.Mix(t.Success, 0.5)
	case engine.ObjectIndex:
		return t.Accent.Mix(t.TextMuted, 0.55)
	case engine.ObjectTrigger:
		return s.Palette.Danger
	case engine.ObjectEvent:
		return t.Danger.Mix(t.Warning, 0.5)
	case engine.ObjectDictionary:
		return t.Warning.Mix(t.Accent, 0.5)
	}
	return s.Palette.TextMuted
}

// tooltipCommentLimit 是注释在悬浮提示里最多展示的字符数。tooltip 默认宽
// 320px，几 KB 的中文注释会排成几百行：实测 1k 字约 8ms、6KB 约 142ms，
// 每次悬浮都要重排。完整注释仍可在 DDL 里看到。
const tooltipCommentLimit = 240

// commentTip 截断过长的注释，只在悬浮提示里用。按字节快速放行短文本，
// 避免每次构建行时为每行分配 rune 切片。
func commentTip(s string) string {
	if len(s) <= tooltipCommentLimit {
		return s
	}
	n := 0
	for i := range s {
		if n == tooltipCommentLimit {
			return s[:i] + "…"
		}
		n++
	}
	return s
}

// objectTooltip 是对象行的悬浮提示：只显示对象注释，没有注释就不提示。
func objectTooltip(o engine.DBObject) string {
	return commentTip(o.Comment)
}

// tableDetailGroup 是表/视图展开后的四个子分组。
type tableDetailGroup uint8

const (
	tableGroupColumns tableDetailGroup = iota
	tableGroupIndexes
	tableGroupForeignKeys
	tableGroupTriggers
)

// tableDetail 是表/视图展开后的元数据缓存；四个分组一次取回。
type tableDetail struct {
	loading    bool
	refreshing bool // 过期缓存的后台刷新：保留旧内容，不显示加载态
	errs       map[tableDetailGroup]string
	cols       []engine.Column
	idx        []engine.Index
	fks        []engine.ForeignKey
	trigs      []engine.DBObject
}

func tableDetailKey(base string, o engine.DBObject) string {
	return base + "|table|" + kindKey(o.Kind) + "|" + o.Name
}

// indexMetaKey 是同级索引组里一条索引的元数据缓存键（索引名只在表内唯一）。
func indexMetaKey(base, owner, name string) string {
	return base + "|index|" + owner + "|" + name
}

// tableGroupSpec 描述表下的一个子分组：标题、图标与颜色。
type tableGroupSpec struct {
	group tableDetailGroup
	label func() string
	icon  *ui.SVG
	color s.Color
}

// objectIsRelation 报告对象是否承载数据、可以打开数据视图标签。
func objectIsRelation(k engine.ObjectKind) bool {
	return k == engine.ObjectTable || k == engine.ObjectView || k == engine.ObjectMaterializedView
}

// objectDetail 是对象行的次要信息：触发器的所属表、例程的参数签名。
func objectDetail(o engine.DBObject) string {
	switch {
	case o.Owner != "":
		return o.Owner
	case o.Signature != "":
		return "(" + o.Signature + ")"
	}
	return ""
}

// objectCallTemplate 为函数/存储过程生成可编辑的调用模板；其他类型返回空。
func objectCallTemplate(connKind string, o engine.DBObject) string {
	name := qualifiedName(connKind, o)
	switch o.Kind {
	case engine.ObjectFunction:
		return "SELECT " + name + "();"
	case engine.ObjectProcedure:
		return "CALL " + name + "();"
	}
	return ""
}

// objectSequenceNextvalSQL 生成取下一个序列值的 SQL；引号引用整体名，兼容混合大小写。
func objectSequenceNextvalSQL(connKind string, o engine.DBObject) string {
	return "SELECT nextval(" + engine.QuoteString(connKind, qualifiedName(connKind, o)) + ");"
}

// objectSequenceValueSQL 生成查看序列当前值/是否已调用的 SQL。
func objectSequenceValueSQL(connKind string, o engine.DBObject) string {
	return "SELECT last_value, is_called FROM " + qualifiedName(connKind, o) + ";"
}

// DDL 弹窗的固定尺寸：正文是可滚动编辑器，面板不随 DDL 长短跳动。
const (
	ddlPanelWidth  = 760
	ddlPanelHeight = 520
)

// qualifiedName 按对象所在的 schema 生成引用名（跨 schema 预览/DDL 用）。
func qualifiedName(kind string, o engine.DBObject) string {
	if o.Schema != "" {
		return app.QuoteIdent(kind, o.Schema) + "." + app.QuoteIdent(kind, o.Name)
	}
	return app.QuoteIdent(kind, o.Name)
}
