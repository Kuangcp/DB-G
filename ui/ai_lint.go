package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/locales"
)

// showAILintButton 是 AI 面板/修复/改写里的一行自检入口；点击打开完整报告。
func showAILintButton(a *root, rep aiSQLReport) {
	color := s.Palette.Warning
	if rep.HasRisk() {
		color = s.Palette.Danger
	}
	text := truncateRunes(rep.Summary(), 80)
	ui.Button(text).Style(s.FontSize(10.5), s.TextColor(color)).Tooltip(rep.Summary()).OnClick(func() {
		a.ai.LintReport = rep
		a.setDialogFlag(&a.ai.LintOpen, true)
	})
}

// aiLintText 是复制/展示用的完整报告。
func aiLintText(rep aiSQLReport) string {
	var out string
	if rep.Summary() != "" {
		out = rep.Summary() + "\n\n"
	}
	out += rep.SQL
	return out
}

// aiLintModal 展示最近一次 AI SQL 自检的完整问题与原文。
func (a *root) aiLintModal() {
	c := ui.Current()

	ui.Dialog(a.dialogFlag(&a.ai.LintOpen), func(panel ui.Element) {
		ui.Text(locales.AiSelfCheckTitle()).Style(s.FontWeight(s.Bold))
		ui.ScrollView().Style(s.Height(190)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				for _, risk := range a.ai.LintReport.Risks {
					row := ui.Text(risk.Message).Style(s.FontSize(12), s.TextColor(s.Palette.Danger), s.SingleLine(true))
					if risk.Rule != "" {
						row.Tooltip(risk.Rule)
					}
				}
				for _, issue := range a.ai.LintReport.Issues {
					var text string
					if issue.Column == "" {
						text = locales.AiSelfCheckUnknownTable(issue.Table)
					} else {
						text = locales.AiSelfCheckUnknownColumn(issue.Column, issue.Table)
					}
					ui.Text(text).Style(s.FontSize(12), s.TextColor(s.Palette.Warning), s.SingleLine(true))
				}
			})
		})
		ui.Text(locales.AiSelfCheckSQL()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		ui.TextArea(ui.NewSignal(a.ai.LintReport.SQL)).Lines(8, 12).ReadOnly(true).Style(s.Width(s.Fill))
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			ui.Button(locales.AiSelfCheckCopy()).OnClick(func() {
				c.WriteClipboard(aiLintText(a.ai.LintReport))
			})
			ui.PrimaryButton(locales.CommonClose()).OnClick(func() {
				a.setDialogFlag(&a.ai.LintOpen, false)
			})
		})
	})
}
