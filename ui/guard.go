package ui

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// guardModal 展示高危 SQL 风险；硬阻断连接不提供“仍然执行”。
func (a *root) guardModal() {
	if !a.modal.GuardOpen {
		a.modal.GuardSQL = ""
		return
	}

	title := locales.GuardTitle()
	blockedTitle := locales.GuardBlockedTitle()
	blockedBody := locales.GuardBlockedBody()
	confirmBody := locales.GuardConfirmBody()
	if a.modal.GuardCommand {
		title = locales.GuardCommandTitle()
		blockedTitle = locales.GuardCommandBlockedTitle()
		blockedBody = locales.GuardCommandBlockedBody()
		confirmBody = locales.GuardCommandConfirmBody()
	}
	if a.modal.GuardBlocked {
		title = blockedTitle
	}
	// TODO(mygo 1.0): legacyModal takes a signal in 1.0, not a pointer: keep a.modal.GuardOpen in a *ui.Signal and pass it
	// TODO(mygo 1.0): legacyModal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	legacyModal(&a.modal.GuardOpen, func() {
		ui.Text(title).Style(s.FontWeight(s.Bold), s.TextColor(s.Palette.Danger))
		ui.Text(locales.GuardExplain()).
			Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		ui.Column().Style(s.Gap(4)).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, risk := range a.modal.GuardRisks {
				msg := risk.Message
				if risk.Rule != "" {
					msg = fmt.Sprintf("[%s] %s", risk.Rule, msg)
				}
				ui.Text(msg).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
			}
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.modal.GuardBlocked {
			ui.Text(blockedBody).
				Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		} else {
			ui.Text(confirmBody).
				Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		}
		ui.Spacer()
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			// TODO(mygo 1.0): this handler changes a.modal.GuardOpen, a.modal.GuardSQL, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.CommonCancel()).OnClick(func() {
				a.modal.GuardOpen = false
				a.modal.GuardSQL = ""
				a.bumpTabs()
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !a.modal.GuardBlocked {
				ui.PrimaryButton(locales.GuardRunAnyway()).OnClick(func() {
					sql := a.modal.GuardSQL
					a.modal.GuardOpen = false
					a.modal.GuardSQL = ""
					a.bumpTabs()
					app.LogWarn("exec", "risky sql confirmed", "rules", guardRules(a.modal.GuardRisks))
					if sql != "" {
						a.runExplicitCommand(sql)
					} else {
						a.runSQLNow()
					}
				})
			}
		})
	}).Style(s.Width(560), s.Height(300))
}

func guardRules(risks []app.SQLRisk) string {
	out := ""
	for i, r := range risks {
		if i > 0 {
			out += ","
		}
		out += r.Rule
	}
	return out
}
