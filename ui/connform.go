package ui

// connFormState 是新建/编辑连接弹窗的表单状态。
// 纯瞬态：不落盘，关闭弹窗即丢弃；保存时由 connFormProfile 读成 app.ConnProfile。
type connFormState struct {
	Open        bool
	URL         string // 从 JDBC/URL 导入的临时输入（不落盘）
	URLErr      string
	ID          string
	Name        string
	Path        string
	Err         string
	Kind        string
	Host        string
	Port        string
	User        string
	Pass        string
	ShowPass    bool // 密码框是否显示明文
	DB          string
	KeySep      string // Redis 键名分隔符；空 = 默认 ":"
	Params      string
	TLSOpen     bool   // TLS 配置区是否展开；新建/编辑时默认折叠
	TLS         bool   // 启用 SSL/TLS（除 sqlite 外的数据源）
	TLSCA       string // 自定义 CA 证书路径
	TLSInsecure bool   // 跳过证书校验
	Timeout     string // 查询超时（秒，空 = 默认 30）
	Guard       bool   // 高危 SQL 硬阻断
	AIStrict    bool   // 连接级 AI 只发 schema + SQL
	Folder      string // 连接所属文件夹；空 = 根级
	Tags        []connTagDraft
	TagInput    string // 标签输入框正文
	TagColor    string // 下一个新标签使用的调色板键

	DeleteOpen bool   // 删除确认弹窗
	Deleting   string // 正在删除的连接 id
	TestMsg    string // 「测试连接」「复制」的一行反馈
	TestErr    bool
	TestBusy   bool
	TestSeq    int // 测试连接轮次
}
