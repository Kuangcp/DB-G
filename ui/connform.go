package ui

import (
	"github.com/egoist/mygo/ui"

	"db-g/app"
)

// connFormState 是新建/编辑连接弹窗的表单状态。
// 纯瞬态：不落盘，关闭弹窗即丢弃；保存时由 connFormProfile 读成 app.ConnProfile。
// 可编辑字段直接持有信号，视图绑定与保存/测试都读同一份状态。
type connFormState struct {
	Open     bool
	URL      string // 从 JDBC/URL 导入的临时输入（不落盘）
	URLErr   string
	ID       string
	Err      string
	Kind     string
	ShowPass bool               // 密码框是否显示明文
	Folder   *ui.Signal[string] // 连接所属文件夹；空 = 根级
	TLSOpen  bool               // TLS 配置区是否展开；新建/编辑时默认折叠

	Name    *ui.Signal[string]
	Path    *ui.Signal[string]
	Host    *ui.Signal[string]
	Port    *ui.Signal[string]
	User    *ui.Signal[string]
	Pass    *ui.Signal[string]
	DB      *ui.Signal[string]
	KeySep  *ui.Signal[string] // Redis 键名分隔符；空 = 默认 ":"
	Params  *ui.Signal[string]
	TLSCA   *ui.Signal[string] // 自定义 CA 证书路径
	Timeout *ui.Signal[string] // 查询超时（秒，空 = 默认 30）

	TLS         *ui.Signal[bool]   // 启用 SSL/TLS（除 sqlite 外的数据源）
	TLSInsecure *ui.Signal[bool]   // 跳过证书校验
	Guard       *ui.Signal[bool]   // 高危 SQL 硬阻断
	AIStrict    *ui.Signal[bool]   // 连接级 AI 只发 schema + SQL
	MaskColumns *ui.Signal[string] // AI/MCP 结果按列名脱敏

	Fields     map[string]*ui.Signal[string]
	FieldBools map[string]*ui.Signal[bool]
	FieldShow  map[string]*bool

	Tags     []connTagDraft
	TagInput string // 标签输入框正文
	TagColor string // 下一个新标签使用的调色板键

	DeleteOpen bool   // 删除确认弹窗
	Deleting   string // 正在删除的连接 id
	TestMsg    string // 「测试连接」「复制」的一行反馈
	TestErr    bool
	TestBusy   bool
	TestSeq    int // 测试连接轮次

	Ver     *ui.Signal[int]    // 表单内容变化版本
	OpenSig *ui.Signal[bool]   // 弹窗开关信号
	TagSig  *ui.Signal[string] // 标签输入框正文
}

// newConnFormState 返回带默认值与已初始化信号的连接表单。
func newConnFormState() connFormState {
	return connFormState{
		Kind:        "sqlite",
		TagColor:    app.DefaultConnTagColor,
		Fields:      map[string]*ui.Signal[string]{},
		FieldBools:  map[string]*ui.Signal[bool]{},
		FieldShow:   map[string]*bool{},
		Name:        ui.NewSignal(""),
		Folder:      ui.NewSignal(""),
		Path:        ui.NewSignal(""),
		Host:        ui.NewSignal(""),
		Port:        ui.NewSignal(""),
		User:        ui.NewSignal(""),
		Pass:        ui.NewSignal(""),
		DB:          ui.NewSignal(""),
		KeySep:      ui.NewSignal(""),
		Params:      ui.NewSignal(""),
		TLSCA:       ui.NewSignal(""),
		Timeout:     ui.NewSignal(""),
		TLS:         ui.NewSignal(false),
		TLSInsecure: ui.NewSignal(false),
		Guard:       ui.NewSignal(false),
		AIStrict:    ui.NewSignal(false),
		MaskColumns: ui.NewSignal(""),
		Ver:         ui.NewSignal(0),
		OpenSig:     ui.NewSignal(false),
		TagSig:      ui.NewSignal(""),
	}
}
