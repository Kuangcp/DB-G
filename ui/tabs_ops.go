package ui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// tabDrag 是标签拖拽的值：控制台 id 与拖出时的分组键（跨组不允许落点）。
type tabDrag struct {
	id       string
	groupKey string
}

func attachTabDrag(btn ui.Element, id, groupKey string) {
	btn.DragFrom(func() any {
		if ui.Current().Modifiers()&ui.Ctrl == 0 {
			return nil
		}
		return tabDrag{id: id, groupKey: groupKey}
	})
}

// tabDropSpot 根据指针在标签内的位置决定插到前面还是后面：横向标签看 X，
// 竖向面板看 Y。
func tabDropSpot(btn ui.Element, drag tabDrag, target app.ConsoleRecord, vertical bool, p ui.Point) (dropSpot, bool) {
	if drag.id == target.ID {
		return dropNone, false
	}
	b := btn.Bounds()
	at, size := p.X-b.X, b.W
	if vertical {
		at, size = p.Y-b.Y, b.H
	}
	if at < 0 || at > size {
		return dropNone, false
	}
	if at < size/2 {
		return dropBefore, true
	}
	return dropAfter, true
}

// attachTabDrop 把标签接成拖拽目标：在边缘画插入线；分组模式下只接受同组落点。
func (a *root) attachTabDrop(btn ui.Element, target app.ConsoleRecord, vertical bool) {
	btn.OnDrop(func(drag tabDrag, at ui.Point) {
		if a.tabGroupMode() != app.TabGroupNone && drag.groupKey != a.tabGroupKey(target.ConnectionID) {
			return
		}
		if spot, ok := tabDropSpot(btn, drag, target, vertical, at); ok {
			a.applyTabDrop(drag, target, spot)
		}
	})
}

// applyTabDrop 把拖动的控制台移到目标前/后。
func (a *root) applyTabDrop(drag tabDrag, target app.ConsoleRecord, spot dropSpot) {
	defer a.tabsChanged()
	m := a.consoleMgr()
	if m == nil {
		return
	}
	ws, ok := m.ActiveWorkspace()
	if !ok {
		return
	}
	before := ""
	if spot == dropBefore {
		before = target.ID
	} else {
		before = nextWorkspaceMember(ws, target.ID)
	}
	if err := m.Store().MoveWorkspaceMember(ws.ID, drag.id, before); err != nil {
		app.LogWarn("console", "tab move failed", "id", drag.id, "before", before, "err", err.Error())
		return
	}
	app.LogInfo("console", "tab moved", "id", drag.id, "before", before)
}

// nextWorkspaceMember 返回成员里的下一个控制台 id；末尾返回空串。
func nextWorkspaceMember(ws app.WorkspaceRecord, id string) string {
	for i, member := range ws.Members {
		if member == id && i+1 < len(ws.Members) {
			return ws.Members[i+1]
		}
	}
	return ""
}

// touchConsoleMRU 把控制台置顶到最近使用列表（Ctrl+Tab 用）；列表封顶 16 条。
func (a *root) touchConsoleMRU(id string) {
	kept := make([]string, 0, len(a.tabs.MRU)+1)
	kept = append(kept, id)
	for _, v := range a.tabs.MRU {
		if v != id {
			kept = append(kept, v)
		}
	}
	if len(kept) > 16 {
		kept = kept[:16]
	}
	a.tabs.MRU = kept
}

// switchToRecentConsole 切到最近使用过的那个标签（控制台或表视图）；
// 连续按就在最近两个之间来回切（Alt-Tab 式）。
func (a *root) switchToRecentConsole() {
	m := a.consoleMgr()
	open := map[string]bool{}
	if m != nil {
		for _, rec := range m.Open() {
			open[rec.ID] = true
		}
	}
	current := a.activeTabKey()
	for _, key := range a.tabs.MRU {
		if key == current {
			continue
		}
		if id, ok := strings.CutPrefix(key, "mon:"); ok {
			if t := a.monitorByID(id); t != nil {
				connID := t.connID
				a.deferUI(func() { a.activateMonitor(connID) })
				return
			}
			continue
		}
		if id, ok := strings.CutPrefix(key, "vw:"); ok {
			if a.viewerByID(id) != nil {
				a.deferActivateViewer(id)
				return
			}
			continue
		}
		if id, ok := strings.CutPrefix(key, "tool:"); ok {
			if a.toolByID(id) != nil {
				a.deferActivateTool(id)
				return
			}
			continue
		}
		if open[key] {
			a.deferActivateConsole(key, "")
			return
		}
	}
}

// activeTabKey 返回当前标签在最近使用序列里的键。
func (a *root) activeTabKey() string {
	if t := a.activeMonitorTab(); t != nil {
		return "mon:" + t.tempID()
	}
	if a.viewerActive() {
		return viewerRuntimeID(a.tabs.ActiveTemp)
	}
	if t := a.activeToolTab(); t != nil {
		return toolMRUKey(t.id)
	}
	if t := a.activeDBTab(); t != nil {
		return "db:" + t.id
	}
	return a.tabs.ActiveConsole
}

// deferCloseAllConsoles 安排下一帧关闭当前工作区的全部控制台。
func (a *root) deferCloseAllConsoles() {
	a.deferUI(func() { a.closeAllConsoles() })
}

// closeAllConsoles 先保存再关闭全部控制台；任一外部文件冲突/缺失且本地有改动时
// 一个都不关，激活并打开它的处理弹窗，等用户手动选择。
func (a *root) closeAllConsoles() {
	defer a.tabsChanged()
	m := a.consoleMgr()
	if m == nil {
		return
	}
	if err := a.flushActive(); err != nil {
		a.toastError(locales.TabCloseFailed(err.Error()))
		return
	}
	a.pollExternalFiles(true)
	open := m.Open()
	for _, rec := range open {
		if a.externalHasLocalChanges(rec.ID) {
			a.deferActivateConsole(rec.ID, "")
			a.setDialogFlag(&a.external.ResolveOpen, true)
			a.toastError(locales.TabExtUnresolved())
			return
		}
	}
	for _, rec := range open {
		if err := m.Flush(rec.ID); err != nil {
			a.toastError(locales.TabCloseFailed(err.Error()))
			return
		}
	}
	for _, rec := range open {
		if err := m.CloseConsole(rec.ID); err != nil {
			a.toastError(locales.TabCloseFailed(err.Error()))
			app.LogWarn("console", "close all failed", "id", rec.ID, "err", err.Error())
			return
		}
	}
	app.LogInfo("console", "close all", "count", len(open))
	a.afterActiveRemoved()
}

// closeConsole 把控制台移出当前工作区（文件与元数据保留）。
func (a *root) closeConsole(id string) {
	defer a.tabsChanged()
	m := a.consoleMgr()
	if m == nil {
		return
	}
	if a.externalHasLocalChanges(id) {
		a.deferActivateConsole(id, "")
		a.setDialogFlag(&a.external.ResolveOpen, true)
		a.toastError(locales.TabExtUnresolved())
		return
	}
	wasActive := a.tabs.ActiveConsole == id
	if err := m.CloseConsole(id); err != nil {
		a.reportBackgroundError(locales.TabCloseFailed(err.Error()))
		app.LogWarn("console", "close failed", "id", id, "err", err.Error())
		return
	}
	app.LogInfo("console", "close", "id", id)
	if wasActive {
		a.afterActiveRemoved()
	}
}

// afterActiveRemoved 在当前激活控制台消失后回落到工作区的激活控制台或空态。
func (a *root) afterActiveRemoved() {
	m := a.consoleMgr()
	if m == nil {
		a.clearEditorConsole()
		return
	}
	if rec, ok := m.Active(); ok {
		a.deferActivateConsole(rec.ID, "")
		return
	}
	a.clearEditorConsole()
}

// clearEditorConsole 进入「无激活控制台」空态。
func (a *root) clearEditorConsole() {
	defer a.tabsChanged()
	// 结果区也要重画到空态；否则切到空工作区后旧表格仍留在屏幕上。
	defer a.resultChanged()
	a.saveStmtRuns(a.tabs.ActiveConsole)
	a.tabs.StmtRuns, a.tabs.ActiveStmt = nil, 0
	a.tabs.ActiveConsole = ""
	a.code.Clear()
	a.refreshStmtMarks()
	a.tabs.LastCaret = [2]int{}
	a.tabs.LastScroll = 0
}

// workspaceMenu 构建工作区切换菜单。
func (a *root) workspaceMenu(menu *ui.Menu) {
	m := a.consoleMgr()
	if m == nil {
		return
	}
	active, hasActive := m.ActiveWorkspace()
	for _, ws := range m.Workspaces() {
		menu.Item(ws.Name).Checked(hasActive && ws.ID == active.ID).OnClick(func() {
			a.deferSwitchWorkspace(ws.ID)
		})
	}
	menu.Separator()
	menu.Item(locales.WsMenuNew()).OnClick(func() {
		a.openModal("ws-new", "", "")
	})
	menu.Item(locales.WsMenuRenameCurrent()).Disabled(!hasActive).OnClick(func() {
		a.openModal("ws-rename", active.ID, active.Name)
	})
	menu.Item(locales.WsMenuDeleteCurrent()).Disabled(!hasActive).OnClick(func() {
		a.openModal("ws-delete", active.ID, active.Name)
	})
}

// openModal 打开标签/工作区相关弹窗。
func (a *root) openModal(kind, target, text string) {
	a.modal.Kind, a.modal.Target, a.modal.Err = kind, target, ""
	a.modal.Text.Set(text)
	// 弹窗注册表只在外壳重建时绘制；仅改字段不会让弹窗出现。
	a.tabsChanged()
}

// tabModal 渲染重命名/删除/工作区弹窗。
func (a *root) tabModal() {
	if a.modal.Kind == "" {
		return
	}
	m := a.consoleMgr()
	if m == nil {
		a.modal.Kind = ""
		return
	}
	open := ui.NewSignal(true)
	ui.Watch(open.Get, func(v, _ bool) {
		if !v {
			a.modal.Kind = ""
			a.tabsChanged()
		}
	})
	ui.Dialog(open, func(panel ui.Element) {
		switch a.modal.Kind {
		case "rename":
			ui.Text(locales.ModalRenameConsole()).Style(s.FontWeight(s.Bold))
			textInput(a.modal.Text).Placeholder(locales.ModalName()).AutoFocus()
			a.modalButtons(func() {
				if strings.TrimSpace(a.modal.Text.Peek()) == "" {
					a.modal.Err = locales.ModalNameEmpty()
					return
				}
				if err := m.Rename(a.modal.Target, a.modal.Text.Peek()); err != nil {
					a.modal.Err = locales.ModalRenameFailed(err.Error())
					return
				}
				app.LogInfo("console", "rename", "id", a.modal.Target, "name", a.modal.Text.Peek())
				a.modal.Kind = ""
			})
		case "delete":
			ui.Text(locales.ModalDeleteConsole(a.modal.Text.Peek())).Style(s.FontWeight(s.Bold))
			hint := locales.ModalDeleteConsoleHint()
			if rec, ok := a.store.GetConsole(a.modal.Target); ok && rec.External {
				hint = locales.ModalUnlinkConsoleHint()
			}
			ui.Text(hint).Style(s.TextColor(s.Palette.TextMuted))
			a.modalButtons(func() {
				wasActive := a.tabs.ActiveConsole == a.modal.Target
				if err := m.DeleteConsole(a.modal.Target); err != nil {
					a.modal.Err = locales.ModalDeleteFailed(err.Error())
					app.LogWarn("console", "delete failed", "id", a.modal.Target, "err", err.Error())
					return
				}
				app.LogInfo("console", "delete", "id", a.modal.Target)
				delete(a.tabs.Consoles, a.modal.Target)
				delete(a.tabs.LastVer, a.modal.Target)
				a.removeExternalState(a.modal.Target)
				a.dropStmtRunsOf([]string{a.modal.Target})
				a.code.Drop(a.modal.Target)
				a.modal.Kind = ""
				if wasActive {
					a.afterActiveRemoved()
				}
			})
		case "ws-new":
			ui.Text(locales.ModalNewWorkspace()).Style(s.FontWeight(s.Bold))
			textInput(a.modal.Text).Placeholder(locales.ModalWorkspaceNamePlaceholder()).AutoFocus()
			a.modalButtons(func() {
				ws, err := m.CreateWorkspace(a.modal.Text.Peek())
				a.tabsChanged()
				if err != nil {
					a.modal.Err = locales.ModalNewWorkspaceFailed(err.Error())
					return
				}
				a.modal.Kind = ""
				a.clearEditorConsole()
				_ = ws
			})
		case "ws-rename":
			ui.Text(locales.ModalRenameWorkspace()).Style(s.FontWeight(s.Bold))
			textInput(a.modal.Text).Placeholder(locales.ModalName()).AutoFocus()
			a.modalButtons(func() {
				if err := m.RenameWorkspace(a.modal.Target, a.modal.Text.Peek()); err != nil {
					a.modal.Err = locales.ModalRenameFailed(err.Error())
					return
				}
				a.modal.Kind = ""
			})
		case "ws-delete":
			ui.Text(locales.ModalDeleteWorkspace(a.modal.Text.Peek())).Style(s.FontWeight(s.Bold))
			ui.Text(locales.ModalDeleteWorkspaceHint()).Style(s.TextColor(s.Palette.TextMuted))
			a.modalButtons(func() {
				if err := m.DeleteWorkspace(a.modal.Target); err != nil {
					a.modal.Err = locales.ModalDeleteFailed(err.Error())
					return
				}
				a.modal.Kind = ""
				if rec, ok := m.Active(); ok {
					a.deferActivateConsole(rec.ID, "")
				} else {
					a.clearEditorConsole()
				}
			})
		}
		if a.modal.Err != "" {
			ui.Text(a.modal.Err).Style(s.TextColor(s.Palette.Danger))
		}
	})
}

// modalButtons 渲染「取消 / 保存」两个按钮，保存时执行 save。
func (a *root) modalButtons(save func()) {
	ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
		ui.Button(locales.CommonCancel()).OnClick(func() {
			a.modal.Kind = ""
			a.tabsChanged()
		})
		ui.PrimaryButton(locales.CommonSave()).OnClick(func() {
			save()
			a.tabsChanged()
		})
	})
}
