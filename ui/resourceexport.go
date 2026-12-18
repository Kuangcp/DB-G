package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

type resourceExportState struct {
	Open         bool
	Busy         bool
	ConnID       string
	ConnName     string
	Kind         string
	Path         *ui.Signal[string]
	Status       string
	StatusErr    bool
	CloseConfirm bool
	Cancel       context.CancelFunc
	ResultPath   string
	Keys         int
	Bytes        int64
}

func newResourceExportState() resourceExportState {
	return resourceExportState{Path: ui.NewSignal("")}
}

func resourceExportFileName(name string) string {
	var b strings.Builder
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		b.WriteString("config")
	}
	return b.String() + "_etcd_" + time.Now().Format("20060102_150405") + ".json"
}

func (a *root) openResourceExport(p app.ConnProfile) {
	if meta, ok := engine.Meta(p.Kind); !ok || !meta.ResourceExport {
		a.toastError(locales.ResourceExportUnsupported())
		return
	}
	st := &a.resourceExport
	if st.Busy {
		return
	}
	a.setDialogFlag(&st.Open, true)
	a.bumpOverlay()
	st.ConnID, st.ConnName, st.Kind = p.ID, p.Name, p.Kind
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = "."
	}
	st.Path.Set(filepath.Join(home, resourceExportFileName(p.Name)))
	st.Status, st.StatusErr, st.CloseConfirm, st.Cancel = "", false, false, nil
	st.ResultPath, st.Keys, st.Bytes = "", 0, 0
	a.resultChanged()
}

func (a *root) pickResourceExportPath() {
	st := &a.resourceExport
	win := a.win
	if win == nil {
		return
	}
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent: win, Title: locales.ResourceExportTitle(st.ConnName),
			DefaultPath: st.Path.Peek(),
			Filters:     []mygo.FileFilter{{Name: "JSON", Extensions: []string{"json"}}},
		})
		if err != nil || path == "" {
			return
		}
		a.safeUpdate(win, func() { st.Path.Set(path) })
	}()
}

func (a *root) resourceExportModal() {
	if a.store == nil {
		return
	}
	st := &a.resourceExport
	p, _ := a.store.Get(st.ConnID)
	ui.Dialog(a.dialogFlag(&st.Open), func(panel ui.Element) {
		panel.Style(style.Width(680), style.MaxWidth(760))
		ui.Dynamic(func() {
			a.resultVersion.Get()
			ui.Column().Style(style.Gap(10)).Children(func() {
				ui.Text(locales.ResourceExportTitle(st.ConnName)).
					Style(style.FontWeight(style.Bold), style.SingleLine(true))
				ui.Text(locales.ResourceExportHint()).
					Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.Wrap(true))
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Text(locales.ResourceExportFile()).Style(style.Width(80), style.TextColor(style.Palette.TextMuted))
					ui.TextInput(st.Path).Label(locales.ResourceExportFile()).
						Style(style.Width(style.Fill), style.Height(style.Fill)).Disabled(st.Busy)
					ui.Button(locales.ResourceExportBrowse()).Disabled(st.Busy).OnClick(func() {
						a.pickResourceExportPath()
					})
				})
				if st.Status != "" {
					color := style.Palette.TextMuted
					if st.StatusErr {
						color = style.Palette.Danger
					}
					ui.Text(st.Status).Style(style.FontSize(11), style.TextColor(color), style.SingleLine(true)).
						Tooltip(st.Status)
				}
				ui.Spacer()
				ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
					if st.ResultPath != "" && !st.Busy {
						ui.Button(locales.DumpOpenFolder()).OnClick(func() {
							reveal := app.RevealPath
							if a.revealPath != nil {
								reveal = a.revealPath
							}
							if err := reveal(st.ResultPath); err != nil {
								st.Status, st.StatusErr = locales.ResourceExportFailed(err.Error()), true
							}
						})
					}
					if st.Busy {
						ui.Button(locales.ResourceExportCancel()).OnClick(func() {
							if st.Cancel != nil {
								st.Cancel()
							}
						})
					} else {
						ui.Button(locales.CommonCancel()).OnClick(func() {
							a.setDialogFlag(&st.Open, false)
							a.bumpOverlay()
						})
					}
					ui.PrimaryButton(locales.ResourceExportStart()).
						Disabled(st.Busy || p.ID == "").
						OnClick(func() { a.startResourceExport(p) })
				})
			})
		})
	})
}

func (a *root) startResourceExport(p app.ConnProfile) {
	st := &a.resourceExport
	if st.Busy || p.ID == "" {
		return
	}
	path := strings.TrimSpace(st.Path.Peek())
	if path == "" {
		st.Status, st.StatusErr = locales.ResourceExportNeedPath(), true
		a.resultChanged()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	st.Cancel = cancel
	st.Busy = true
	st.StatusErr = false
	st.Status = locales.ResourceExportProgress(0, 0)
	a.resultChanged()
	win := a.win
	update := func(fn func()) {
		if win == nil {
			fn()
			return
		}
		a.safeUpdate(win, fn)
	}
	a.runBackground(func() {
		var (
			res    app.ResourceExportResult
			err    error
			opened bool
		)
		sess, openErr := engine.Open(engineProfile(p))
		if openErr != nil {
			err = openErr
		} else {
			openCtx, openCancel := context.WithTimeout(ctx, 5*time.Second)
			err = sess.Open(openCtx)
			openCancel()
			opened = err == nil
			if opened {
				res, err = app.WriteResourceExportFile(ctx, path, sess, "", engine.ResourceExportOptions{Format: "json"},
					func(pr app.ResourceExportProgress) {
						update(func() {
							st.Keys, st.Bytes = pr.Keys, pr.Bytes
							st.Status, st.StatusErr = locales.ResourceExportProgress(pr.Keys, int(pr.Bytes)), false
						})
					})
			}
			_ = sess.Close()
		}
		update(func() {
			st.Busy = false
			st.Cancel = nil
			a.setDialogFlag(&st.CloseConfirm, false)
			if err != nil {
				if errors.Is(err, context.Canceled) {
					st.Status, st.StatusErr = locales.ResourceExportCanceled(), false
				} else {
					st.Status, st.StatusErr = locales.ResourceExportFailed(app.ErrorText(err)), true
					app.LogError("export", "config failed", "conn", p.Name, "kind", p.Kind, "err", err.Error())
				}
				return
			}
			st.Keys, st.Bytes = res.Keys, res.Bytes
			st.ResultPath = path
			st.Status, st.StatusErr = locales.ResourceExportDone(res.Keys, path), false
			app.LogInfo("export", "config done", "conn", p.Name, "kind", p.Kind, "keys", res.Keys, "bytes", res.Bytes)
		})
	}, func() {})
}

func (a *root) resourceExportCloseModal() {
	st := &a.resourceExport
	open := a.dialogFlag(&st.CloseConfirm)
	if !open.Get() {
		return
	}
	ui.Dialog(open, func(panel ui.Element) {
		ui.Text(locales.ResourceExportCloseConfirm()).Style(style.FontWeight(style.Bold))
		ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
			ui.Button(locales.ResourceExportContinue()).OnClick(func() {
				a.setDialogFlag(&st.CloseConfirm, false)
			})
			ui.Button(locales.ResourceExportExitAnyway()).Style(style.TextColor(style.Palette.Danger)).OnClick(func() {
				a.setDialogFlag(&st.CloseConfirm, false)
				st.Busy = false
				if st.Cancel != nil {
					st.Cancel()
				}
				if a.win != nil {
					a.win.Close()
				}
			})
		})
	})
}
