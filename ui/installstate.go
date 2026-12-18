package ui

import (
	"github.com/egoist/mygo/ui"

	"db-g/app"
)

// installState 是自举安装/升级的状态（只在发布构建启用）。
type installState struct {
	Self    bool
	Need    app.InstallStatus
	Open    *ui.Signal[bool]
	Busy    bool
	Err     string
	Note    string
	Install func([]byte) (app.InstallStatus, error) // 测试可注入；nil = app.InstallSelf

	// Ver 在 Need/Busy/Err/Note 变化时自增，驱动顶栏图标与弹窗内容重建。
	Ver *ui.Signal[int]
}
