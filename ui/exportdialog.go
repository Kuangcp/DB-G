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
	a.bumpResult()
}

// openExportSelectionDialog 打开选区导出弹窗；rows/cols 是结果下标。
func (a *root) openExportSelectionDialog(rows, cols []int) {
	if len(rows) == 0 || len(cols) == 0 {
		return
	}
	a.resetExportDialog(true, rows, cols)
	a.bumpResult()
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
func (a *root) exportModal() {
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
	// TODO(mygo 1.0): legacyModal takes a signal in 1.0, not a pointer: keep st.Open in a *ui.Signal and pass it
	// TODO(mygo 1.0): legacyModal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	legacyModal(&st.Open, func() {
		ui.Column().Style(s.Gap(10)).Children(func() {
			ui.Text(title).Style(s.FontWeight(s.Bold))

			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(locales.ExportFormat()).Style(s.Width(exportLabelWidth), s.TextColor(s.Palette.TextMuted))
				labels := make([]string, len(exportFormatLabels))
				for i, label := range exportFormatLabels {
					labels[i] = label()
				}
				selected := labels[exportFormatIndex(st.Format)]
				// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep selected in a *ui.Signal and pass it
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if legacyChanged(ui.Select(ptrSignal(&selected), labels).Label(locales.ExportFormat()).Style(s.Grow(1))) {
					for i, label := range labels {
						if label == selected {
							st.Format = exportFormats[i]
							break
						}
					}
				}
			})

			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if st.Selection {
				ui.Text(locales.ExportSelectionSummary(len(st.SelRows), len(st.SelCols))).
					Style(s.TextColor(s.Palette.TextMuted))
			} else {
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text(locales.ExportRows()).Style(s.Width(exportLabelWidth), s.TextColor(s.Palette.TextMuted))
					// TODO(mygo 1.0): ui.Radio takes a signal in 1.0, not a pointer: keep st.Full in a *ui.Signal and pass it
					ui.Radio(ptrSignal(&st.Full), false, locales.ExportRowsCurrent())
					// TODO(mygo 1.0): ui.Radio takes a signal in 1.0, not a pointer: keep st.Full in a *ui.Signal and pass it
					all := ui.Radio(ptrSignal(&st.Full), true, locales.ExportRowsAll())
					if !fullAvail {
						all.Disabled(true).Tooltip(locales.ExportNoStream())
					}
				})
				if st.Full {
					ui.Text(locales.ExportFullHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
				}
			}

			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if st.Format == app.ExportFormatCSV {
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text(locales.ExportDelimiter()).Style(s.Width(exportLabelWidth), s.TextColor(s.Palette.TextMuted))
					idx := exportDelimiterIndex(st.Delimiter)
					labels := make([]string, len(exportDelimiterLabels))
					for i, label := range exportDelimiterLabels {
						labels[i] = label()
					}
					// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep idx in a *ui.Signal and pass it
					// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
					if legacyChanged(ui.Segmented(ptrSignal(&idx), labels...).Label(locales.ExportDelimiter())) {
						st.Delimiter = exportDelimiters[idx]
					}
				})
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text(locales.ExportQuote()).Style(s.Width(exportLabelWidth), s.TextColor(s.Palette.TextMuted))
					idx := 0
					if st.Quote == "'" {
						idx = 1
					}
					// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep idx in a *ui.Signal and pass it
					// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
					if legacyChanged(ui.Segmented(ptrSignal(&idx), `"`, `'`).Label(locales.ExportQuote())) {
						if idx == 1 {
							st.Quote = "'"
						} else {
							st.Quote = `"`
						}
					}
				})
				// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep st.Header in a *ui.Signal and pass it
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				legacyChanged(ui.Checkbox(ptrSignal(&st.Header), locales.ExportHeader()))
			}

			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(locales.ExportRowLimit()).Style(s.Width(exportLabelWidth), s.TextColor(s.Palette.TextMuted))
				limit := float64(st.RowLimit)
				// TODO(mygo 1.0): ui.NumberInput takes a signal in 1.0, not a pointer: keep limit in a *ui.Signal and pass it
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if legacyChanged(ui.NumberInput(ptrSignal(&limit), 0, float64(app.MaxExportRowLimit), 100).
					Label(locales.ExportRowLimit()).Style(s.Width(160))) {
					st.RowLimit = int(limit)
				}
			})
			ui.Text(locales.ExportRowLimitHint()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))

			ui.Spacer()
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				// TODO(mygo 1.0): this handler changes st.Open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button(locales.CommonCancel()).OnClick(func() {
					st.Open = false
				})
				ui.PrimaryButton(locales.ExportAction()).OnClick(func() {
					a.confirmExportDialog()
				})
			})
		})
	}).Style(s.Width(exportDialogWidth), s.Height(exportDialogHeight))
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
