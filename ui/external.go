package ui

import (
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// extFile 是一个外部 .sql 控制台的磁盘一致性状态。
type extFile struct {
	path     string
	lastDisk string    // 最近一次与磁盘对齐的内容
	mod      time.Time // 最近一次看到的 mtime
	size     int64
	known    bool // 是否已建立基线（首次打开/重启后）
	missing  bool // 文件被删除
	conflict bool // 本地有未保存改动，磁盘又被外部修改
}

// externalState 取/建某控制台的外部文件状态。
func (a *root) externalState(id string) *extFile {
	if a.external.Files == nil {
		a.external.Files = map[string]*extFile{}
	}
	st, ok := a.external.Files[id]
	if !ok {
		st = &extFile{}
		a.external.Files[id] = st
	}
	return st
}

// externalRecord 返回控制台记录（仅外部文件）。
func (a *root) externalRecord(id string) (app.ConsoleRecord, bool) {
	if a.store == nil || id == "" {
		return app.ConsoleRecord{}, false
	}
	rec, ok := a.store.GetConsole(id)
	return rec, ok && rec.External
}

// activeExternal 返回当前活动控制台的外部文件状态。
func (a *root) activeExternal() (app.ConsoleRecord, *extFile, bool) {
	rec, ok := a.externalRecord(a.tabs.ActiveConsole)
	if !ok {
		return app.ConsoleRecord{}, nil, false
	}
	return rec, a.externalState(rec.ID), true
}

// localText 返回控制台当前本地文本：活动控制台以编辑器为准，其余用管理器缓存。
func (a *root) localText(id string) string {
	if id == a.tabs.ActiveConsole {
		return a.code.Text()
	}
	if m := a.consoleMgr(); m != nil {
		if text, ok := m.Text(id); ok {
			return text
		}
	}
	return ""
}

// initExternal 建立磁盘基线；后续 pollExternalFiles 只比较 mtime/size。
func (a *root) initExternal(id, path string) {
	st := a.externalState(id)
	st.path = path
	st.known = false
	st.conflict = false
	st.missing = false
	fs := app.StatExternalSQL(path)
	if !fs.Exists {
		st.missing = true
		return
	}
	text, err := app.ReadExternalSQL(path)
	if err != nil {
		st.missing = true
		return
	}
	st.lastDisk = text
	st.mod, st.size = fs.ModTime, fs.Size
	st.known = true
}

// ensureExternal 检查一个外部控制台的磁盘状态：
// 无变化直接返回；变干净→自动重载；本地脏→标冲突并暂停写盘；文件消失→标缺失。
func (a *root) ensureExternal(id string) {
	rec, ok := a.externalRecord(id)
	if !ok {
		return
	}
	m := a.consoleMgr()
	if m == nil {
		return
	}
	if m.Writing(id) {
		// 自己正在写盘：等写完再判断，避免把临时文件/rename 过程当成外部修改。
		return
	}
	st := a.externalState(id)
	st.path = rec.FilePath
	fs := app.StatExternalSQL(rec.FilePath)
	if !fs.Exists {
		if !st.missing {
			st.missing = true
			st.conflict = false
			m.SetSavePaused(id, true)
			app.LogWarn("external", "file missing", "console", id, "path", rec.FilePath)
		}
		return
	}
	st.missing = false
	if st.known && fs.ModTime.Equal(st.mod) && fs.Size == st.size {
		return
	}
	text, err := app.ReadExternalSQL(rec.FilePath)
	if err != nil {
		st.missing = true
		m.SetSavePaused(id, true)
		return
	}
	st.mod, st.size = fs.ModTime, fs.Size
	if !st.known {
		st.known = true
		st.lastDisk = text
		return
	}
	if st.lastDisk == text {
		return
	}
	if saved, ok := m.LastSaved(id); ok && saved == text {
		// 磁盘上的这版就是应用刚自动保存下去的：更新基线，不算外部修改。
		// 必须比对 lastSaved 而不是 localText——用户可能已经在保存之后又改了正文。
		st.lastDisk = text
		st.conflict = false
		m.SetSavePaused(id, false)
		return
	}
	if a.localText(id) == text {
		// 编辑器正文已与磁盘一致（手动保存/外部恰好改成同一内容）：只对齐基线。
		st.lastDisk = text
		st.conflict = false
		m.SetSavePaused(id, false)
		return
	}
	if m.Dirty(id) {
		if !st.conflict {
			st.conflict = true
			m.SetSavePaused(id, true)
			app.LogWarn("external", "conflict", "console", id, "path", rec.FilePath)
		}
		return
	}
	st.lastDisk = text
	st.conflict = false
	m.SetExternalText(id, text)
	m.SetSavePaused(id, false)
	app.LogInfo("external", "reloaded from disk", "console", id, "path", rec.FilePath)
	if id == a.tabs.ActiveConsole {
		a.code.SetActive(id, text)
		a.tabs.LastVer[id] = a.code.Version()
		a.refreshStmtMarks()
	} else {
		a.code.Reload(id, text)
	}
}

// pollExternalFiles 每秒扫一次已打开的外部控制台；force 供测试/显式检查用。
func (a *root) pollExternalFiles(force bool) {
	if a.store == nil || a.session.Mgr == nil {
		return
	}
	if !a.external.PollAt.IsZero() && !force && time.Since(a.external.PollAt) < time.Second {
		return
	}
	a.external.PollAt = time.Now()
	for _, rec := range a.session.Mgr.Open() {
		if rec.External {
			a.ensureExternal(rec.ID)
		}
	}
}

// pruneMissingExternal 启动时把文件已丢失的外部控制台移出所有工作区（保留元数据）。
func (a *root) pruneMissingExternal() {
	if a.store == nil {
		return
	}
	for _, p := range a.store.List() {
		for _, rec := range a.store.ListConsoles(p.ID) {
			if rec.External && !app.StatExternalSQL(rec.FilePath).Exists {
				_ = a.store.CloseConsoleEverywhere(rec.ID)
			}
		}
	}
}

// OpenSQLFiles 把命令行传入的 .sql 文件按拖入流程打开。
func (a *root) OpenSQLFiles(paths []string) {
	a.handleDroppedFiles(paths)
}

// FocusWindow 把主窗口带到前台（第二个实例启动时用）。
func (a *root) FocusWindow() {
	if a.hasWindow() {
		a.win.Focus()
	}
}

// handleDroppedFiles 处理拖入的 .sql：已绑定路径直接激活，其余弹数据源选择。
func (a *root) handleDroppedFiles(paths []string) {
	if a.store == nil || a.consoleMgr() == nil {
		return
	}
	seen := map[string]bool{}
	var activate []app.ConsoleRecord
	var pending []string
	for _, raw := range paths {
		norm, err := app.CheckExternalSQL(raw)
		if err != nil {
			a.external.Msg = filepath.Base(raw) + "：" + err.Error()
			continue
		}
		if seen[norm] {
			continue
		}
		seen[norm] = true
		if rec, ok := a.store.GetConsoleByFilePath(norm); ok {
			activate = append(activate, rec)
			continue
		}
		pending = append(pending, norm)
	}
	for _, rec := range activate {
		a.activateExternalRecord(rec)
	}
	if len(pending) > 0 {
		// 文件管理器拖入后窗口可能不在最前：先把主窗口带到前台，方便直接选数据源。
		if a.hasWindow() {
			a.win.Focus()
		}
		a.external.PickPaths = pending
		a.external.PickOpen = true
	}
}

// pickOpenSQLFiles 弹文件选择框（顶栏入口），复用拖入流程。
func (a *root) pickOpenSQLFiles() {
	win := a.win
	if win == nil {
		return
	}
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: win,
			Title:  locales.TopOpenSQLFile(),
			Filters: []mygo.FileFilter{
				{Name: "SQL", Extensions: []string{"sql"}},
			},
		})
		if err != nil || len(paths) == 0 {
			return
		}
		a.safeUpdate(win, func() { a.handleDroppedFiles(paths) })
	}()
}

// addExternalMember 把外部控制台加入当前工作区（不激活）。
func (a *root) addExternalMember(id string) {
	m := a.consoleMgr()
	if m == nil {
		return
	}
	if ws, err := m.EnsureWorkspace(); err == nil {
		_ = a.store.AddWorkspaceMember(ws.ID, id)
	}
}

// activateExternalRecord 打开已存在的绑定：加入当前工作区并激活。
func (a *root) activateExternalRecord(rec app.ConsoleRecord) {
	if rec.External {
		a.initExternal(rec.ID, rec.FilePath)
	}
	if !a.activateConsole(rec.ID) {
		a.external.Msg = locales.ExtOpenFailed(rec.Name)
	}
}

// bindExternal 把待打开的文件绑定到数据源并逐个打开。
func (a *root) bindExternal(connID string) {
	if a.store == nil {
		return
	}
	var last string
	for _, path := range a.external.PickPaths {
		if rec, ok := a.store.GetConsoleByFilePath(path); ok {
			last = rec.ID
			continue
		}
		rec, err := a.store.CreateExternalConsole(connID, filepath.Base(path), path)
		if err != nil {
			a.external.Msg = locales.ExtBindFailed(err.Error())
			continue
		}
		a.initExternal(rec.ID, path)
		a.addExternalMember(rec.ID)
		app.LogInfo("external", "bind sql file", "console", rec.ID, "conn", connID, "path", path)
		last = rec.ID
	}
	a.external.PickOpen = false
	a.external.PickPaths = nil
	if last != "" {
		if !a.activateConsole(last) {
			a.external.Msg = locales.ExtOpenTitle()
		}
	}
}

// externalBanner 在编辑器上方显示外部文件冲突/缺失。
func (a *root) externalBanner() {
	rec, st, ok := a.activeExternal()
	if !ok || (!st.conflict && !st.missing) {
		return
	}
	_ = rec

	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		msg := locales.ExtChangedPaused()
		col := s.Palette.Danger
		if st.missing {
			msg = locales.ExtDeletedPaused()
		} else if !st.conflict {
			msg = ""
		}
		if msg != "" {
			ui.Text(msg).Style(s.FontSize(12), s.TextColor(col), s.SingleLine(true))
		}
		ui.Spacer()
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if st.missing {
			ui.Button(locales.ExtRecreate()).OnClick(func() {
				a.recreateExternal()
			})
		} else {
			ui.Button(locales.ExtReload()).OnClick(func() {
				a.reloadExternal()
			})
			ui.Button(locales.ExtKeepLocal()).OnClick(func() {
				a.keepLocalExternal()
			})
		}
		ui.Button(locales.ExtSaveAs()).OnClick(func() {
			a.pickExternalSaveAs()
		})
	})
}

// externalResolveModal 在执行/保存被外部改动挡住时弹出。
func (a *root) externalResolveModal() {
	rec, st, ok := a.activeExternal()
	if !ok {
		return
	}
	// TODO(mygo 1.0): legacyModal takes a signal in 1.0, not a pointer: keep a.external.ResolveOpen in a *ui.Signal and pass it
	// TODO(mygo 1.0): legacyModal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	legacyModal(&a.external.ResolveOpen, func() {
		ui.Text(locales.ExtChangedTitle()).Style(s.FontWeight(s.Bold))
		ui.Text(rec.FilePath).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(s.Palette.
			TextMuted), s.SingleLine(true)).Tooltip(rec.FilePath)
		ui.Text(locales.ExtChangedHint()).
			Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		ui.Spacer()
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			// TODO(mygo 1.0): this handler changes a.external.ResolveOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.CommonCancel()).OnClick(func() {
				a.external.ResolveOpen = false
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if st.missing {
				ui.PrimaryButton(locales.ExtSaveAs()).OnClick(func() {
					a.external.ResolveOpen = false
					a.pickExternalSaveAs()
				})
				ui.Button(locales.ExtRecreate()).OnClick(func() {
					a.external.ResolveOpen = false
					a.recreateExternal()
				})
				return
			}
			ui.Button(locales.ExtReload()).OnClick(func() {
				a.external.ResolveOpen = false
				a.reloadExternal()
			})
			ui.Button(locales.ExtKeepLocal()).OnClick(func() {
				a.external.ResolveOpen = false
				a.keepLocalExternal()
			})
			ui.PrimaryButton(locales.ExtSaveAs()).OnClick(func() {
				a.external.ResolveOpen = false
				a.pickExternalSaveAs()
			})
		})
	}).Style(s.Width(620), s.Height(240))
}

// externalPickerModal 让拖入的新文件选择数据源。
func (a *root) externalPickerModal() {
	// TODO(mygo 1.0): legacyModal takes a signal in 1.0, not a pointer: keep a.external.PickOpen in a *ui.Signal and pass it
	// TODO(mygo 1.0): legacyModal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	legacyModal(&a.external.PickOpen, func() {
		ui.Text(locales.ExtChooseDatasource()).Style(s.FontWeight(s.Bold))
		names := make([]string, 0, len(a.external.PickPaths))
		for _, p := range a.external.PickPaths {
			names = append(names, filepath.Base(p))
		}
		ui.Text(locales.ExtBindTo(strings.Join(names, locales.ListSeparator()))).Style(s.FontSize(12), s.TextColor(s.Palette.
			TextMuted), s.SingleLine(true)).Tooltip(strings.Join(a.external.PickPaths, "\n"))
		ui.ScrollView().Style(s.Height(220)).Children(func() {
			if a.store == nil {
				return
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(a.store.List()) == 0 {
				ui.Text(locales.ExtNoDatasources()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			}
			for _, p := range a.store.List() {
				sideNavRow(kindLabel(p.Kind)+" · "+p.Name, connKindIcon(p.Kind), connKindColor(p.Kind), false).OnClick(func() {
					a.bindExternal(p.ID)
				})
			}
		})
		ui.Spacer()
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			// TODO(mygo 1.0): this handler changes a.external.PickOpen, a.external.PickPaths, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.CommonCancel()).OnClick(func() {
				a.external.PickOpen = false
				a.external.PickPaths = nil
			})
		})
	}).Style(s.Width(520), s.Height(340))
}

// pickExternalSaveAs 弹保存框，把当前缓冲写到新文件并改绑控制台。
func (a *root) pickExternalSaveAs() {
	rec, _, ok := a.activeExternal()
	if !ok || a.headless() {
		return
	}
	path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Parent:      a.win,
		Title:       locales.ExtSaveSQLAs(),
		DefaultPath: filepath.Base(rec.FilePath),
		Filters:     []mygo.FileFilter{{Name: "SQL", Extensions: []string{"sql"}}},
	})
	if err != nil || path == "" {
		return
	}
	if filepath.Ext(path) == "" {
		path += ".sql"
	}
	if err := a.rebindExternal(rec.ID, path); err != nil {
		a.external.Msg = locales.ExtSaveAsFailed(err.Error())
		return
	}
	app.LogInfo("external", "save as", "console", rec.ID, "path", path)
	a.external.Msg = locales.ExtSavedAs(path)
}

// rebindExternal 把缓冲写到 newPath 并把控制台改绑过去（测试直接调用）。
func (a *root) rebindExternal(id, newPath string) error {
	norm, err := app.NormalizeExternalPath(newPath)
	if err != nil {
		return err
	}
	if other, ok := a.store.GetConsoleByFilePath(norm); ok && other.ID != id {
		return errors.New(locales.ExtBoundTo(other.Name))
	}
	text := a.localText(id)
	if err := app.WriteExternalSQL(norm, text); err != nil {
		return err
	}
	if err := a.store.RebindConsoleFile(id, norm, filepath.Base(norm)); err != nil {
		return err
	}
	m := a.consoleMgr()
	if m != nil {
		m.SetExternalText(id, text)
		m.SetSavePaused(id, false)
	}
	st := a.externalState(id)
	st.path = norm
	st.lastDisk = text
	st.known, st.conflict, st.missing = true, false, false
	fs := app.StatExternalSQL(norm)
	st.mod, st.size = fs.ModTime, fs.Size
	return nil
}

// reloadExternal 用磁盘内容替换本地缓冲。
func (a *root) reloadExternal() {
	rec, st, ok := a.activeExternal()
	if !ok {
		return
	}
	text, err := app.ReadExternalSQL(rec.FilePath)
	if err != nil {
		st.missing = true
		a.external.Msg = locales.ExtReadFailed(err.Error())
		return
	}
	m := a.consoleMgr()
	if m != nil {
		m.SetExternalText(rec.ID, text)
		m.SetSavePaused(rec.ID, false)
	}
	st.lastDisk = text
	st.known, st.conflict, st.missing = true, false, false
	fs := app.StatExternalSQL(rec.FilePath)
	st.mod, st.size = fs.ModTime, fs.Size
	a.code.SetActive(rec.ID, text)
	a.tabs.LastVer[rec.ID] = a.code.Version()
}

// requestReloadConsole 从磁盘重新加载一个控制台；本地有未保存改动时先确认。
func (a *root) requestReloadConsole(id string) {
	if _, ok := a.store.GetConsole(id); !ok {
		return
	}
	if m := a.consoleMgr(); m != nil && m.Dirty(id) {
		m.SetSavePaused(id, true)
		a.modal.ReloadPausedID = id
		a.modal.ReloadConsoleID = id
		a.modal.ReloadConfirmOpen = true
		return
	}
	a.reloadConsoleFromDisk(id)
}

// reloadConsoleFromDisk 用磁盘上的正文替换控制台缓冲（丢弃当前改动）。
func (a *root) reloadConsoleFromDisk(id string) {
	rec, ok := a.store.GetConsole(id)
	if !ok {
		return
	}
	files := app.ConsoleFiles{Dir: a.store.ConsolesDir(), Store: a.store}
	text, err := files.Read(id)
	if err != nil {
		if rec.External {
			a.externalState(id).missing = true
		}
		a.toastError(locales.ConsoleReloadFailed(err.Error()))
		return
	}
	m := a.consoleMgr()
	if m == nil {
		return
	}
	m.SetDiskText(id, text)
	if rec.External {
		st := a.externalState(id)
		st.path = rec.FilePath
		st.lastDisk = text
		st.known, st.conflict, st.missing = true, false, false
		fs := app.StatExternalSQL(rec.FilePath)
		st.mod, st.size = fs.ModTime, fs.Size
	}
	if id == a.tabs.ActiveConsole {
		a.code.SetActive(id, text)
		a.tabs.LastVer[id] = a.code.Version()
		a.refreshStmtMarks()
	} else {
		a.code.Reload(id, text)
	}
	app.LogInfo("console", "reloaded from disk", "console", id, "path", files.Path(id))
}

// consoleReloadModal 是「重新加载」覆盖未保存改动前的确认。
func (a *root) consoleReloadModal() {
	if !a.modal.ReloadConfirmOpen {
		a.resumeReloadPause()
		return
	}
	id := a.modal.ReloadConsoleID
	rec, ok := a.store.GetConsole(id)
	if !ok {
		a.modal.ReloadConfirmOpen = false
		a.resumeReloadPause()
		return
	}
	// TODO(mygo 1.0): legacyModal takes a signal in 1.0, not a pointer: keep a.modal.ReloadConfirmOpen in a *ui.Signal and pass it
	// TODO(mygo 1.0): legacyModal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	legacyModal(&a.modal.ReloadConfirmOpen, func() {
		ui.Text(locales.ConsoleReloadTitle()).Style(s.FontWeight(s.Bold))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if rec.External {
			ui.Text(rec.FilePath).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(s.Palette.
				TextMuted), s.SingleLine(true)).Tooltip(rec.FilePath)
		}
		ui.Text(locales.ConsoleReloadBody()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		ui.Spacer()
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			// TODO(mygo 1.0): this handler changes a.modal.ReloadConfirmOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.CommonCancel()).OnClick(func() {
				a.modal.ReloadConfirmOpen = false
			})
			// TODO(mygo 1.0): this handler changes a.modal.ReloadPausedID, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.PrimaryButton(locales.ExtReload()).OnClick(func() {
				a.modal.ReloadConfirmOpen = false
				a.modal.ReloadPausedID = ""
				a.reloadConsoleFromDisk(id)
			})
		})
	}).Style(s.Width(560), s.Height(220))
}

// resumeReloadPause 在确认弹窗取消/关闭后恢复自动写盘；外部文件仍冲突或缺失时保持暂停。
func (a *root) resumeReloadPause() {
	id := a.modal.ReloadPausedID
	if id == "" {
		return
	}
	a.modal.ReloadPausedID = ""
	if st, ok := a.external.Files[id]; ok && (st.conflict || st.missing) {
		return
	}
	if m := a.consoleMgr(); m != nil {
		m.SetSavePaused(id, false)
	}
}

// keepLocalExternal 明确选择本地版本：恢复写盘并立即覆盖磁盘。
func (a *root) keepLocalExternal() {
	rec, st, ok := a.activeExternal()
	if !ok {
		return
	}
	m := a.consoleMgr()
	if m == nil {
		return
	}
	m.SetSavePaused(rec.ID, false)
	if err := m.FlushForce(rec.ID); err != nil {
		m.SetSavePaused(rec.ID, true)
		a.external.Msg = locales.ExtSaveFailed(err.Error())
		return
	}
	text := a.localText(rec.ID)
	st.lastDisk = text
	st.known, st.conflict, st.missing = true, false, false
	fs := app.StatExternalSQL(rec.FilePath)
	st.mod, st.size = fs.ModTime, fs.Size
}

// recreateExternal 文件丢失时按原路径重建（父目录必须存在）。
func (a *root) recreateExternal() {
	rec, st, ok := a.activeExternal()
	if !ok {
		return
	}
	text := a.localText(rec.ID)
	if err := app.WriteExternalSQL(rec.FilePath, text); err != nil {
		a.external.Msg = locales.ExtRecreateFailed(err.Error())
		return
	}
	m := a.consoleMgr()
	if m != nil {
		m.SetExternalText(rec.ID, text)
		m.SetSavePaused(rec.ID, false)
	}
	st.lastDisk = text
	st.known, st.conflict, st.missing = true, false, false
	fs := app.StatExternalSQL(rec.FilePath)
	st.mod, st.size = fs.ModTime, fs.Size
}

// externalHasLocalChanges 报告外部控制台是否有不能丢的本地内容（冲突，或缺失但脏）。
func (a *root) externalHasLocalChanges(id string) bool {
	if _, ok := a.externalRecord(id); !ok {
		return false
	}
	st := a.externalState(id)
	if st.conflict {
		return true
	}
	m := a.consoleMgr()
	return st.missing && m != nil && m.Dirty(id)
}

// firstBlockedExternal 返回第一个需要用户先处理的外部控制台（窗口关闭保护用）。
func (a *root) firstBlockedExternal() string {
	if a.session.Mgr == nil {
		return ""
	}
	for _, rec := range a.session.Mgr.Open() {
		if rec.External && a.externalHasLocalChanges(rec.ID) {
			return rec.ID
		}
	}
	return ""
}

// externalBlocked 报告活动外部控制台是否因冲突/缺失不能执行或保存。
func (a *root) externalBlocked() bool {
	_, st, ok := a.activeExternal()
	if !ok {
		return false
	}
	if !st.conflict && !st.missing {
		return false
	}
	a.external.ResolveOpen = true
	return true
}

// externalFlushFailed 处理外部控制台写盘失败：刷新状态并弹出冲突处理。
func (a *root) externalFlushFailed(err error) bool {
	rec, ok := a.externalRecord(a.tabs.ActiveConsole)
	if !ok {
		return false
	}
	a.ensureExternal(rec.ID)
	a.external.Msg = locales.ExtSaveFailed(err.Error())
	a.externalBlocked()
	return true
}

// externalAfterSave 写盘后刷新基线（自动保存的定时器不经过这里，轮询会自行对齐）。
func (a *root) externalAfterSave(id string) {
	if rec, ok := a.externalRecord(id); ok {
		st := a.externalState(id)
		fs := app.StatExternalSQL(rec.FilePath)
		if fs.Exists {
			st.lastDisk = a.localText(id)
			st.mod, st.size = fs.ModTime, fs.Size
			st.known, st.missing, st.conflict = true, false, false
		}
	}
}

// RemoveExternalState 丢弃某控制台的外部状态（删除控制台时用）。
func (a *root) removeExternalState(id string) {
	delete(a.external.Files, id)
}
