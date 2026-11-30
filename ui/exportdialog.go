package ui

import (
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
}

// openExportSelectionDialog 打开选区导出弹窗；rows/cols 是结果下标。
func (a *root) openExportSelectionDialog(rows, cols []int) {
	if len(rows) == 0 || len(cols) == 0 {
		return
	}
	a.resetExportDialog(true, rows, cols)
}

// resetExportDialog 用上次保存的设置填入弹窗，保留进度/状态字段。
func (a *root) resetExportDialog(selection bool, rows, cols []int) {
	p := app.NormalizeExportPrefs(a.settings.ExportPrefs)
	st := &a.exportState
	st.Open = true
	st.Selection = selection
	st.SelRows = rows
	st.SelCols = cols
	st.Full = false
	st.Format = p.Format
	st.Delimiter = p.Delimiter
	st.Quote = p.Quote
	st.Header = p.Header
	st.RowLimit = p.RowLimit
}

// exportModal 是结果导出的设置弹窗：格式、范围与各格式的参数。
func (a *root) exportModal(c *ui.Context) {
	st := &a.exportState
	if !st.Open {
		return
	}
	fullAvail := a.canStream()
	if !st.Selection && !fullAvail && st.Full {
		st.Full = false
	}
	title := locales.ExportDialogTitle()
	if st.Selection {
		title = locales.ExportSelectionDialogTitle()
	}
	ui.Modal(c, &st.Open, func() {
		ui.Column(c).Gap(10).Children(func() {
			ui.Text(c, title).Bold()

			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, locales.ExportFormat()).Width(exportLabelWidth).TextColor(c.Theme().TextMuted)
				labels := make([]string, len(exportFormatLabels))
				for i, label := range exportFormatLabels {
					labels[i] = label()
				}
				selected := labels[exportFormatIndex(st.Format)]
				if ui.Select(c, &selected, labels).Label(locales.ExportFormat()).Grow(1).Changed() {
					for i, label := range labels {
						if label == selected {
							st.Format = exportFormats[i]
							break
						}
					}
				}
			})

			if st.Selection {
				ui.Text(c, locales.ExportSelectionSummary(len(st.SelRows), len(st.SelCols))).
					TextColor(c.Theme().TextMuted)
			} else {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, locales.ExportRows()).Width(exportLabelWidth).TextColor(c.Theme().TextMuted)
					ui.Radio(c, &st.Full, false, locales.ExportRowsCurrent())
					all := ui.Radio(c, &st.Full, true, locales.ExportRowsAll())
					if !fullAvail {
						all.Disabled(true).Tooltip(locales.ExportNoStream())
					}
				})
				if st.Full {
					ui.Text(c, locales.ExportFullHint()).FontSize(11).TextColor(c.Theme().TextMuted)
				}
			}

			if st.Format == app.ExportFormatCSV {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, locales.ExportDelimiter()).Width(exportLabelWidth).TextColor(c.Theme().TextMuted)
					idx := exportDelimiterIndex(st.Delimiter)
					labels := make([]string, len(exportDelimiterLabels))
					for i, label := range exportDelimiterLabels {
						labels[i] = label()
					}
					if ui.Segmented(c, &idx, labels...).Label(locales.ExportDelimiter()).Changed() {
						st.Delimiter = exportDelimiters[idx]
					}
				})
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, locales.ExportQuote()).Width(exportLabelWidth).TextColor(c.Theme().TextMuted)
					idx := 0
					if st.Quote == "'" {
						idx = 1
					}
					if ui.Segmented(c, &idx, `"`, `'`).Label(locales.ExportQuote()).Changed() {
						if idx == 1 {
							st.Quote = "'"
						} else {
							st.Quote = `"`
						}
					}
				})
				ui.Checkbox(c, &st.Header, locales.ExportHeader()).Changed()
			}

			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, locales.ExportRowLimit()).Width(exportLabelWidth).TextColor(c.Theme().TextMuted)
				limit := float64(st.RowLimit)
				if ui.NumberInput(c, &limit, 0, float64(app.MaxExportRowLimit), 100).
					Label(locales.ExportRowLimit()).Width(160).Changed() {
					st.RowLimit = int(limit)
				}
			})
			ui.Text(c, locales.ExportRowLimitHint()).FontSize(11).TextColor(c.Theme().TextMuted)

			ui.Spacer(c)
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if ui.Button(c, locales.CommonCancel()).Clicked() {
					st.Open = false
				}
				if ui.PrimaryButton(c, locales.ExportAction()).Clicked() {
					a.confirmExportDialog()
				}
			})
		})
	}).Width(exportDialogWidth).Height(exportDialogHeight)
}

// confirmExportDialog 保存设置并进入系统的保存文件对话框。
func (a *root) confirmExportDialog() {
	st := &a.exportState
	if !st.Open {
		return
	}
	if !st.Selection && st.Full && !a.canStream() {
		st.Full = false
	}
	p := app.NormalizeExportPrefs(app.ExportPrefs{
		Format:    st.Format,
		Delimiter: st.Delimiter,
		Quote:     st.Quote,
		Header:    st.Header,
		RowLimit:  st.RowLimit,
	})
	a.settings.ExportPrefs = p
	if a.settings.ExportPrefsPath != "" {
		if err := app.SaveExportPrefs(a.settings.ExportPrefsPath, p); err != nil {
			app.LogWarn("export", "save settings failed", "err", err.Error())
		}
	}
	opts := p.Options()
	st.Open = false
	if st.Selection {
		a.pickExportSelection(st.Format, st.SelRows, st.SelCols, opts)
		return
	}
	a.pickExport(st.Format, st.Full, opts)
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
