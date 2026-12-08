package ui

import (
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// exportProfilesTo 只把连接档案与文件夹树加密写到文件，不读 root；数据由 UI 线程传入。
func exportProfilesTo(path string, list []app.ConnProfile, folders []app.ConnFolder, passphrase string) (int, error) {
	n, err := app.ExportProfiles(path, list, folders, passphrase)
	if err == nil {
		app.LogInfo("export", "profiles", "path", path, "count", n)
	}
	return n, err
}

// importProfilesFrom 只解密文件并去重，不碰 root；existing 由 UI 线程传入。
func importProfilesFrom(path string, existing []app.ConnProfile, passphrase string) (app.ProfileImport, error) {
	imp, err := app.ImportProfiles(path, existing, passphrase)
	if err != nil {
		app.LogWarn("import", "profiles failed", "path", path, "err", err.Error())
		return app.ProfileImport{}, err
	}
	return imp, nil
}

// settingsDialogParent 优先用设置窗口作为文件对话框的父窗口：设置页发起的
// 导入/导出结束后主窗口不会抢焦点，弹窗也不会被主窗口挡住。
func (a *root) settingsDialogParent() *mygo.Window {
	if w, ok := a.settings.Win.(*mygo.Window); ok && w != nil {
		return w
	}
	return a.win
}

// refocusSettings 把设置窗口重新提到前面；调用方在某次 Update 回调里改状态，
// 该窗口会在回调结束后自然重画。
func (a *root) refocusSettings() {
	if w := a.settings.Win; w != nil {
		w.Focus()
	}
}

// applyImportedProfiles 在 UI 线程重建文件夹树并写进连接库，最后刷新对象树。
// 同路径文件夹合并到已有文件夹，连接按旧 ID → 新 ID 重新指向；找不到的回到根级。
func (a *root) applyImportedProfiles(imp app.ProfileImport) int {
	if a.store == nil {
		return 0
	}
	idMap := make(map[string]string, len(imp.Folders))
	folders := 0
	for _, f := range imp.Folders {
		parent := ""
		if f.ParentID != "" {
			if id, ok := idMap[f.ParentID]; ok {
				parent = id
			}
		}
		if existing, ok := a.store.FolderByName(parent, f.Name); ok {
			idMap[f.ID] = existing.ID
			continue
		}
		nf, err := a.store.AddFolder(f.Name, parent)
		if err != nil {
			app.LogWarn("import", "add folder failed", "name", f.Name, "err", err.Error())
			continue
		}
		idMap[f.ID] = nf.ID
		folders++
	}
	n := 0
	for _, p := range imp.Conns {
		if p.FolderID != "" {
			if id, ok := idMap[p.FolderID]; ok {
				p.FolderID = id
			} else {
				p.FolderID = ""
			}
		}
		if err := a.store.Add(p); err != nil {
			app.LogWarn("import", "add failed", "name", p.Name, "err", err.Error())
			continue
		}
		n++
	}
	a.reloadTree()
	app.LogInfo("import", "profiles", "count", n, "folders", folders)
	return n
}

// bundleFilter 是文件选择框里的 DB-G 过滤项。
var bundleFilter = []mygo.FileFilter{{Name: "DB-G", Extensions: []string{"dbg"}}}

// openBundleExport 打开导出口令弹窗；口令确认后才弹保存框。
func (a *root) openBundleExport() {
	if a.store == nil {
		a.toastError(locales.ConnStoreUnavailable())
		return
	}
	a.modal.BundleMode = "export"
	a.modal.BundlePath = ""
	a.modal.BundlePass = ""
	a.modal.BundleShow = false
	a.modal.BundleErr = ""
	a.modal.BundleOpen = true
	a.bumpSettings()
}

// startBundleImport 先选文件，再弹口令框。
func (a *root) startBundleImport() {
	win := a.settingsDialogParent()
	if win == nil {
		return
	}
	if a.store == nil {
		a.toastError(locales.ConnStoreUnavailable())
		return
	}
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: win, Title: locales.BundleImportTitle(), Filters: bundleFilter,
		})
		if err != nil || len(paths) == 0 {
			a.safeUpdate(win, func() { a.refocusSettings() })
			return
		}
		a.safeUpdate(win, func() {
			a.modal.BundleOpen = true
			a.modal.BundleMode = "import"
			a.modal.BundlePath = paths[0]
			a.modal.BundlePass = ""
			a.modal.BundleShow = false
			a.modal.BundleErr = ""
			a.bumpSettings()
			a.refocusSettings()
		})
	}()
}

// confirmBundleExport 用口令加密导出；保存文件名按导出时刻生成。
func (a *root) confirmBundleExport(passphrase string) {
	win := a.settingsDialogParent()
	if win == nil || a.store == nil {
		return
	}
	list := a.store.List()
	folders := a.store.Folders()
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent:      win,
			Title:       locales.BundleExportTitle(),
			DefaultPath: app.BundleFileName(time.Now()),
			Filters:     bundleFilter,
		})
		if err != nil || path == "" {
			a.safeUpdate(win, func() { a.refocusSettings() })
			return
		}
		n, err := exportProfilesTo(path, list, folders, passphrase)
		a.safeUpdate(win, func() {
			if err != nil {
				a.reportSettingsResult("profiles", locales.ProfileExportFailed(err.Error()), true)
			} else {
				a.reportSettingsResult("profiles", locales.ProfileExported(n, path), false)
			}
			a.refocusSettings()
		})
	}()
}

// confirmBundleImport 用口令解密导入。
func (a *root) confirmBundleImport(path, passphrase string) {
	win := a.settingsDialogParent()
	if win == nil || a.store == nil {
		return
	}
	existing := a.store.List()
	go func() {
		imp, err := importProfilesFrom(path, existing, passphrase)
		a.safeUpdate(win, func() {
			if err != nil {
				a.reportSettingsResult("profiles", locales.ProfileImportFailed(err.Error()), true)
				a.refocusSettings()
				return
			}
			n := a.applyImportedProfiles(imp)
			msg := locales.ProfileImported(n)
			if imp.Skipped > 0 {
				msg = locales.ProfileImportedSkipped(n, imp.Skipped)
			}
			a.reportSettingsResult("profiles", msg, false)
			a.refocusSettings()
		})
	}()
}

// bundlePassModal 输入 AES 口令；导出与导入共用同一个弹窗。
func (a *root) bundlePassModal() {
	c := ui.Current()
	if !a.modal.BundleOpen {
		return
	}
	t := c.Theme()
	title, hint, action := locales.BundleExportTitle(), locales.BundlePassHint(), locales.BundleExportAction()
	if a.modal.BundleMode == "import" {
		title, hint, action = locales.BundleImportTitle(), locales.BundleImportPassHint(), locales.BundleImportAction()
	}
	submit := func() {
		if a.modal.BundlePass == "" {
			a.modal.BundleErr = locales.BundlePassEmpty()
			a.bumpSettings()
			return
		}
		mode, path, pass := a.modal.BundleMode, a.modal.BundlePath, a.modal.BundlePass
		a.modal.BundleOpen = false
		a.modal.BundlePass, a.modal.BundleShow, a.modal.BundleErr = "", false, ""
		a.bumpSettings()
		if mode == "import" {
			a.confirmBundleImport(path, pass)
			return
		}
		a.confirmBundleExport(pass)
	}
	// TODO(mygo 1.0): legacyModal takes a signal in 1.0, not a pointer: keep a.modal.BundleOpen in a *ui.Signal and pass it
	// TODO(mygo 1.0): legacyModal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	m := legacyModal(&a.modal.BundleOpen, func() {
		ui.Text(title).Style(s.FontWeight(s.Bold))
		ui.Text(hint).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		// 标题与描述之后留白，再把口令框放回正常单行高度。
		// TODO(mygo 1.0): .Height(t.Space(3)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(s.Height(t.Space(3)))
		// TODO(mygo 1.0): .Height(t.Space(8)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(s.Height(t.Space(8))).Children(func() {
			pf := passwordField(&a.modal.BundlePass, &a.modal.BundleShow, controlRadius(), locales.BundlePassPlaceholder(), locales.BundlePassLabel(), nil)
			pf.AutoFocus()
			pf.OnTextKey(func(k ui.TextKey) bool {
				if k.Key == ui.KeyEnter && k.Mods == 0 {
					submit()
					return true
				}
				return false
			})
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.modal.BundleErr != "" {
			ui.Text(a.modal.BundleErr).Style(s.FontSize(11), s.TextColor(s.Palette.Danger), s.SingleLine(true))
		}
		ui.Spacer()
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			// TODO(mygo 1.0): this handler changes a.modal.BundleOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.CommonCancel()).OnClick(func() {
				a.modal.BundleOpen = false
				a.bumpSettings()
			})
			ui.PrimaryButton(action).OnClick(func() {
				submit()
			})
		})
	}).Style(s.Width(560), s.Height(260))
	// TODO(mygo 1.0): Dismissed() is gone: overlays close by their open signal
	if legacyDismissed(m) {
		a.modal.BundlePass, a.modal.BundleShow, a.modal.BundleErr = "", false, ""
	}
}

// pickImportDataGrip 选择 DataGrip 项目的 .idea 目录，解析后导入数据源与 SQL 控制台。
func (a *root) pickImportDataGrip() {
	win := a.settingsDialogParent()
	if win == nil {
		return
	}
	if a.store == nil {
		a.toastError(locales.ConnStoreUnavailable())
		return
	}
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:    win,
			Title:     locales.DataGripPickTitle(),
			Directory: true,
		})
		if err != nil || len(paths) == 0 {
			a.safeUpdate(win, func() { a.refocusSettings() })
			return
		}
		dir := paths[0]
		plan, err := app.ParseDataGripProject(dir)
		a.safeUpdate(win, func() {
			if err != nil {
				a.reportSettingsResult("profiles", locales.ProfileImportFailed(err.Error()), true)
				a.refocusSettings()
				return
			}
			rep := plan.Apply(a.store, a.consoleMgr())
			a.reloadTree()
			a.reportSettingsResult("profiles", dataGripReportText(rep), false)
			a.refocusSettings()
			app.LogInfo("import", "datagrip", "path", dir,
				"sources", rep.Added, "consoles", rep.Consoles, "duplicates", rep.Duplicates)
		})
	}()
}

// dataGripReportText 汇总导入结果；计数为 0 的项不展示。
func dataGripReportText(rep app.DataGripReport) string {
	parts := []string{locales.DataGripImported(rep.Added, rep.Consoles, rep.Duplicates)}
	if rep.ConsolesSkipped > 0 {
		parts = append(parts, locales.DataGripConsoleSkipped(rep.ConsolesSkipped))
	}
	if rep.Unsupported > 0 {
		bad := locales.DataGripUnsupportedCount(rep.Unsupported)
		if len(rep.UnsupportedDetails) > 0 {
			bad += "：" + strings.Join(rep.UnsupportedDetails, "，")
		}
		parts = append(parts, bad)
	}
	if rep.MissingPassword > 0 {
		parts = append(parts, locales.DataGripMissingPassword(rep.MissingPassword))
	}
	return strings.Join(parts, " · ")
}

// pickImportDBeaver 选择 DBeaver 工作区目录，导入文件夹、数据源与可解密的口令。
func (a *root) pickImportDBeaver() {
	win := a.settingsDialogParent()
	if win == nil {
		return
	}
	if a.store == nil {
		a.toastError(locales.ConnStoreUnavailable())
		return
	}
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:    win,
			Title:     locales.DbeaverPickTitle(),
			Directory: true,
		})
		if err != nil || len(paths) == 0 {
			a.safeUpdate(win, func() { a.refocusSettings() })
			return
		}
		dir := paths[0]
		plan, err := app.ParseDBeaverWorkspace(dir)
		a.safeUpdate(win, func() {
			if err != nil {
				a.reportSettingsResult("profiles", locales.ProfileImportFailed(err.Error()), true)
				a.refocusSettings()
				return
			}
			rep := plan.Apply(a.store)
			a.reloadTree()
			a.reportSettingsResult("profiles", dbeaverReportText(rep), false)
			a.refocusSettings()
			app.LogInfo("import", "dbeaver", "path", dir,
				"sources", rep.Added, "duplicates", rep.Duplicates,
				"unsupported", rep.Unsupported, "warnings", len(rep.Warnings))
		})
	}()
}

// dbeaverReportText 汇总导入结果；未支持的驱动与提示保留具体名称，便于排查。
func dbeaverReportText(rep app.DBeaverReport) string {
	parts := []string{locales.DbeaverImported(rep.Added, rep.Duplicates)}
	if rep.Unsupported > 0 {
		bad := locales.DbeaverUnsupportedCount(rep.Unsupported)
		if len(rep.UnsupportedDetails) > 0 {
			bad += "：" + strings.Join(rep.UnsupportedDetails, "，")
		}
		parts = append(parts, bad)
	}
	if rep.MissingPassword > 0 {
		parts = append(parts, locales.DbeaverMissingPassword(rep.MissingPassword))
	}
	if len(rep.Warnings) > 0 {
		parts = append(parts, locales.DbeaverWarnings(len(rep.Warnings))+"："+strings.Join(rep.Warnings, "，"))
	}
	return strings.Join(parts, " · ")
}

// profilesSection 渲染设置窗口里的数据源导入/导出。
func (a *root) profilesSection() {
	cr := controlRadius()
	ui.Text(locales.SettingsProfiles()).Style(s.FontWeight(s.Bold))
	ui.Row().Style(s.Gap(6)).Children(func() {
		ui.Button(locales.ProfileExportButton()).Style(s.Radius(cr)).OnClick(func() {
			a.openBundleExport()
		})
		ui.Button(locales.ProfileImportMenu()).Style(s.Radius(cr)).Menu(func(menu *ui.Menu) {
			menu.Item(locales.ImportDBG()).OnClick(func() {
				a.startBundleImport()
			})
			menu.Item(locales.ImportDataGrip()).OnClick(func() {
				a.pickImportDataGrip()
			})
			menu.Item(locales.ImportDBeaver()).OnClick(func() {
				a.pickImportDBeaver()
			})
		})
	})
	a.settingsNoticeLine("profiles")
}
