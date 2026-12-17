package engine

import (
	"context"
	"time"
)

// ConnFieldType 是插件连接表单的字段类型。
type ConnFieldType string

const (
	FieldText     ConnFieldType = "text"
	FieldSecret   ConnFieldType = "secret"
	FieldNumber   ConnFieldType = "number"
	FieldBool     ConnFieldType = "bool"
	FieldSelect   ConnFieldType = "select"
	FieldFile     ConnFieldType = "file"
	FieldTextarea ConnFieldType = "textarea"
)

// ConnFieldOption 是 select 字段的一项。
type ConnFieldOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// ConnFieldCondition 只支持“另一个字段等于某值”的显隐条件。
type ConnFieldCondition struct {
	Key    string `json:"key"`
	Equals string `json:"equals"`
}

// ConnField 是插件在 manifest 里声明的连接表单字段。
type ConnField struct {
	Key         string              `json:"key"`
	Label       string              `json:"label"`
	Labels      map[string]string   `json:"labels,omitempty"`
	Type        ConnFieldType       `json:"type"`
	Required    bool                `json:"required,omitempty"`
	Default     string              `json:"default,omitempty"`
	Placeholder string              `json:"placeholder,omitempty"`
	Help        string              `json:"help,omitempty"`
	Options     []ConnFieldOption   `json:"options,omitempty"`
	Width       string              `json:"width,omitempty"`
	VisibleWhen *ConnFieldCondition `json:"visibleWhen,omitempty"`
}

// LabelFor 返回指定界面语言的字段标签；没有本地化时回退 Label。
func (f ConnField) LabelFor(locale string) string {
	if v := f.Labels[locale]; v != "" {
		return v
	}
	return f.Label
}

// ResourceID 是插件定义的不透明资源标识；宿主不解析。
type ResourceID string

// ResourceAction 是资源节点上的右键操作（由插件声明，宿主只做通用菜单）。
type ResourceAction struct {
	ID          string            `json:"id"`
	Label       string            `json:"label"`
	Labels      map[string]string `json:"labels,omitempty"`
	Destructive bool              `json:"destructive,omitempty"`
}

// LabelFor 返回指定界面语言的操作名称；没有本地化时回退 Label。
func (a ResourceAction) LabelFor(locale string) string {
	if v := a.Labels[locale]; v != "" {
		return v
	}
	return a.Label
}

// Resource 是资源树的一个节点。
type Resource struct {
	ID          ResourceID       `json:"id"`
	Parent      ResourceID       `json:"parent,omitempty"`
	Kind        string           `json:"kind"`
	Name        string           `json:"name"`
	Label       string           `json:"label,omitempty"`
	HasChildren bool             `json:"hasChildren,omitempty"`
	Badge       string           `json:"badge,omitempty"`
	Actions     []ResourceAction `json:"actions,omitempty"`
}

// DisplayName 返回可展示名称。
func (r Resource) DisplayName() string {
	if r.Label != "" {
		return r.Label
	}
	return r.Name
}

// Property 是资源或记录的只读属性行。
type Property struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Value string `json:"value"`
}

// ResourceDetail 是资源详情页的数据。
type ResourceDetail struct {
	Properties []Property `json:"properties,omitempty"`
}

// ResourceActionResult 是资源右键操作的结果；宿主在资源面板中展示。
type ResourceActionResult struct {
	Title      string
	Properties []Property
	Body       []byte
	Truncated  bool
	Refresh    bool // 执行后刷新资源树/记录
}

// ResourcePage 是一页资源节点。
type ResourcePage struct {
	Resources []Resource `json:"resources,omitempty"`
	Cursor    string     `json:"cursor,omitempty"`
	Done      bool       `json:"done,omitempty"`
}

// RecordPage 是一页记录；IDs 与 Rows 对齐，支持详情查询时必填。
type RecordPage struct {
	Columns []string `json:"columns,omitempty"`
	Rows    [][]any  `json:"rows,omitempty"`
	IDs     []string `json:"ids,omitempty"`
	Cursor  string   `json:"cursor,omitempty"`
	Done    bool     `json:"done,omitempty"`
	Total   int64    `json:"total,omitempty"` // -1 表示未知
}

// RecordDetail 是单条记录的完整内容；Body 超过上限时截断并置 Truncated。
type RecordDetail struct {
	Columns   []string `json:"columns,omitempty"`
	Row       []any    `json:"row,omitempty"`
	Body      []byte   `json:"body,omitempty"`
	Truncated bool     `json:"truncated,omitempty"`
}

// HealthStatus 是连接健康状态。
type HealthStatus string

const (
	HealthOK       HealthStatus = "ok"
	HealthDegraded HealthStatus = "degraded"
	HealthError    HealthStatus = "error"
	HealthUnknown  HealthStatus = "unknown"
)

// Health 是连接健康检查结果。
type Health struct {
	Status   HealthStatus  `json:"status"`
	Version  string        `json:"version,omitempty"`
	Message  string        `json:"message,omitempty"`
	Duration time.Duration `json:"duration,omitempty"`
	Extras   []Property    `json:"extras,omitempty"`
}

// ResourceBrowser 是资源树可选能力（CapResources）。
type ResourceBrowser interface {
	ResourceRoots(ctx context.Context) ([]Resource, error)
	ResourceChildren(ctx context.Context, id ResourceID, cursor, filter string, limit int) (*ResourcePage, error)
	ResourceDetail(ctx context.Context, id ResourceID) (*ResourceDetail, error)
}

// ResourceExportOptions 控制资源导出的输出格式；空字符串表示插件默认格式。
type ResourceExportOptions struct {
	Format string `json:"format,omitempty"`
}

// ResourceExportPage 是资源导出的一页原始输出；宿主只负责顺序写入文件。
type ResourceExportPage struct {
	Data    []byte `json:"data,omitempty"`
	Next    string `json:"next,omitempty"`
	Done    bool   `json:"done,omitempty"`
	Entries int    `json:"entries,omitempty"`
}

// ResourceExporter 把资源范围导出为文件内容（可选）。id 为空表示数据源根范围。
type ResourceExporter interface {
	ExportResource(ctx context.Context, id ResourceID, cursor string, opts ResourceExportOptions) (*ResourceExportPage, error)
}

// ResourceActioner 执行资源节点声明的右键操作（可选）。
type ResourceActioner interface {
	RunResourceAction(ctx context.Context, id ResourceID, action string) (*ResourceActionResult, error)
}

// RecordReader 是资源记录分页/详情可选能力（CapRecords）。
type RecordReader interface {
	RecordPage(ctx context.Context, id ResourceID, cursor string, limit int) (*RecordPage, error)
	RecordDetail(ctx context.Context, id ResourceID, recordID string) (*RecordDetail, error)
}

// HealthReporter 是连接健康检查可选能力（CapHealth）。
type HealthReporter interface {
	Health(ctx context.Context) (Health, error)
}
