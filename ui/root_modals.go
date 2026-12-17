package ui

// registerModals 注册全局弹窗的绘制顺序。
// 新功能的弹窗统一加到 ui/root_modals.go，不再修改 root.go。
func (a *root) registerModals() {
	a.modals.add(
		a.tabModal,
		a.consoleReloadModal,
		a.cellViewer,
		a.filterModal,
		a.exportModal,
		a.exportCloseModal,
		a.sqlDumpModal,
		a.sqlDumpCloseModal,
		a.sqlImportModal,
		a.sqlImportCloseModal,
		a.resourceExportModal,
		a.resourceExportCloseModal,
		a.historyPanel,
		a.palette,
		a.statsPanel,
		a.aiLintModal,
		a.editCellModal,
		a.previewModal,
		a.installModal,
		a.externalPickerModal,
		a.externalResolveModal,
		a.aiDebugModal,
		a.aiFixModal,
		a.aiRewriteModal,
		a.syncKeyModal,
		a.syncFindingsModal,
		a.planConfirmModal,
		a.guardModal,
	)
}
