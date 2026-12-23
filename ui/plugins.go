package ui

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// toolService 是 UI 对工具宿主的最小依赖面；生产实现是 app.PluginService，
// headless 测试可以注入假实现。
type toolService interface {
	Tools() []app.PluginTool
	RunTool(ctx context.Context, pluginID, toolID, actionID string, values map[string]any) (map[string]any, error)
}

// SetPluginService 把 main 创建的插件服务接到 UI；nil 表示无插件宿主。
func (a *root) SetPluginService(svc *app.PluginService) {
	a.plugins = svc
	if svc != nil {
		a.toolSvc = svc
	} else {
		a.toolSvc = nil
	}
	if svc != nil && a.settings.PluginURL != nil {
		a.settings.PluginURL.Set(svc.CatalogURL)
	}
	a.settings.PluginAutoTried = false
	a.settings.PluginCheckStarted = false
	a.settingsChanged()
	if a.hasWindow() {
		a.startPluginUpdateCheck()
	}
}

// pluginCenterSection 是设置窗口「插件」分区。
func (a *root) pluginCenterSection() {
	cr := controlRadius()
	ui.Text(locales.PluginsTitle()).Style(s.FontWeight(s.Bold))
	ui.Text(locales.PluginsHint()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	if a.plugins != nil && len(a.plugins.TrustedKeys) > 0 {
		ui.Text(locales.PluginsSignatureHint()).Style(s.FontSize(11), s.TextColor(s.Palette.Success))
	}
	if a.plugins == nil {
		ui.Text(locales.PluginsUnavailable()).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
		return
	}
	if !a.settings.PluginLoaded && !a.settings.PluginBusy && !a.settings.PluginChecking && !a.settings.PluginAutoTried && a.plugins.CatalogURL != "" {
		a.settings.PluginAutoTried = true
		a.deferUI(a.refreshPluginCatalog)
	}

	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.TextInput(a.settings.PluginURL).Placeholder(locales.PluginsCatalogPlaceholder()).
			Style(s.Radius(cr), s.Width(s.Fill), s.Height(s.Fill))
		ui.Button(locales.PluginsRefresh()).Style(s.Radius(cr)).Disabled(a.settings.PluginBusy).
			OnClick(func() { a.refreshPluginCatalog() })
		if a.settings.PluginCancel != nil {
			ui.Button(locales.PluginsCancelLoad()).Style(s.Radius(cr)).
				OnClick(func() { a.cancelPluginLoad(true) })
		}
		// 目录加载/更新检查期间也允许直接选本地包：先取消等待再打开文件对话框。
		ui.Button(locales.PluginsImport()).Style(s.Radius(cr)).
			Disabled(a.settings.PluginBusy && a.settings.PluginCancel == nil).
			OnClick(func() {
				if a.settings.PluginCancel != nil {
					a.cancelPluginLoad(false)
				}
				a.pickPluginPackage()
			})
	})
	if a.settings.PluginBusy || a.settings.PluginProgress > 0 {
		ui.ProgressBar(a.settings.PluginProgress).Style(s.Width(s.Fill), s.Height(6)).Label(locales.PluginsBusy())
		if a.settings.PluginProgressText != "" {
			ui.Text(a.settings.PluginProgressText).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		}
	}
	if a.settings.PluginChecking && !a.settings.PluginBusy {
		ui.Text(locales.PluginsCheckingUpdates()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	}
	if a.settings.PluginStatus != "" {
		color := s.Palette.TextMuted
		if a.settings.PluginStatusErr {
			color = s.Palette.Danger
		}
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			if a.settings.PluginBusy {
				ui.Spinner()
			}
			ui.Text(a.settings.PluginStatus).Style(s.FontSize(12), s.TextColor(color))
		})
	}

	ui.Divider()
	ui.Text(locales.PluginsInstalled()).Style(s.FontWeight(s.Bold))
	installed := a.plugins.Installed()
	if len(installed) == 0 {
		ui.Text(locales.PluginsNoneInstalled()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	}
	for _, info := range installed {
		info := info
		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Padding(4, 0)).Children(func() {
				ui.Text(info.Name).Style(s.FontWeight(s.Bold))
				ui.Text("v"+info.Version).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				if len(info.Kinds) > 0 {
					ui.Text(strings.Join(info.Kinds, ", ")).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
				}
				if len(info.Tools) > 0 {
					ui.Text(strings.Join(info.Tools, ", ")).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
				}
				if info.Dir != "" {
					ui.Text(info.Dir).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Width(220)).Tooltip(info.Dir)
					ui.Button(locales.PluginsOpenFolder()).Style(s.Radius(cr)).OnClick(func() {
						reveal := a.revealPath
						if reveal == nil {
							reveal = app.RevealPath
						}
						if err := reveal(info.Dir); err != nil {
							a.settings.PluginStatus, a.settings.PluginStatusErr = app.ErrorText(err), true
							a.settingsChanged()
						}
					})
				}
				ui.Spacer()
				if a.settings.PluginConfirm == info.ID {
					ui.Text(locales.PluginsConfirmUninstall(info.Name)).Style(s.FontSize(12))
					ui.Button(locales.PluginsConfirm()).Style(s.Radius(cr), s.TextColor(s.Palette.Danger)).
						Disabled(a.settings.PluginBusy).OnClick(func() { a.uninstallPlugin(info.ID) })
					ui.Button(locales.PluginsCancel()).Style(s.Radius(cr)).
						Disabled(a.settings.PluginBusy).OnClick(func() {
						a.settings.PluginConfirm = ""
						a.settingsChanged()
					})
				} else {
					ui.Button(locales.PluginsUninstall()).Style(s.Radius(cr), s.TextColor(s.Palette.Danger)).
						Disabled(a.settings.PluginBusy).OnClick(func() {
						a.settings.PluginConfirm = info.ID
						a.settingsChanged()
					})
				}
			})
			if tools := a.pluginToolsOf(info.ID); len(tools) > 0 {
				ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true), s.Padding(0, 0, 2, 0)).Children(func() {
					for _, pt := range tools {
						pt := pt
						ui.Text(pt.Tool.LabelFor(uiLocale())).
							Style(s.FontSize(12), s.SingleLine(true)).Tooltip(pt.Tool.ID)
						ui.Button(locales.ToolsOpen()).Style(s.Radius(cr), s.Height(24)).
							OnClick(func() { a.openToolTab(pt) })
					}
				})
			}
			if len(info.Versions) > 1 {
				ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true), s.Padding(0, 0, 4, 0)).Children(func() {
					ui.Text(locales.PluginsVersions()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
					for _, v := range info.Versions {
						v := v
						if v.Active {
							ui.Text("v"+v.Version+" ✓").Style(s.FontSize(11), s.TextColor(s.Palette.Success))
							continue
						}
						ui.Button(locales.PluginsSwitchVersion(v.Version)).Style(s.Radius(cr), s.Height(24)).
							Disabled(a.settings.PluginBusy).OnClick(func() {
							a.activatePluginVersion(info.ID, v.Version)
						})
					}
				})
			}
		})
	}

	ui.Divider()
	ui.Text(locales.PluginsAvailable()).Style(s.FontWeight(s.Bold))
	if !a.settings.PluginLoaded {
		ui.Text(locales.PluginsNoCatalog()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		return
	}
	if len(a.settings.PluginOffers) == 0 {
		ui.Text(locales.PluginsNoOffers()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		return
	}
	for _, offer := range a.settings.PluginOffers {
		offer := offer
		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Padding(4, 0)).Children(func() {
			ui.Text(offer.Name).Style(s.FontWeight(s.Bold))
			ui.Text("v"+offer.Version).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			ui.Text(offer.Target).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
			if offer.Description != "" {
				ui.Text(offer.Description).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true)).Tooltip(offer.Description)
			}
			ui.Spacer()
			ui.Text(humanBytes(offer.Size)).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
			switch {
			case offer.Installed:
				ui.Text("✓").Style(s.TextColor(s.Palette.Success))
			case offer.Update:
				ui.Button(locales.PluginsUpdate()).Style(s.Radius(cr)).Disabled(a.settings.PluginBusy).
					OnClick(func() { a.installPluginOffer(offer) })
			default:
				ui.Button(locales.PluginsInstall()).Style(s.Radius(cr)).Disabled(a.settings.PluginBusy).
					OnClick(func() { a.installPluginOffer(offer) })
			}
		})
	}
}

// cancelPluginLoad 取消正在进行的目录加载或自动更新检查，并丢弃其回调。
// showStatus 为 true 时在状态行显示“已取消”。
func (a *root) cancelPluginLoad(showStatus bool) {
	cancel := a.settings.PluginCancel
	a.settings.PluginCancel = nil
	if cancel != nil {
		cancel()
	}
	a.nextAsyncSeq("plugin-catalog")
	a.nextAsyncSeq("plugin-update-check")
	a.settings.PluginAutoTried = true
	active := a.settings.PluginBusy || a.settings.PluginChecking
	a.settings.PluginBusy = false
	a.settings.PluginChecking = false
	if active {
		if showStatus {
			a.settings.PluginStatus, a.settings.PluginStatusErr = locales.PluginsCanceled(), false
		} else {
			a.settings.PluginStatus, a.settings.PluginStatusErr = "", false
		}
		a.settingsChanged()
	}
}

func (a *root) refreshPluginCatalog() {
	if a.plugins == nil {
		return
	}
	if a.settings.PluginCancel != nil {
		a.cancelPluginLoad(false)
	}
	url := strings.TrimSpace(a.settings.PluginURL.Get())
	if err := a.plugins.SetCatalogURL(url); err != nil {
		a.settings.PluginStatus, a.settings.PluginStatusErr = app.ErrorText(err), true
		a.settingsChanged()
		return
	}
	if url == "" {
		a.settings.PluginOffers, a.settings.PluginLoaded = nil, false
		a.settings.PluginUpdateCount = 0
		a.settings.PluginStatus, a.settings.PluginStatusErr = locales.PluginsNoCatalog(), true
		a.settingsChanged()
		return
	}
	a.settings.PluginBusy = true
	a.settings.PluginStatus, a.settings.PluginStatusErr = locales.PluginsCatalogLoading(), false
	a.settingsChanged()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	a.settings.PluginCancel = cancel
	runAsync(a, "plugin-catalog", func() ([]app.PluginOffer, error) {
		defer cancel()
		return a.plugins.Refresh(ctx)
	}, func(offers []app.PluginOffer, err error) {
		a.settings.PluginBusy = false
		a.settings.PluginCancel = nil
		if err != nil {
			a.settings.PluginStatus, a.settings.PluginStatusErr = locales.PluginsCatalogFailed(app.ErrorText(err)), true
		} else {
			a.settings.PluginOffers, a.settings.PluginLoaded = offers, true
			a.settings.PluginUpdateCount = pluginUpdateCount(offers)
			a.settings.PluginStatus, a.settings.PluginStatusErr = locales.PluginsCatalogLoaded(len(offers)), false
		}
		a.settingsChanged()
	})
}

// startPluginUpdateCheck 在窗口接通后后台检查一次插件更新；没有目录 URL
// 或没有已安装插件时不发网络请求。
func (a *root) startPluginUpdateCheck() {
	if a.plugins == nil || a.settings.PluginCheckStarted {
		return
	}
	a.settings.PluginCheckStarted = true
	if strings.TrimSpace(a.plugins.CatalogURL) == "" || len(a.plugins.Installed()) == 0 {
		return
	}
	a.settings.PluginChecking = true
	a.settingsChanged()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	a.settings.PluginCancel = cancel
	runAsync(a, "plugin-update-check", func() ([]app.PluginOffer, error) {
		defer cancel()
		return a.plugins.Refresh(ctx)
	}, func(offers []app.PluginOffer, err error) {
		a.settings.PluginChecking = false
		a.settings.PluginCancel = nil
		if err != nil {
			app.LogDebug("plugin", "update check failed", "err", err.Error())
			a.settingsChanged()
			return
		}
		a.settings.PluginOffers, a.settings.PluginLoaded = offers, true
		a.settings.PluginUpdateCount = pluginUpdateCount(offers)
		a.settingsChanged()
		if n := a.settings.PluginUpdateCount; n > 0 {
			a.toastPluginUpdates(n)
		}
	})
}

// activatePluginVersion 切换已安装插件的 active 版本（版本回滚）。
func (a *root) activatePluginVersion(id, version string) {
	if a.plugins == nil {
		return
	}
	a.settings.PluginBusy = true
	a.settings.PluginStatus, a.settings.PluginStatusErr = locales.PluginsBusy(), false
	a.settingsChanged()
	runAsync(a, "plugin-activate-"+id, func() (app.PluginInfo, error) {
		return a.plugins.Activate(id, version)
	}, func(info app.PluginInfo, err error) {
		a.settings.PluginBusy = false
		if err != nil {
			a.settings.PluginStatus, a.settings.PluginStatusErr = locales.PluginsActivateFailed(app.ErrorText(err)), true
		} else {
			a.closeToolsOf(info.ID)
			a.syncPluginOffer(info)
			a.settings.PluginUpdateCount = pluginUpdateCount(a.settings.PluginOffers)
			a.settings.PluginStatus, a.settings.PluginStatusErr = locales.PluginsActivatedOk(info.Name, info.Version), false
			a.connChanged()
		}
		a.settingsChanged()
	})
}

func (a *root) syncPluginOffer(info app.PluginInfo) {
	for i := range a.settings.PluginOffers {
		if a.settings.PluginOffers[i].ID != info.ID {
			continue
		}
		same := a.settings.PluginOffers[i].Version == info.Version
		a.settings.PluginOffers[i].Installed = same
		a.settings.PluginOffers[i].Update = !same
	}
}

func pluginUpdateCount(offers []app.PluginOffer) int {
	n := 0
	for _, o := range offers {
		if o.Update {
			n++
		}
	}
	return n
}

func (a *root) toastPluginUpdates(n int) {
	if n <= 0 {
		return
	}
	t := ui.Toast{
		ID: "dbg-plugin-updates", Title: locales.PluginsUpdatesAvailable(n),
		Type: "info", Timeout: 12 * time.Second,
		Action: locales.SettingsPlugins(), OnAction: a.openPluginSettings,
	}
	if a.addToastNow(t) {
		return
	}
	a.toasts.Queue = append(a.toasts.Queue, t)
}

func (a *root) openPluginSettings() {
	for i, sec := range a.settingsSections() {
		if strings.HasPrefix(sec.label, locales.SettingsPlugins()) {
			a.settings.Section.Set(i)
			break
		}
	}
	a.requestSettings()
}

func (a *root) installPluginOffer(offer app.PluginOffer) {
	if a.plugins == nil {
		return
	}
	a.settings.PluginBusy = true
	a.settings.PluginStatus, a.settings.PluginStatusErr = locales.PluginsBusy(), false
	a.settings.PluginProgress, a.settings.PluginProgressText = 0, ""
	a.settingsChanged()
	win := a.win
	progress := func(done, total int64) {
		if win == nil {
			return
		}
		ratio := float64(0)
		if total > 0 {
			ratio = float64(done) / float64(total)
			if ratio > 1 {
				ratio = 1
			}
		}
		text := humanBytes(done)
		if total > 0 {
			text += " / " + humanBytes(total)
		}
		a.safeUpdateOnly(win, func() {
			if !a.settings.PluginBusy {
				return
			}
			a.settings.PluginProgress = ratio
			a.settings.PluginProgressText = text
			a.settingsChanged()
		})
	}
	runAsync(a, "plugin-install-"+offer.ID, func() (app.PluginInfo, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		return a.plugins.InstallOfferProgress(ctx, offer.ID, offer.Version, progress)
	}, func(info app.PluginInfo, err error) {
		a.settings.PluginBusy = false
		a.settings.PluginProgress, a.settings.PluginProgressText = 0, ""
		if err != nil {
			a.settings.PluginStatus, a.settings.PluginStatusErr = locales.PluginsInstallFailed(app.ErrorText(err)), true
			a.settingsChanged()
			return
		}
		a.closeToolsOf(info.ID)
		a.syncPluginOffer(info)
		a.settings.PluginUpdateCount = pluginUpdateCount(a.settings.PluginOffers)
		a.settings.PluginStatus, a.settings.PluginStatusErr = locales.PluginsInstalledOk(info.Name), false
		a.connChanged()
		a.settingsChanged()
	})
}

func (a *root) installPluginPath(path string) {
	if a.plugins == nil || strings.TrimSpace(path) == "" {
		return
	}
	a.settings.PluginBusy = true
	a.settings.PluginStatus, a.settings.PluginStatusErr = locales.PluginsBusy(), false
	a.settingsChanged()
	runAsync(a, "plugin-install-file", func() (app.PluginInfo, error) {
		return a.plugins.InstallFile(path)
	}, func(info app.PluginInfo, err error) {
		a.settings.PluginBusy = false
		if err != nil {
			a.settings.PluginStatus, a.settings.PluginStatusErr = locales.PluginsInstallFailed(app.ErrorText(err)), true
		} else {
			a.closeToolsOf(info.ID)
			a.syncPluginOffer(info)
			a.settings.PluginUpdateCount = pluginUpdateCount(a.settings.PluginOffers)
			a.settings.PluginStatus, a.settings.PluginStatusErr = locales.PluginsInstalledOk(info.Name), false
			a.connChanged()
		}
		a.settingsChanged()
		// 插件加载完成后把设置窗口留在最前面，避免主窗口抢焦点挡住结果。
		a.refocusSettings()
	})
}

func (a *root) uninstallPlugin(id string) {
	if a.plugins == nil {
		return
	}
	a.settings.PluginBusy = true
	a.settings.PluginStatus, a.settings.PluginStatusErr = locales.PluginsBusy(), false
	a.settingsChanged()
	runAsync(a, "plugin-uninstall-"+id, func() (string, error) {
		return id, a.plugins.Uninstall(id)
	}, func(id string, err error) {
		a.settings.PluginBusy = false
		a.settings.PluginConfirm = ""
		if err != nil {
			a.settings.PluginStatus, a.settings.PluginStatusErr = locales.PluginsUninstallFailed(app.ErrorText(err)), true
		} else {
			a.closeToolsOf(id)
			for i := range a.settings.PluginOffers {
				if a.settings.PluginOffers[i].ID == id {
					a.settings.PluginOffers[i].Installed = false
					a.settings.PluginOffers[i].Update = false
				}
			}
			a.settings.PluginUpdateCount = pluginUpdateCount(a.settings.PluginOffers)
			a.settings.PluginStatus, a.settings.PluginStatusErr = locales.PluginsUninstalledOk(id), false
			a.connChanged()
		}
		a.settingsChanged()
	})
}

func (a *root) pickPluginPackage() {
	if a.headless() || a.plugins == nil {
		return
	}
	// 设置页发起的文件对话框以设置窗口为父窗口，关闭后焦点回到设置窗口而不是主窗口。
	win := a.settingsDialogParent()
	if win == nil {
		return
	}
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:  win,
			Title:   locales.PluginsChoosePackage(),
			Filters: []mygo.FileFilter{{Name: "DB-G plugin", Extensions: []string{"dbgp"}}},
		})
		if err != nil || len(paths) == 0 {
			a.safeUpdateOnly(win, func() { a.refocusSettings() })
			return
		}
		a.safeUpdateOnly(win, func() {
			a.installPluginPath(paths[0])
			a.refocusSettings()
		})
	}()
}
