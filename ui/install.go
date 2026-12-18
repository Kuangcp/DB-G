package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// SetAppIconPNG 由 main 传入打包进程序的图标字节；自举安装时写到图标目录。
func (a *root) SetAppIconPNG(png []byte) {
	a.appIconPNG = png
}

// installModal 渲染「安装到应用列表 / 升级」确认弹窗。
func (a *root) installModal() {
	open := a.install.Open
	if open == nil {
		return
	}
	ui.Dialog(open, func(panel ui.Element) {
		panel.Style(s.Width(560), s.Height(240))
		ui.DynamicOn(func() int {
			if a.install.Ver == nil {
				return 0
			}
			return a.install.Ver.Get()
		}, func(int) {
			title := locales.InstallTitle()
			action := locales.InstallAction()
			switch {
			case a.install.Need.Upgrade:
				title, action = locales.InstallUpgradeTitle(), locales.InstallUpgradeAction()
			case a.install.Need.Repair:
				title, action = locales.InstallRepairTitle(), locales.InstallRepairAction()
			}
			ui.Text(title).Style(s.FontWeight(s.Bold))
			ui.Text(locales.InstallBody(a.install.Need.Running)).
				Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			ui.Text(a.install.Need.BinPath).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(s.Palette.
				TextMuted), s.SingleLine(true)).Tooltip(a.install.Need.BinPath)
			if a.install.Need.Installed != "" {
				ui.Text(locales.InstallInstalledVersion(a.install.Need.Installed)).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
			}
			switch {
			case a.install.Busy:
				ui.Row().Style(s.Gap(8)).Children(func() {
					ui.Spinner()
					ui.Text(locales.InstallRunning()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				})
			case a.install.Err != "":
				ui.Text(locales.InstallFailed(a.install.Err)).Style(s.FontSize(12), s.TextColor(s.Palette.
					Danger), s.SingleLine(true)).Tooltip(a.install.Err)
			default:
				ui.Text("").Style(s.FontSize(12))
			}
			ui.Spacer()
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.Button(locales.CommonCancel()).OnClick(func() {
					open.Set(false)
				})
				ui.PrimaryButton(action).Disabled(a.install.Busy).OnClick(func() {
					a.startInstall()
				})
			})
		})
	})
}

// startInstall 在后台复制二进制并写入 version / desktop / 图标；headless 同步执行。
func (a *root) startInstall() {
	if a.install.Busy {
		return
	}
	fn := a.install.Install
	if fn == nil {
		fn = app.InstallSelf
	}
	icon := a.appIconPNG
	a.install.Busy = true
	a.install.Err = ""
	a.bumpInstall()
	run := func() (app.InstallStatus, error) { return fn(icon) }
	done := func(st app.InstallStatus, err error) {
		a.install.Busy = false
		if err != nil {
			a.install.Err = err.Error()
			app.LogError("install", "self install failed", "err", err.Error())
			a.bumpInstall()
			return
		}
		a.install.Need = st
		if a.install.Open != nil {
			a.install.Open.Set(false)
		}
		a.install.Note = locales.InstallDone(st.Running)
		a.bumpInstall()
		app.LogInfo("install", "self install", "bin", st.BinPath, "version", st.Installed)
	}
	var (
		st  app.InstallStatus
		err error
	)
	a.runBackground(func() {
		st, err = run()
	}, func() {
		done(st, err)
	})
}
