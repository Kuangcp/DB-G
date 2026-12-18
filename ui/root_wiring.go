package ui

import (
	"github.com/egoist/mygo/ui"

	"db-g/locales"
)

// wireEditor 把编辑器回调接到 root 的动作上；编辑器相关接线集中在编辑器模块，
// 不再散落在 root.go 的构造流程里。
func (a *root) wireEditor() {
	a.code.state.OnCompletion = a.onCompletion
	a.code.state.OnInput = a.afterEditorInput
	// 编辑器里 Ctrl+点击 / F12 标识符 = Ctrl+Q：打开该表/视图的 DDL。
	a.code.state.OnDefinition = a.onEditorDefinition
	// 右键菜单末尾追加「运行」；编辑器自带的编辑项由 mygo 放在前面。
	a.code.state.ContextMenu = func(m *ui.Menu) {
		m.Item(locales.EditorRun()).Shortcut(ui.Ctrl, ui.KeyEnter).OnClick(func() {
			a.runSQL()
		})
	}
}
