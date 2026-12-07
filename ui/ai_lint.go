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
	// TODO(mygo 1.0): this handler changes a.ai.LintReport, a.ai.LintOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	ui.Button(text).Style(s.FontSize(10.5), s.TextColor(color)).Tooltip(rep.Summary()).OnClick(func() {
		a.ai.LintReport = rep
		a.ai.LintOpen = true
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
	if !a.ai.LintOpen {
		return
	}

	// TODO(mygo 1.0): legacyModal takes a signal in 1.0, not a pointer: keep a.ai.LintOpen in a *ui.Signal and pass it
	// TODO(mygo 1.0): legacyModal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	legacyModal(&a.ai.LintOpen, func() {
		ui.Text(locales.AiSelfCheckTitle()).Style(s.FontWeight(s.Bold))
		ui.ScrollView().Style(s.Height(190)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for _, risk := range a.ai.LintReport.Risks {
					row := ui.Text(risk.Message).Style(s.FontSize(12), s.TextColor(s.Palette.Danger), s.SingleLine(true))
					if risk.Rule != "" {
						row.Tooltip(risk.Rule)
					}
				}
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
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
		// TODO(mygo 1.0): ui.TextArea takes a signal in 1.0, not a pointer: keep a.ai.LintReport.SQL in a *ui.Signal and pass it
		ui.TextArea(ptrSignal(&a.ai.LintReport.SQL)).Lines(8, 12).ReadOnly(true).Style(s.Width(s.Fill))
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			ui.Button(locales.AiSelfCheckCopy()).OnClick(func() {
				c.WriteClipboard(aiLintText(a.ai.LintReport))
			})
			// TODO(mygo 1.0): this handler changes a.ai.LintOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.PrimaryButton(locales.CommonClose()).OnClick(func() {
				a.ai.LintOpen = false
			})
		})
	}).Style(s.Width(680), s.Height(500))
}
