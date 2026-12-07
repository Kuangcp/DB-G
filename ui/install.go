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
	// TODO(mygo 1.0): legacyModal takes a signal in 1.0, not a pointer: keep a.install.Open in a *ui.Signal and pass it
	// TODO(mygo 1.0): legacyModal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	legacyModal(&a.install.Open, func() {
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
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.install.Need.Installed != "" {
			ui.Text(locales.InstallInstalledVersion(a.install.Need.Installed)).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		}
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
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
			// TODO(mygo 1.0): this handler changes a.install.Open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.CommonCancel()).OnClick(func() {
				a.install.Open = false
			})
			ui.PrimaryButton(action).Disabled(a.install.Busy).OnClick(func() {
				a.startInstall()
			})
		})
	}).Style(s.Width(560), s.Height(240))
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
	run := func() (app.InstallStatus, error) { return fn(icon) }
	done := func(st app.InstallStatus, err error) {
		a.install.Busy = false
		if err != nil {
			a.install.Err = err.Error()
			app.LogError("install", "self install failed", "err", err.Error())
			return
		}
		a.install.Need = st
		a.install.Open = false
		a.install.Note = locales.InstallDone(st.Running)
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
