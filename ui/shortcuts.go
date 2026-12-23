package ui

import (
	"github.com/egoist/mygo/ui"
	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/app"
	"db-g/locales"
)

// dispatchKeys 在每帧开头统一处理窗口级快捷键。
//
// 两个要点：
//  1. 动作先按作用域过滤，再注册 c.Shortcut —— c.Shortcut 一旦返回 true 就
//     把键消费掉，所以「判断能不能用」必须发生在注册之前（历史 bug：结果区的
//     Ctrl+C 把编辑器的复制吃掉了）。
//  2. 交给编辑器执行的动作（Cmd != NoCommand）这里不注册，由编辑器自己的
//     keymap 处理（applyEditorBindings 已经把键位同步过去）。
func (a *root) dispatchKeys() {
	for _, act := range keyActions {
		if act.Cmd != myeditor.NoCommand {
			continue
		}
		// 1.0 的快捷键注册发生在视图构建时，此时还不知道焦点会落在哪里；
		// 编辑器的文本客户端会先吃掉它处理的键，窗口快捷键只收到剩下的。
		if !a.keyActionEnabled(act.ID) {
			continue
		}
		for _, ch := range a.settings.Chords[act.ID] {
			ch := ch
			id := act.ID
			// scope and dialog precedence when the shortcut slice lands.
			ui.Shortcut(ch.Mods, ch.Key, func() {
				if app.DebugEnabled() && (id == "pasteCells" || id == "copyCell") {
					app.LogDebug("ui", "grid key reached shortcut", "action", id,
						"chord", formatChord(ch), "focus_takes_text", ui.Current().FocusTakesText())
				}
				if act := actionByIDOrNil(id); act != nil && act.Active != nil && !act.Active(a) {
					if app.DebugEnabled() {
						app.LogDebug("ui", "grid key blocked by Active", "action", id)
					}
					return
				}
				if a.aiInputFocused() && id == "exec" && ch.Key == ui.KeyEnter && ch.Mods&ui.Ctrl != 0 {
					a.sendAI()
				} else {
					a.runKeyAction(id)
				}
			})
		}
	}
}

func actionByIDOrNil(id string) *keyAction {
	for i := range keyActions {
		if keyActions[i].ID == id {
			return &keyActions[i]
		}
	}
	return nil
}

// keyActionEnabled 按控制台方言过滤动作。命令式控制台没有 SQL 格式化、
// SQL 候选、DDL 与结果编辑，键位也不注册，避免按了没反应或误触发 SQL；
// 补全本身保留，但换成命令/子命令/键名候选。
func (a *root) keyActionEnabled(id string) bool {
	if !a.commandConsole() {
		return true
	}
	switch id {
	case "format", "aiRewrite", "viewDDL", "setNull":
		return false
	}
	return true
}

// aiInputFocused 报告焦点是否在 AI 对话输入框。只有这时候窗口快捷键要让位；
// 右侧 AI 面板只是开着、焦点还在结果表格或编辑器时，Ctrl+V 仍属于它们。
func (a *root) aiInputFocused() bool {
	return a.ai.Chat.open && a.ai.Chat.inputRef.Focused()
}

// gridShortcutBlocked 报告结果区快捷键（粘贴/置空）是否该让位：结果区隐藏、
// 行内编辑中，或模态弹窗打开。AI 面板是并排的非模态区域，不在此列——面板
// 开着时结果表格照常能粘贴，输入框有焦点则由焦点自己接管按键。
func (a *root) gridShortcutBlocked() bool {
	return a.resultsHidden || a.edit.InlineOn || a.edit.CellOpen || a.cellView.Open ||
		a.grid.filterOpen || a.edit.PreviewOpen || a.aiInputFocused()
}

// runKeyAction 执行一个窗口级动作。
func (a *root) runKeyAction(id string) {
	if !a.keyActionEnabled(id) {
		return
	}
	if id == "aiApprove" {
		a.resolveAgentApproval(true)
		return
	}
	if t := a.activeToolTab(); t != nil {
		switch id {
		case "exec":
			a.runToolPrimary(t)
			return
		case "copyOutput":
			a.copyToolOutput(t)
			return
		case "commandPalette", "nextConsole", "cancelSelection":
			// 通用动作继续往下走。
		default:
			return // 控制台/结果区动作在工具页不生效
		}
	}
	if t := a.activeDBTab(); t != nil {
		switch id {
		case "exec":
			if k := a.activeKeyTab(); k != nil {
				a.keyReload(k)
			} else if p, ok := a.store.Get(t.connID); ok {
				a.reloadKeyspace(p, t.db)
			}
			return
		case "copyCell":
			if k := a.activeKeyTab(); k != nil && k.edit == nil && !a.cellView.Open {
				a.copyKeySelection(k)
			}
			return
		case "pasteCells":
			if k := a.activeKeyTab(); k != nil && k.edit == nil && !a.cellView.Open {
				a.pasteKeySelection(k)
			}
			return
		case "nextConsole", "commandPalette", "cancelSelection", "toggleResults":
		default:
			return
		}
	}
	if a.activeMonitorTab() != nil {
		switch id {
		case "nextConsole", "commandPalette", "cancelSelection":
			// 通用动作继续往下走。
		default:
			return // 监控标签里不执行控制台/编辑器动作
		}
	}
	if a.viewerActive() {
		switch id {
		case "exec":
			if t := a.activeViewerTab(); t != nil && t.page == viewerData {
				a.viewerReload(t, nil)
			}
			return
		case "viewDDL":
			if t := a.activeViewerTab(); t != nil {
				t.page = viewerDDL
				a.ensureViewerPage(t)
			}
			return
		case "copyCell":
			if t := a.activeViewerTab(); t != nil {
				a.copyCurrentCell(a.gridRuntimeResult(t))
			}
			return
		case "pasteCells":
			if t := a.activeViewerTab(); t != nil {
				a.pasteCells(a.gridRuntimeResult(t))
			}
			return
		case "nextConsole", "commandPalette", "cancelSelection":
			// 通用动作，继续往下走。
		default:
			return // 编辑器/控制台动作在表视图里不生效
		}
	}
	switch id {
	case "exec":
		a.deferUI(a.runSQL)
	case "commandPalette":
		a.openPalette()
	case "save":
		a.pollExternalFiles(true)
		if a.externalBlocked() {
			return
		}
		if err := a.flushActive(); err != nil {
			a.externalFlushFailed(err)
			return
		}
		a.externalAfterSave(a.tabs.ActiveConsole)
	case "format":
		a.formatActive()
	case "commentLine":
		a.toggleCommentDown()
	case "aiRewrite":
		a.openAIRewrite()
	case "copyCell":
		a.copyCurrentCell(a.currentRuntime().Result())
	case "pasteCells":
		if app.DebugEnabled() {
			a.logPasteState("key action")
		}
		if a.gridShortcutBlocked() {
			if app.DebugEnabled() {
				app.LogDebug("ui", "paste blocked by open overlay/edit",
					"hidden", a.resultsHidden, "inline", a.edit.InlineOn, "cell_modal", a.edit.CellOpen,
					"cell_view", a.cellView.Open, "filter", a.grid.filterOpen,
					"preview", a.edit.PreviewOpen, "ai_input", a.aiInputFocused())
			}
			return
		}
		a.pasteCells(a.currentRuntime().Result())
	case "setNull":
		if a.gridShortcutBlocked() {
			return
		}
		a.setSelectedNull(a.currentRuntime().Result())
	case "nextConsole":
		a.switchToRecentConsole()
	case "toggleResults":
		a.resultsIntroHidden = false
		if a.resultsHidden {
			a.resultsHidden = false
		} else {
			a.resultsHidden = true
			a.resultsMaximized = false
		}
		a.bumpResultsDock()
		a.resultChanged()
	case "viewDDL":
		// 光标处的标识符优先（控制台里写 select * from t 时用光标查 t），
		// 光标不在词上时才用左侧树选中的对象。
		if a.viewDDLFromEditor() {
			return
		}
		if a.hasSelObj {
			a.showDDL(a.selConn, a.selObj)
		}
	case "cancelSelection":
		if a.tree.BatchDeleteOpen {
			a.setDialogFlag(&a.tree.BatchDeleteOpen, false)
			return
		}
		a.exitSelectionMode()
	case "completion":
		if a.code != nil {
			if a.commandConsole() {
				// 命令控制台补命令/子命令/已加载的键名；SQL 候选在这里没有意义。
				a.showCommandCompletions(a.commandCompletionRequestAt(a.code.state.Cursor()))
			} else {
				a.code.state.ShowCompletions(-1, a.completionItemsAt(a.code.state.Cursor()))
			}
		}
	}
}

// breakConflicts 把和新键位冲突的同作用域动作解绑。
func (a *root) breakConflicts(id string, ch chord) {
	act, ok := actionByID(id)
	if !ok {
		return
	}
	for _, other := range keyActions {
		if other.ID == id || other.Scope != act.Scope {
			continue
		}
		var kept []chord
		for _, cs := range a.settings.Chords[other.ID] {
			if cs != ch {
				kept = append(kept, cs)
			}
		}
		if len(kept) != len(a.settings.Chords[other.ID]) {
			a.settings.Chords[other.ID] = kept
		}
	}
}

// keymapHint 是设置窗口里「正在录制」的提示文案。
func keymapHint(a *root) string {
	if a.settings.CaptureAction == "" {
		return ""
	}
	if act, ok := actionByID(a.settings.CaptureAction); ok {
		return locales.KeymapRecordingHint(act.Label())
	}
	return ""
}
