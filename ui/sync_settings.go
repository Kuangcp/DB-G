package ui

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
	"db-g/sync"
)

// syncSection 是设置窗口的「同步」分区。
func (a *root) syncSection() {
	c := ui.Current()
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(locales.SyncTitle()).Style(s.FontWeight(s.Bold))
		ui.Spacer()
		ui.Text(locales.SyncHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	})

	ui.Text(locales.SyncRepo()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.gitSync.Prefs.RepoURL in a *ui.Signal and pass it
	// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if legacyChanged(ui.TextInput(ptrSignal(&a.gitSync.Prefs.RepoURL)).
		Placeholder("git@github.com:me/db-g-sync.git").
		Label(locales.SyncRepoLabel())) {
		a.saveSyncPrefs()
	}
	ui.Row().Style(s.Gap(8)).Children(func() {
		ui.Column().Style(s.Grow(1), s.Gap(4)).Children(func() {
			ui.Text(locales.SyncBranch()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.gitSync.Prefs.Branch in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if legacyChanged(ui.TextInput(ptrSignal(&a.gitSync.Prefs.Branch)).
				Placeholder("main").
				Label(locales.SyncBranchLabel())) {
				a.saveSyncPrefs()
			}
		})
		ui.Column().Style(s.Grow(2), s.Gap(4)).Children(func() {
			ui.Text(locales.SyncSSHKey()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.gitSync.Prefs.SSHKeyPath in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if legacyChanged(ui.TextInput(ptrSignal(&a.gitSync.Prefs.SSHKeyPath)).
				Placeholder("~/.ssh/id_ed25519").
				Label(locales.SyncSSHKeyLabel())) {
				a.saveSyncPrefs()
			}
		})
	})
	workTree := app.SyncWorkTree(a.gitSync.PrefsPath)
	ui.Text(locales.SyncDir(workTree)).Style(s.FontSize(11), s.TextColor(s.Palette.
		TextMuted), s.SingleLine(true)).Tooltip(locales.SyncDirHint())
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if _, err := os.Stat(filepath.Join(workTree, ".git")); err != nil {
		ui.Text(locales.SyncFirstPullHint()).
			Style(s.FontSize(11), s.TextColor(s.Palette.Warning))
	} else {
		ui.Text(locales.SyncPullOverwriteHint()).
			Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	}

	ui.Divider()
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(locales.SyncKey()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.gitSync.KeySet {
			ui.Text(locales.SyncKeyConfigured()).Style(s.FontSize(12), s.TextColor(s.Palette.Success))
			if a.gitSync.KeyKCV != "" {
				ui.Text("KCV "+a.gitSync.KeyKCV).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
			}
		} else {
			ui.Text(locales.SyncKeyMissing()).Style(s.FontSize(12), s.TextColor(s.Palette.Warning))
		}
		ui.Spacer()
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.gitSync.KeySet {
			// TODO(mygo 1.0): this handler changes a.gitSync.Result, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.SyncCopyKey()).OnClick(func() {
				if key, ok := app.LoadSyncKey(a.gitSync.PrefsPath); ok {
					c.WriteClipboard(sync.KeyString(key))
					a.gitSync.Result = locales.SyncKeyCopied()
				}
			})
			ui.Button(locales.SyncImportKey()).OnClick(func() {
				a.openSyncKeyModal(false)
			})
			// TODO(mygo 1.0): this handler changes a.gitSync.Warn, a.gitSync.KeySet, a.gitSync.KeyKCV, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.SyncClear()).OnClick(func() {
				if err := app.ClearSyncKey(a.gitSync.PrefsPath); err != nil {
					a.gitSync.Warn = locales.SyncClearKeyFailed(err.Error())
				} else {
					a.gitSync.KeySet, a.gitSync.KeyKCV = false, ""
					a.gitSync.Result = locales.SyncKeyCleared()
				}
			})
		} else {
			ui.Button(locales.SyncImportKey()).OnClick(func() {
				a.openSyncKeyModal(false)
			})
			ui.PrimaryButton(locales.SyncGenerateKey()).OnClick(func() {
				a.generateSyncKey()
			})
		}
	})
	ui.Text(locales.SyncKeyAdvice()).
		Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	ui.Text(locales.SyncKeyLocalHint()).
		Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))

	ui.Divider()
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.PrimaryButton(locales.SyncPull()).Disabled(a.gitSync.Busy || strings.TrimSpace(a.gitSync.Prefs.RepoURL) == "").
			OnClick(func() {
				a.startSync("pull")
			})
		ui.Button(locales.SyncCommitPush()).Disabled(a.gitSync.Busy || strings.TrimSpace(a.gitSync.Prefs.RepoURL) == "").
			OnClick(func() {
				a.startSync("push")
			})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.gitSync.Busy {
			ui.Spinner()
			ui.Text(locales.SyncRunning()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		}
		ui.Spacer()
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.gitSync.Prefs.LastSyncAt > 0 {
			ui.Text(locales.SyncLast(time.UnixMilli(a.gitSync.Prefs.LastSyncAt).Format("01-02 15:04"))).
				Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		}
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if a.gitSync.Result != "" {
		ui.Text(a.gitSync.Result).Style(s.FontSize(11), s.TextColor(s.Palette.Success), s.SingleLine(true)).Tooltip(a.gitSync.Result)
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if a.gitSync.Warn != "" {
		ui.Text(a.gitSync.Warn).Style(s.FontSize(11), s.TextColor(s.Palette.Danger), s.SingleLine(true)).Tooltip(a.gitSync.Warn)
	}
	ui.Text(locales.SyncTransportHint()).
		Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
}

func (a *root) saveSyncPrefs() {
	prefs := a.gitSync.Prefs
	if strings.TrimSpace(prefs.Branch) == "" {
		prefs.Branch = "main"
	}
	if err := app.SaveSyncPrefs(a.gitSync.PrefsPath, prefs); err != nil {
		a.gitSync.Warn = locales.SyncSaveFailed(err.Error())
	}
}

func (a *root) syncService() *app.SyncService {
	return app.NewSyncService(a.store, a.gitSync.PrefsPath)
}

// reloadSyncPrefs 把磁盘上的同步配置读回内存（保留 KCV/已确认指纹等后台写入的字段）。
func (a *root) reloadSyncPrefs() {
	prefs, warn := app.LoadSyncPrefs(a.gitSync.PrefsPath)
	a.gitSync.Prefs = prefs
	if warn != "" {
		a.gitSync.Warn = warn
	}
	if key, ok := app.LoadSyncKey(a.gitSync.PrefsPath); ok {
		a.gitSync.KeySet = true
		a.gitSync.KeyKCV = sync.KCV(key)
	} else {
		a.gitSync.KeySet, a.gitSync.KeyKCV = false, ""
	}
}

// startSync 在后台执行拉取/提交；结果为 NeedsKey/Findings 时转成弹窗。
func (a *root) startSync(kind string) {
	if a.gitSync.Busy {
		return
	}
	if strings.TrimSpace(a.gitSync.Prefs.RepoURL) == "" {
		a.gitSync.Warn = locales.SyncRepoRequired()
		return
	}
	a.saveSyncPrefs()
	if err := a.flushActive(); err != nil {
		a.gitSync.Warn = locales.SyncSaveConsoleFailed(err.Error())
		return
	}
	if m := a.consoleMgr(); m != nil {
		m.FlushAll()
	}
	a.gitSync.Busy = true
	a.gitSync.PendingKind = kind
	a.updateSettingsWindow()
	a.gitSync.Warn, a.gitSync.Result = "", locales.SyncRunning()
	svc := a.syncService()
	run := func() app.SyncOutcome {
		ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
		defer cancel()
		return svc.Run(ctx, kind)
	}
	var res app.SyncOutcome
	a.runBackground(func() {
		res = run()
	}, func() {
		a.finishSync(res)
	})
}

func (a *root) finishSync(res app.SyncOutcome) {
	a.gitSync.Busy = false
	defer a.updateSettingsWindow()
	a.gitSync.Result = res.Message
	a.reloadSyncPrefs()
	switch {
	case res.NeedsKey:
		a.gitSync.KeyRepoKCV = res.RepoKCV
		a.openSyncKeyModal(res.RepoHasKCV)
	case len(res.Findings) > 0:
		a.gitSync.Findings = res.Findings
		a.gitSync.FindingsOpen = true
	case res.OK:
		a.gitSync.Warn = ""
		a.gitSync.PendingKind = ""
		if res.Applied {
			a.refreshAfterSync()
		}
	default:
		a.gitSync.Warn = res.Message
		a.gitSync.PendingKind = ""
	}
}

// refreshAfterSync 丢弃旧会话与编辑器缓存，按新 store 重新加载活动工作区/控制台。
func (a *root) refreshAfterSync() {
	a.closeAllSessions()
	a.session.Err = map[string]string{}
	for _, id := range append([]string(nil), a.tabs.TempOrder...) {
		a.closeTempTab(id)
	}
	for _, id := range append([]string(nil), a.tabs.TempOrder...) {
		if a.monitorByID(id) != nil {
			a.closeMonitorTabID(id)
		}
	}
	a.reloadTree()
	a.session.Catalog = newCatalogCache()
	if m := a.consoleMgr(); m != nil {
		m.ResetForSync()
	}
	a.clearEditorConsole()
	a.tabs.LastVer = map[string]uint64{}
	a.tabs.RunsByConsole = nil
	a.tabs.StmtRuns, a.tabs.ActiveStmt = nil, 0
	a.selConn, a.selObj, a.hasSelObj = app.ConnProfile{}, engine.DBObject{}, false
	if m := a.consoleMgr(); m != nil {
		if rec, ok := m.Active(); ok {
			a.activateConsole(rec.ID)
		}
	}
}

func (a *root) openSyncKeyModal(importOnly bool) {
	a.gitSync.KeyOpen = true
	a.bumpSettings()
	a.bumpTabs()
	a.gitSync.KeyImportOnly = importOnly
	a.gitSync.KeyInput = ""
	a.gitSync.KeyErr = ""
}

func (a *root) generateSyncKey() {
	a.saveSyncPrefs()
	key, err := sync.NewKey()
	if err != nil {
		a.gitSync.Warn = locales.SyncGenKeyFailed(err.Error())
		return
	}
	if err := a.syncService().SaveKey(key); err != nil {
		a.gitSync.Warn = locales.SyncSaveKeyFailed(err.Error())
		return
	}
	a.gitSync.KeySet = true
	a.gitSync.KeyKCV = sync.KCV(key)
	a.gitSync.KeyOpen = false
	a.bumpSettings()
	a.bumpTabs()
	a.reloadSyncPrefs()
	a.updateSettingsWindow()
	a.gitSync.Result = locales.SyncKeyGenerated()
	a.rerunSync()
}

func (a *root) importSyncKey() {
	a.saveSyncPrefs()
	key, err := sync.ParseKeyString(a.gitSync.KeyInput)
	if err != nil {
		a.gitSync.KeyErr = err.Error()
		return
	}
	if a.gitSync.KeyRepoKCV != "" && !sync.KCVEqual(sync.KCV(key), a.gitSync.KeyRepoKCV) {
		a.gitSync.KeyErr = locales.SyncKeyKCVBad()
		return
	}
	if err := a.syncService().SaveKey(key); err != nil {
		a.gitSync.KeyErr = locales.SyncSaveKeyFailed(err.Error())
		return
	}
	a.gitSync.KeySet = true
	a.gitSync.KeyKCV = sync.KCV(key)
	a.gitSync.KeyOpen = false
	a.bumpSettings()
	a.bumpTabs()
	a.gitSync.KeyInput = ""
	a.reloadSyncPrefs()
	a.updateSettingsWindow()
	a.gitSync.Result = locales.SyncKeyImported()
	a.rerunSync()
}

func (a *root) rerunSync() {
	kind := a.gitSync.PendingKind
	if kind == "" {
		return
	}
	a.gitSync.PendingKind = ""
	a.startSync(kind)
}

// syncKeyModal 是缺失/导入同步密钥时的弹窗。
func (a *root) syncKeyModal() {
	if !a.gitSync.KeyOpen {
		return
	}

	// TODO(mygo 1.0): legacyModal takes a signal in 1.0, not a pointer: keep a.gitSync.KeyOpen in a *ui.Signal and pass it
	// TODO(mygo 1.0): legacyModal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	m := legacyModal(&a.gitSync.KeyOpen, func() {
		ui.Text(locales.SyncKeyTitle()).Style(s.FontWeight(s.Bold))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.gitSync.KeyImportOnly {
			ui.Text(locales.SyncKeyRemoteHasData()).
				Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		} else {
			ui.Text(locales.SyncKeyRemoteEmpty()).
				Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.gitSync.KeyRepoKCV != "" {
			ui.Text(locales.SyncRepoKCV(a.gitSync.KeyRepoKCV)).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		}
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.gitSync.KeyInput in a *ui.Signal and pass it
		ui.TextInput(ptrSignal(&a.gitSync.KeyInput)).
			Placeholder(locales.SyncKeyPlaceholder()).
			Password(true).
			OnTextKey(func(k ui.TextKey) bool {
				if k.Key == ui.KeyEnter && k.Mods == 0 {
					a.importSyncKey()
					return true
				}
				return false
			}).Label(locales.SyncKeyTitle()).
			AutoFocus()

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.gitSync.KeyErr != "" {
			ui.Text(a.gitSync.KeyErr).Style(s.FontSize(11), s.TextColor(s.Palette.Danger), s.SingleLine(true)).Tooltip(a.gitSync.KeyErr)
		}
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			// TODO(mygo 1.0): this handler changes a.gitSync.KeyOpen, a.gitSync.PendingKind, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.CommonCancel()).OnClick(func() {
				a.gitSync.KeyOpen = false
				a.bumpTabs()
				a.gitSync.PendingKind = ""
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !a.gitSync.KeyImportOnly {
				ui.Button(locales.SyncGenerateNew()).OnClick(func() {
					a.generateSyncKey()
				})
			}
			ui.PrimaryButton(locales.SyncImport()).OnClick(func() {
				a.importSyncKey()
			})
		})
	}).Style(s.Width(620), s.Height(300))
	// TODO(mygo 1.0): Dismissed() is gone: overlays close by their open signal
	if legacyDismissed(m) {
		a.gitSync.PendingKind = ""
	}
}

// syncFindingsModal 展示即将提交的 SQL 中疑似明文凭据，二次确认后才继续。
func (a *root) syncFindingsModal() {
	if !a.gitSync.FindingsOpen {
		return
	}

	// TODO(mygo 1.0): legacyModal takes a signal in 1.0, not a pointer: keep a.gitSync.FindingsOpen in a *ui.Signal and pass it
	// TODO(mygo 1.0): legacyModal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	legacyModal(&a.gitSync.FindingsOpen, func() {
		ui.Text(locales.SyncFindingsTitle()).Style(s.FontWeight(s.Bold))
		ui.Text(locales.SyncFindingsHint()).
			Style(s.FontSize(12), s.TextColor(s.Palette.Warning))
		ui.ScrollView().Style(s.Height(300)).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, f := range a.gitSync.Findings {
				label := secretRuleLabel(f)
				ui.Row().Style(s.Gap(8)).Children(func() {
					ui.Text(label).Style(s.FontSize(10.5), s.TextColor(s.Palette.Danger))
					ui.Text(f.Path+":"+strconv.Itoa(f.Line)).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
					ui.Text(f.Preview).Style(s.FontSize(11), s.SingleLine(true), s.Grow(1)).Tooltip(f.Preview)
				})
			}
		})
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			// TODO(mygo 1.0): this handler changes a.gitSync.FindingsOpen, a.gitSync.Findings, a.gitSync.PendingKind, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.SyncCancelCommit()).OnClick(func() {
				a.gitSync.FindingsOpen = false
				a.gitSync.Findings = nil
				a.gitSync.PendingKind = ""
			})
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … }) (left as it is: the if has an init, an else, or leaves the function)
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if legacyClicked(ui.PrimaryButton(locales.SyncCommitAnyway())) {
				ids := make([]string, 0, len(a.gitSync.Findings))
				for _, f := range a.gitSync.Findings {
					ids = append(ids, f.Fingerprint)
				}
				if err := a.syncService().AcceptFindings(ids); err != nil {
					a.gitSync.Warn = locales.SyncSaveConfirmFailed(err.Error())
					return
				}
				a.reloadSyncPrefs()
				a.gitSync.FindingsOpen = false
				a.gitSync.Findings = nil
				a.rerunSync()
			}
		})
	}).Style(s.Width(820), s.Height(520))
}

func secretRuleLabel(f app.SecretFinding) string {
	name := map[string]string{
		"private-key":     locales.SyncFindingPrivateKey(),
		"url-credentials": locales.SyncFindingURLCreds(),
		"cli-password":    locales.SyncFindingCLIPassword(),
		"ddl-password":    locales.SyncFindingDDLPassword(),
		"known-key":       locales.SyncFindingKeyPrefix(),
		"assignment":      locales.SyncFindingAssignment(),
		"insert-secret":   locales.SyncFindingInsertColumn(),
	}[f.Rule]
	if name == "" {
		name = f.Rule
	}
	if f.Severity == "high" {
		return name
	}
	return locales.SyncFindingMedium(name)
}
