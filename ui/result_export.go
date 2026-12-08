package ui

import (
	"context"
	"errors"
	"time"

	"github.com/egoist/mygo"

	"db-g/app"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/engine"
	"db-g/locales"
)

// exportCloseModal 在导出进行中阻止关窗时给用户选择。
func (a *root) exportCloseModal() {
	ui.Dialog(a.dialogFlag(&a.exportState.CloseConfirm), func(panel ui.Element) {
		ui.Text(locales.ExportExitTitle()).Style(style.FontWeight(style.Bold))
		ui.Text(locales.ExportExitHint()).Style(style.TextColor(style.Palette.TextMuted))
		ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
			ui.Button(locales.ExportContinue()).OnClick(func() {
				a.setDialogFlag(&a.exportState.CloseConfirm, false)
			})
			ui.Button(locales.ExportExitAnyway()).Style(style.TextColor(style.Palette.Danger)).OnClick(func() {
				a.setDialogFlag(&a.exportState.CloseConfirm, false)
				a.exportState.Busy = false
				if a.hasWindow() {
					a.win.Close()
				}
			})
		})
	})
}

// openExportFolder 用系统文件管理器定位最近导出的文件。
func (a *root) openExportFolder() {
	if a.exportState.Path == "" {
		return
	}
	reveal := app.RevealPath
	if a.revealPath != nil {
		reveal = a.revealPath
	}
	if err := reveal(a.exportState.Path); err != nil {
		a.exportState.Status = locales.ExportOpenFolderFailed(err.Error())
	}
}

// exportDefaultName 是导出保存框的默认文件名：YYYYMMDD-HHMM + 扩展名。
func exportDefaultName(now time.Time, ext string) string {
	return now.Format("20060102-1504") + ext
}

// pickExport 弹保存对话框（goroutine），选定后后台导出。
func (a *root) pickExport(format string, full bool, opt app.ExportOptions) {
	win := a.win
	if win == nil {
		return
	}
	go func() {
		ext := "." + format
		if format == "insert" {
			ext = ".sql"
		}
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent:      win,
			Title:       locales.ExportDialogTitle(),
			DefaultPath: exportDefaultName(time.Now(), ext),
		})
		if err != nil || path == "" {
			return
		}
		a.safeUpdate(win, func() {
			a.exportState.Status = ""
			a.exportState.Path = ""
			a.exportState.Busy = true
			a.exportState.Full.Set(full)
			a.exportState.Format.Set(format)
			a.exportState.Rows.Store(0)
			a.setDialogFlag(&a.exportState.CloseConfirm, false)
		})
		var progress func(int)
		if full {
			progress = func(n int) {
				a.exportState.Rows.Store(int64(n))
				a.safeUpdate(win, func() {})
			}
		}
		n, err := a.exportToProgress(path, format, full, opt, progress)
		a.safeUpdate(win, func() {
			a.exportState.Busy = false
			a.setDialogFlag(&a.exportState.CloseConfirm, false)
			if err != nil {
				a.exportState.Path = ""
				a.exportState.Status = locales.ExportFailed(err.Error())
				app.LogError("export", "failed", "path", path, "format", format, "err", err.Error())
				return
			}
			a.exportState.Path = path
			a.exportState.Status = locales.ExportDone(n, path)
			app.LogInfo("export", "done", "path", path, "format", format, "rows", n, "full", full)
		})
	}()
}

// pickExportSelection 弹保存对话框导出当前选区（行/列为结果下标）。
func (a *root) pickExportSelection(format string, rows, cols []int, opt app.ExportOptions) {
	win := a.win
	if win == nil {
		return
	}
	go func() {
		ext := "." + format
		if format == "insert" {
			ext = ".sql"
		}
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent:      win,
			Title:       locales.ExportSelectionDialogTitle(),
			DefaultPath: exportDefaultName(time.Now(), ext),
		})
		if err != nil || path == "" {
			return
		}
		a.safeUpdate(win, func() {
			a.exportState.Status = ""
			a.exportState.Path = ""
			a.exportState.Busy = true
			a.exportState.Full.Set(false)
			a.exportState.Format.Set(format)
			a.exportState.Rows.Store(0)
			a.setDialogFlag(&a.exportState.CloseConfirm, false)
		})
		n, err := a.exportSelectionTo(path, format, rows, cols, opt)
		a.safeUpdate(win, func() {
			a.exportState.Busy = false
			a.setDialogFlag(&a.exportState.CloseConfirm, false)
			if err != nil {
				a.exportState.Path = ""
				a.exportState.Status = locales.ExportFailed(err.Error())
				app.LogError("export", "selection failed", "path", path, "format", format, "err", err.Error())
				return
			}
			a.exportState.Path = path
			a.exportState.Status = locales.ExportSelectionDone(n, path)
			app.LogInfo("export", "selection done", "path", path, "format", format, "rows", n)
		})
	}()
}

// exportSelectionTo 同步导出选区（对话框之外的实现；测试直接调用）。
func (a *root) exportSelectionTo(path, format string, rows, cols []int, opt app.ExportOptions) (int, error) {
	r := a.currentRuntime().Result()
	if r == nil || !r.IsQuery {
		return 0, errors.New(locales.ExportNoResult())
	}
	table := ""
	if t, ok := a.rowTable(); ok {
		table = t
	}
	if format == "insert" && table == "" {
		return 0, errors.New(locales.ExportNoTable())
	}
	names := make([]string, len(cols))
	for i, col := range cols {
		names[i] = r.Columns[col]
	}
	data := make([][]any, len(rows))
	for i, row := range rows {
		rec := make([]any, len(cols))
		for j, col := range cols {
			rec[j] = cellAt(r.Rows[row], col)
		}
		data[i] = rec
	}
	return app.ExportRows(path, format, a.connKind(), table, names, data, opt)
}

// exportTo 同步导出（对话框之外的实现；测试直接调用）。
func (a *root) exportTo(path, format string, full bool, opt app.ExportOptions) (int, error) {
	return a.exportToProgress(path, format, full, opt, nil)
}

// exportToProgress 是 exportTo 的带进度版本；progress 在流式全量导出时按行数回调，
// 用于在界面上显示「正在导出」。非全量导出不回调。
func (a *root) exportToProgress(path, format string, full bool, opt app.ExportOptions, progress func(int)) (int, error) {
	kind := a.connKind()
	table := ""
	if _, ok := app.PageBody(a.tabs.LastExecSQL); ok {
		if t, ok := a.rowTable(); ok {
			table = t
		}
	}
	if format == "insert" && table == "" {
		return 0, errors.New(locales.ExportNoTable())
	}
	if full {
		streamer, ok := a.activeSession().(engine.RowStreamer)
		if !ok {
			return 0, errors.New(locales.ExportNoStream())
		}
		sql := a.tabs.LastExecSQL
		written := 0
		last := time.Now()
		stream := func(onCols func([]string) error, onRow func([]any) error) error {
			return streamer.Stream(context.Background(), sql, onCols, func(row []any) error {
				if err := onRow(row); err != nil {
					return err
				}
				written++
				if progress != nil && (written%500 == 0 || time.Since(last) >= 200*time.Millisecond) {
					last = time.Now()
					progress(written)
				}
				return nil
			})
		}
		n, err := app.ExportStream(path, format, kind, table, opt, stream)
		if progress != nil {
			progress(n)
		}
		return n, err
	}
	r := a.currentRuntime().Result()
	if r == nil || !r.IsQuery {
		return 0, errors.New(locales.ExportNoResult())
	}
	rows := make([][]any, len(r.Rows))
	copy(rows, r.Rows)
	return app.ExportRows(path, format, kind, table, r.Columns, rows, opt)
}
