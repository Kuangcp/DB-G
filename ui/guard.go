package ui

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

// guardModal 展示高危 SQL 风险；硬阻断连接不提供“仍然执行”。
func (a *root) guardModal(c *ui.Context) {
	if !a.modal.GuardOpen {
		a.modal.GuardSQL = ""
		return
	}
	t := c.Theme()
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
	ui.Modal(c, &a.modal.GuardOpen, func() {
		ui.Text(c, title).Bold().TextColor(t.Danger)
		ui.Text(c, locales.GuardExplain()).
			FontSize(11).TextColor(t.TextMuted)
		ui.Column(c).Gap(4).Children(func() {
			for _, risk := range a.modal.GuardRisks {
				msg := risk.Message
				if risk.Rule != "" {
					msg = fmt.Sprintf("[%s] %s", risk.Rule, msg)
				}
				ui.Text(c, msg).FontSize(12).TextColor(t.Danger)
			}
		})
		if a.modal.GuardBlocked {
			ui.Text(c, blockedBody).
				FontSize(12).TextColor(t.TextMuted)
		} else {
			ui.Text(c, confirmBody).
				FontSize(12).TextColor(t.TextMuted)
		}
		ui.Spacer(c)
		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			if ui.Button(c, locales.CommonCancel()).Clicked() {
				a.modal.GuardOpen = false
				a.modal.GuardSQL = ""
			}
			if !a.modal.GuardBlocked {
				if ui.PrimaryButton(c, locales.GuardRunAnyway()).Clicked() {
					sql := a.modal.GuardSQL
					a.modal.GuardOpen = false
					a.modal.GuardSQL = ""
					app.LogWarn("exec", "risky sql confirmed", "rules", guardRules(a.modal.GuardRisks))
					if sql != "" {
						a.runExplicitCommand(sql)
					} else {
						a.runSQLNow()
					}
				}
			}
		})
	}).Width(560).Height(300)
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
