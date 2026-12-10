package ui

// bumpOverlay marks modal content as changed without rebuilding the tab strip.
func (a *root) bumpOverlay() {
	if a.overlayVersion != nil {
		a.overlayVersion.Update(func(n int) int { return n + 1 })
	}
}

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

// connChanged marks sidebar connection/session state as changed.
func (a *root) connChanged() {
	if a.connVersion != nil {
		a.connVersion.Update(func(n int) int { return n + 1 })
	}
}

// settingsChanged marks the settings window content as changed.
func (a *root) settingsChanged() {
	if a.settingsVersion != nil {
		a.settingsVersion.Update(func(n int) int { return n + 1 })
	}
}

// resultChanged marks the result pane, toolbar and footer as changed.
func (a *root) resultChanged() {
	a.syncGridTable()
	a.syncResultInfo()
	if a.resultVersion != nil {
		a.resultVersion.Update(func(n int) int { return n + 1 })
	}
}

// tempChanged marks the content of a temp tab (monitor/DB/viewer) as changed.
func (a *root) tempChanged() {
	if a.tempVersion != nil {
		a.tempVersion.Update(func(n int) int { return n + 1 })
	}
}

// tabsChanged marks the tab/workspace model as changed. The strip itself is a
// Store updated from syncTabStrip; the version only drives structural views
// (tab panel, active content) that have no per-item signal yet.
func (a *root) tabsChanged() {
	a.syncTabStrip()
	if a.tabsVersion != nil {
		a.tabsVersion.Update(func(n int) int { return n + 1 })
	}
}
