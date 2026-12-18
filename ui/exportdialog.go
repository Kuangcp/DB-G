package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

const (
	exportDialogWidth  float32 = 560
	exportDialogHeight float32 = 470
	exportLabelWidth   float32 = 110
)

var (
	exportFormats      = []string{app.ExportFormatCSV, app.ExportFormatJSON, app.ExportFormatJSONL, app.ExportFormatInsert}
	exportDelimiters   = []string{",", ";", "\t", "|"}
	exportFormatLabels = []func() string{
		locales.ExportFormatCSV,
		locales.ExportFormatJSON,
		locales.ExportFormatJSONL,
		locales.ExportFormatInsert,
	}
	exportDelimiterLabels = []func() string{
		locales.ExportDelimiterComma,
		locales.ExportDelimiterSemicolon,
		locales.ExportDelimiterTab,
		locales.ExportDelimiterPipe,
	}
)

// openExportDialog 打开整份结果的导出弹窗。
func (a *root) openExportDialog() {
	a.resetExportDialog(false, nil, nil)
	a.resultChanged()
}

// openExportSelectionDialog 打开选区导出弹窗；rows/cols 是结果下标。
func (a *root) openExportSelectionDialog(rows, cols []int) {
	if len(rows) == 0 || len(cols) == 0 {
		return
	}
	a.resetExportDialog(true, rows, cols)
	a.resultChanged()
}

// resetExportDialog 用上次保存的设置填入弹窗，保留进度/状态字段。
func (a *root) resetExportDialog(selection bool, rows, cols []int) {
	p := app.NormalizeExportPrefs(a.settings.ExportPrefs)
	st := &a.exportState
	a.setDialogFlag(&st.Open, true)
	st.Selection = selection
	st.SelRows = rows
	st.SelCols = cols
	st.Full.Set(false)
	st.Format.Set(p.Format)
	st.Delimiter.Set(p.Delimiter)
	st.Quote.Set(p.Quote)
	st.Header.Set(p.Header)
	st.RowLimit.Set(p.RowLimit)
}

// exportModal 是结果导出的设置弹窗：格式、范围与各格式的参数。
func (a *root) exportModal() {
	st := &a.exportState
	fullAvail := a.canStream()
	title := locales.ExportDialogTitle()
	if st.Selection {
		title = locales.ExportSelectionDialogTitle()
	}
	ui.Dialog(a.dialogFlag(&st.Open), func(panel ui.Element) {
		ui.Column().Style(s.Gap(10)).Children(func() {
			ui.Text(title).Style(s.FontWeight(s.Bold))

			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(locales.ExportFormat()).Style(s.Width(exportLabelWidth), s.TextColor(s.Palette.TextMuted))
				labels := make([]string, len(exportFormatLabels))
				for i, label := range exportFormatLabels {
					labels[i] = label()
				}
				selected := ui.NewSignal(labels[exportFormatIndex(st.Format.Peek())])
				ui.Select(selected, labels).Label(locales.ExportFormat()).Style(s.Grow(1)).OnChange(func() {
					for i, label := range labels {
						if label == selected.Peek() {
							st.Format.Set(exportFormats[i])
							break
						}
					}
				})
			})

			if st.Selection {
				ui.Text(locales.ExportSelectionSummary(len(st.SelRows), len(st.SelCols))).
					Style(s.TextColor(s.Palette.TextMuted))
			} else {
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text(locales.ExportRows()).Style(s.Width(exportLabelWidth), s.TextColor(s.Palette.TextMuted))
					ui.Radio(st.Full, false, locales.ExportRowsCurrent())
					all := ui.Radio(st.Full, true, locales.ExportRowsAll())
					if !fullAvail {
						all.Disabled(true).Tooltip(locales.ExportNoStream())
					}
				})
				if st.Full.Peek() && fullAvail {
					ui.Text(locales.ExportFullHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
				}
			}

			if st.Format.Peek() == app.ExportFormatCSV {
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text(locales.ExportDelimiter()).Style(s.Width(exportLabelWidth), s.TextColor(s.Palette.TextMuted))
					idx := ui.NewSignal(exportDelimiterIndex(st.Delimiter.Peek()))
					labels := make([]string, len(exportDelimiterLabels))
					for i, label := range exportDelimiterLabels {
						labels[i] = label()
					}
					ui.Segmented(idx, labels...).Label(locales.ExportDelimiter()).OnChange(func() {
						st.Delimiter.Set(exportDelimiters[idx.Peek()])
					})
				})
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text(locales.ExportQuote()).Style(s.Width(exportLabelWidth), s.TextColor(s.Palette.TextMuted))
					quoteIdx := 0
					if st.Quote.Peek() == "'" {
						quoteIdx = 1
					}
					idx := ui.NewSignal(quoteIdx)
					ui.Segmented(idx, `"`, `'`).Label(locales.ExportQuote()).OnChange(func() {
						if idx.Peek() == 1 {
							st.Quote.Set("'")
						} else {
							st.Quote.Set(`"`)
						}
					})
				})
				ui.Checkbox(st.Header, locales.ExportHeader())
			}

			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(locales.ExportRowLimit()).Style(s.Width(exportLabelWidth), s.TextColor(s.Palette.TextMuted))
				limit := ui.NewSignal(float64(st.RowLimit.Peek()))
				ui.NumberInput(limit, 0, float64(app.MaxExportRowLimit), 100).
					Label(locales.ExportRowLimit()).Style(s.Width(160)).OnChange(func() {
					st.RowLimit.Set(int(limit.Peek()))
				})
			})
			ui.Text(locales.ExportRowLimitHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))

			ui.Spacer()
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.Button(locales.CommonCancel()).OnClick(func() {
					a.setDialogFlag(&st.Open, false)
				})
				ui.PrimaryButton(locales.ExportAction()).OnClick(func() {
					a.confirmExportDialog()
				})
			})
		})
	})
}

// confirmExportDialog 保存设置并进入系统的保存文件对话框。
func (a *root) confirmExportDialog() {
	st := &a.exportState
	if !st.Selection && st.Full.Peek() && !a.canStream() {
		st.Full.Set(false)
	}
	p := app.NormalizeExportPrefs(app.ExportPrefs{
		Format:    st.Format.Peek(),
		Delimiter: st.Delimiter.Peek(),
		Quote:     st.Quote.Peek(),
		Header:    st.Header.Peek(),
		RowLimit:  st.RowLimit.Peek(),
	})
	a.settings.ExportPrefs = p
	if a.settings.ExportPrefsPath != "" {
		if err := app.SaveExportPrefs(a.settings.ExportPrefsPath, p); err != nil {
			app.LogWarn("export", "save settings failed", "err", err.Error())
		}
	}
	opts := p.Options()
	a.setDialogFlag(&st.Open, false)
	if st.Selection {
		a.pickExportSelection(st.Format.Peek(), st.SelRows, st.SelCols, opts)
		return
	}
	a.pickExport(st.Format.Peek(), st.Full.Peek(), opts)
}

func exportFormatIndex(format string) int {
	for i, f := range exportFormats {
		if f == format {
			return i
		}
	}
	return 0
}

func exportDelimiterIndex(delimiter string) int {
	for i, d := range exportDelimiters {
		if d == delimiter {
			return i
		}
	}
	return 0
}
