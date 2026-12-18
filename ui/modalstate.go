package ui

import (
	"github.com/egoist/mygo/ui"
	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/app"
	"db-g/engine"
)

// modalState 是各类弹窗/浮层/面板的瞬态状态（不含设置窗口与连接表单）。
type modalState struct {
	TabMenuAction string // "close" / "rename" / "delete"
	TabMenuTarget string

	Kind   string // "" / "rename" / "delete" / "ws-new" / "ws-rename" / "ws-delete"
	Target string
	Text   *ui.Signal[string]
	Err    string

	FolderKind   string // "" / "new" / "rename" / "delete"
	FolderTarget string
	FolderText   *ui.Signal[string]
	FolderErr    string

	ReloadConfirmOpen bool
	ReloadConsoleID   string
	ReloadPausedID    string

	DDLOpen  *ui.Signal[bool]
	DDLTitle string
	DDLText  string
	DDLState *myeditor.State // 只读高亮编辑器（惰性创建）
	DDLConn  app.ConnProfile // DDL 查询用的连接

	StatsOpen     bool
	StatsLoading  bool
	StatsTitle    string
	StatsKind     string
	Stats         *engine.ObjectStats
	StatsErr      string
	StatsSQLOpen  bool
	StatsSQLState *myeditor.State // 统计 SQL 的只读高亮编辑器（惰性创建）

	HistoryOpen *ui.Signal[bool]

	PaletteOpen    *ui.Signal[bool]
	PaletteQuery   *ui.Signal[string]
	PaletteJumpID  string
	PaletteJumpSel [2]int

	GuardOpen    bool
	GuardBlocked bool
	GuardCommand bool // 高危检查来自命令控制台（Redis），文案不用 SQL
	GuardRisks   []app.SQLRisk
	GuardSQL     string // 非空：确认后执行这条命令（命令历史点击），而不是编辑器正文

	// DB-G 导出/导入的 AES 口令弹窗。
	BundleOpen bool
	BundleMode string // "export" / "import"
	BundlePath string // 导入文件
	BundlePass *ui.Signal[string]
	BundleShow bool
	BundleErr  string
}
