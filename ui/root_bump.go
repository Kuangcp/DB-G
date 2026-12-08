package ui

import ()

// bumpTabs marks the tab/workspace model as changed.
func (a *root) bumpTabs() {
	a.syncTabStrip()
	if a.tabsVersion != nil {
		a.tabsVersion.Update(func(n int) int { return n + 1 })
	}
}

// bumpTemp marks the content of a temp tab (monitor/DB/viewer) as changed.
func (a *root) bumpTemp() {
	if a.tempVersion != nil {
		a.tempVersion.Update(func(n int) int { return n + 1 })
	}
}

// bumpOverlay marks modal content as changed without rebuilding the tab strip.
func (a *root) bumpOverlay() {
	if a.overlayVersion != nil {
		a.overlayVersion.Update(func(n int) int { return n + 1 })
	}
}

// bumpResult marks the result/grid model as changed.
// bumpSettings 让设置窗口按当前字段重建（分区切换、控件改动）。
// bumpConnForm 重建连接表单内容（类型/协议/字段变化）。
func (a *root) bumpConnForm() {
	if a.connFormVer != nil {
		a.connFormVer.Update(func(n int) int { return n + 1 })
	}
}

func (a *root) bumpCellView() {
	if a.cellViewVersion != nil {
		a.cellViewVersion.Update(func(n int) int { return n + 1 })
	}
}

func (a *root) bumpWindow() {
	if a.windowVersion != nil {
		a.windowVersion.Update(func(n int) int { return n + 1 })
	}
}

func (a *root) bumpTheme() {
	if a.themeVersion != nil {
		a.themeVersion.Update(func(n int) int { return n + 1 })
	}
}

func (a *root) bumpSettings() {
	if a.settingsVersion != nil {
		a.settingsVersion.Update(func(n int) int { return n + 1 })
	}
}

func (a *root) bumpResult() {
	a.syncGridTable()
	a.syncResultInfo()
	if a.resultVersion != nil {
		a.resultVersion.Update(func(n int) int { return n + 1 })
	}
}

// bumpEditor marks the editor's markers/language as changed.
func (a *root) bumpEditor() {
	if a.editorVersion != nil {
		a.editorVersion.Update(func(n int) int { return n + 1 })
	}
	if a.code != nil && a.code.dotsVersion != nil {
		a.code.dotsVersion.Update(func(n int) int { return n + 1 })
	}
}

// bumpSchema rebuilds the top bar's schema picker after a switch.
func (a *root) bumpSchema() {
	if a.schemaVersion != nil {
		a.schemaVersion.Update(func(n int) int { return n + 1 })
	}
}

// bumpConnState rebuilds the sidebar after a connection or tree state change,
// leaving the editor pane (and its focus) untouched.
func (a *root) bumpConnState() {
	if a.connVersion != nil {
		a.connVersion.Update(func(n int) int { return n + 1 })
	}
}

// bumpAILayout rebuilds the main pane with or without the AI panel.
func (a *root) bumpAILayout() {
	if a.aiLayoutVersion != nil {
		a.aiLayoutVersion.Update(func(n int) int { return n + 1 })
	}
}

// bumpAIChat refreshes the AI panel's conversation content.
func (a *root) bumpAIChat() {
	if a.aiChatVersion != nil {
		a.aiChatVersion.Update(func(n int) int { return n + 1 })
	}
}

// bumpLayout marks the tab layout (position, collapsed panel) as changed.
// bumpInstall marks the self-install state as changed (icon, modal content).
func (a *root) bumpInstall() {
	if a.install.Ver != nil {
		a.install.Ver.Update(func(n int) int { return n + 1 })
	}
}

func (a *root) bumpLayout() {
	if a.layoutVersion != nil {
		a.layoutVersion.Update(func(n int) int { return n + 1 })
	}
}
