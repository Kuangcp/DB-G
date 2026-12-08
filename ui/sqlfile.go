package ui

import (
	"context"
	"errors"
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

type sqlDumpState struct {
	Open         bool
	Busy         bool
	ConnID       string
	ConnName     string
	Kind         string
	Mode         int // app.DumpStructure / DumpData / DumpBoth
	Schemas      []string
	Selected     map[string]bool
	SchemasLoad  bool
	Path         string
	Encrypt      bool
	Passphrase   string
	ShowPass     bool
	Status       string
	StatusErr    bool
	CloseConfirm bool
	Cancel       context.CancelFunc
	ResultPath   string
	Tables       int
	Rows         int64
}

type sqlImportState struct {
	Open          bool
	Busy          bool
	ConnID        string
	ConnName      string
	Kind          string
	Path          string
	Encrypted     bool
	Passphrase    string
	ShowPass      bool
	Schemas       []string
	Target        string
	TargetLabels  []string
	SchemasLoad   bool
	ContinueOnErr bool
	Status        string
	StatusErr     bool
	CloseConfirm  bool
	Cancel        context.CancelFunc
	Statements    int64
	Tables        int
}

type schemaList struct {
	schemas []string
	active  string
}

func dumpFileName(name string) string {
	var b strings.Builder
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		b.WriteString("dump")
	}
	return b.String() + "_" + time.Now().Format("20060102_150405") + ".sql"
}

func dumpSchemaLabel(schema string) string {
	if schema == "" {
		return locales.DumpSQLiteDatabase()
	}
	return schema
}

func (a *root) openSQLDump(p app.ConnProfile) {
	if a.store == nil {
		a.toastError(locales.ConnStoreUnavailable())
		return
	}
	if meta, ok := engine.Meta(p.Kind); !ok || !meta.Dump {
		a.toastError(locales.DumpUnsupported())
		return
	}
	st := &a.sqlDump
	if st.Busy {
		return
	}
	st.Open = true
	a.bumpTabs()
	st.ConnID, st.ConnName, st.Kind = p.ID, p.Name, p.Kind
	st.Mode = int(app.DumpBoth)
	st.Schemas, st.Selected, st.SchemasLoad = nil, map[string]bool{}, false
	st.Path = dumpFileName(p.Name)
	st.Encrypt, st.Passphrase, st.ShowPass = false, "", false
	st.Status, st.StatusErr, st.CloseConfirm, st.Cancel = "", false, false, nil
	st.ResultPath, st.Tables, st.Rows = "", 0, 0
	if p.Kind == "sqlite" || p.Kind == "rqlite" {
		st.Schemas = []string{""}
		st.Selected[""] = true
		return
	}
	st.SchemasLoad = true
	st.Status = locales.DumpSchemaLoading()
	a.loadSQLSchemas(p)
}

func (a *root) openSQLImport(p app.ConnProfile) {
	if a.store == nil {
		a.toastError(locales.ConnStoreUnavailable())
		return
	}
	if meta, ok := engine.Meta(p.Kind); !ok || !meta.Dump {
		a.toastError(locales.DumpUnsupported())
		return
	}
	st := &a.sqlImport
	if st.Busy {
		return
	}
	st.Open = true
	a.bumpTabs()
	st.ConnID, st.ConnName, st.Kind = p.ID, p.Name, p.Kind
	st.Path, st.Encrypted, st.Passphrase, st.ShowPass = "", false, "", false
	st.Schemas, st.Target, st.TargetLabels, st.SchemasLoad = nil, "", nil, false
	st.ContinueOnErr = false
	st.Status, st.StatusErr, st.CloseConfirm, st.Cancel = "", false, false, nil
	st.Statements, st.Tables = 0, 0
	if p.Kind == "sqlite" || p.Kind == "rqlite" {
		st.Schemas = []string{""}
		st.TargetLabels = []string{locales.DumpSQLiteDatabase()}
		st.Target = ""
		return
	}
	st.SchemasLoad = true
	st.Status = locales.DumpSchemaLoading()
	a.loadSQLSchemas(p)
}

func (a *root) loadSQLSchemas(p app.ConnProfile) {
	runAsync(a, "sql-schemas-"+p.ID, func() (schemaList, error) {
		sess, err := engine.Open(engineProfile(p))
		if err != nil {
			return schemaList{}, err
		}
		defer sess.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := sess.Open(ctx); err != nil {
			return schemaList{}, err
		}
		lister, ok := sess.(engine.SchemaLister)
		if !ok {
			return schemaList{}, errors.New("datasource has no schema list")
		}
		schemas, err := lister.Schemas(ctx)
		if err != nil {
			return schemaList{}, err
		}
		active := ""
		if sw, ok := sess.(engine.SchemaSwitcher); ok {
			active, _ = sw.ActiveSchema(ctx)
		}
		return schemaList{schemas: schemas, active: active}, nil
	}, func(v schemaList, err error) {
		if a.sqlDump.ConnID == p.ID {
			st := &a.sqlDump
			st.SchemasLoad = false
			if err != nil {
				st.Status, st.StatusErr = locales.DumpSchemaLoadFailed(app.ErrorText(err)), true
			} else {
				st.Schemas = v.schemas
				st.Selected = map[string]bool{}
				pick := v.active
				if pick == "" && len(v.schemas) > 0 {
					pick = v.schemas[0]
				}
				for _, s := range v.schemas {
					st.Selected[s] = s == pick
				}
				st.Status = ""
			}
		}
		if a.sqlImport.ConnID == p.ID {
			st := &a.sqlImport
			st.SchemasLoad = false
			if err != nil {
				st.Status, st.StatusErr = locales.DumpSchemaLoadFailed(app.ErrorText(err)), true
			} else {
				st.Schemas = v.schemas
				st.TargetLabels = make([]string, len(v.schemas))
				for i, s := range v.schemas {
					st.TargetLabels[i] = dumpSchemaLabel(s)
				}
				st.Target = v.active
				if st.Target == "" && len(v.schemas) > 0 {
					st.Target = v.schemas[0]
				}
				st.Status = ""
			}
		}
	})
}

func (a *root) pickSQLDumpPath() {
	st := &a.sqlDump
	win := a.win
	if win == nil {
		return
	}
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent: win, Title: locales.DumpTitle(st.ConnName), DefaultPath: filepath.Base(st.Path),
		})
		if err != nil || path == "" {
			return
		}
		a.safeUpdate(win, func() { st.Path = path })
	}()
}

func (a *root) pickSQLImportPath() {
	st := &a.sqlImport
	win := a.win
	if win == nil {
		return
	}
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: win, Title: locales.ImportTitle(st.ConnName),
			Filters: []mygo.FileFilter{{Name: "SQL", Extensions: []string{"sql", "enc"}}},
		})
		if err != nil || len(paths) == 0 {
			return
		}
		path := paths[0]
		encrypted, derr := app.IsEncryptedDump(path)
		a.safeUpdate(win, func() {
			st.Path = path
			st.Encrypted = derr == nil && encrypted
			st.Passphrase = ""
			st.ShowPass = false
			st.StatusErr = false
			if derr != nil {
				st.Status, st.StatusErr = locales.ImportDetectFailed(derr.Error()), true
			} else {
				st.Status = ""
			}
		})
	}()
}

func (a *root) sqlDumpModal() {
	st := &a.sqlDump
	if !st.Open {
		return
	}
	p, _ := a.store.Get(st.ConnID)
	// TODO(mygo 1.0): legacyModal takes a signal in 1.0, not a pointer: keep st.Open in a *ui.Signal and pass it
	// TODO(mygo 1.0): legacyModal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	legacyModal(&st.Open, func() {
		ui.Column().Style(style.Gap(10)).Children(func() {
			ui.Text(locales.DumpTitle(st.ConnName)).Style(style.FontWeight(style.Bold), style.SingleLine(true))

			// SQLite/rqlite 只有一个隐含库，不占一行放一个无意义的复选框。
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !(len(st.Schemas) == 1 && st.Schemas[0] == "") {
				ui.Text(locales.DumpScope()).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
				if st.SchemasLoad {
					ui.Text(locales.DumpSchemaLoading()).Style(style.TextColor(style.Palette.TextMuted))
				} else if len(st.Schemas) == 0 {
					ui.Text(locales.DumpNoSchemas()).Style(style.TextColor(style.Palette.Danger))
				} else {
					ui.ScrollView().Style(style.Height(96)).Children(func() {
						ui.Column().Style(style.Gap(2)).Children(func() {
							for _, s := range st.Schemas {
								v := st.Selected[s]
								// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep v in a *ui.Signal and pass it
								// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
								if legacyChanged(ui.Checkbox(ptrSignal(&v), dumpSchemaLabel(s)).Disabled(st.Busy)) {
									st.Selected[s] = v
								}
							}
						})
					})
					ui.Row().Style(style.Gap(8)).Children(func() {
						// TODO(mygo 1.0): this handler changes st.Selected[s], which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
						ui.Button(locales.DumpScopeAll()).Disabled(st.Busy).OnClick(func() {
							for _, s := range st.Schemas {
								st.Selected[s] = true
							}
						})
						ui.Button(locales.DumpScopeNone()).Disabled(st.Busy).OnClick(func() {
							for _, s := range st.Schemas {
								st.Selected[s] = false
							}
						})
					})
				}
			}

			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(locales.DumpContent()).Style(style.Width(90), style.TextColor(style.Palette.TextMuted))
				mode := st.Mode
				// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep mode in a *ui.Signal and pass it
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if legacyChanged(ui.Segmented(ptrSignal(&mode), locales.DumpModeStructure(), locales.DumpModeData(), locales.DumpModeBoth()).
					Disabled(st.Busy)) {
					st.Mode = mode
				}
			})

			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(locales.DumpFile()).Style(style.Width(90), style.TextColor(style.Palette.TextMuted))
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep st.Path in a *ui.Signal and pass it
				ui.TextInput(ptrSignal(&st.Path)).Label(locales.DumpFile()).Style(style.Width(style.Fill), style.Height(style.Fill)).Disabled(st.Busy)
				ui.Button(locales.DumpBrowse()).Disabled(st.Busy).OnClick(func() {
					a.pickSQLDumpPath()
				})
			})

			// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep st.Encrypt in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			legacyChanged(ui.Checkbox(ptrSignal(&st.Encrypt), locales.DumpEncrypt()).Disabled(st.Busy))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if st.Encrypt {
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Text(locales.DumpPassphrase()).Style(style.Width(90), style.TextColor(style.Palette.TextMuted))
					passwordField(&st.Passphrase, &st.ShowPass, controlRadius(),
						locales.DumpPassphrase(), locales.DumpPassphrase(), nil).Disabled(st.Busy)
				})
				ui.Text(locales.DumpPassphraseHint()).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
			}

			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if st.Status != "" {
				color := style.Palette.TextMuted
				if st.StatusErr {
					color = style.Palette.Danger
				}
				ui.Text(st.Status).Style(style.FontSize(11), style.TextColor(color), style.SingleLine(true))
			}
			ui.Spacer()
			ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if st.ResultPath != "" && !st.Busy {
					// TODO(mygo 1.0): this handler changes st.Status, st.StatusErr, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					ui.Button(locales.DumpOpenFolder()).OnClick(func() {
						reveal := app.RevealPath
						if a.revealPath != nil {
							reveal = a.revealPath
						}
						if err := reveal(st.ResultPath); err != nil {
							st.Status, st.StatusErr = locales.DumpFailed(err.Error()), true
						}
					})
				}
				// TODO(mygo 1.0): this handler changes st.Open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button(locales.CommonCancel()).Disabled(st.Busy).OnClick(func() {
					st.Open = false
					a.bumpTabs()
				})
				ui.PrimaryButton(locales.DumpStart()).
					Disabled(st.Busy || st.SchemasLoad || !st.hasSelection() || p.ID == "").
					OnClick(func() {
						a.startSQLDump(p)
					})
			})
		})
	}).Style(style.Width(640), style.Height(520))
}

func (s *sqlDumpState) hasSelection() bool {
	for _, v := range s.Selected {
		if v {
			return true
		}
	}
	return false
}

// sqlFileUpdate 在 headless（无窗口）时同步写状态，有窗口时回投 UI 线程。
func (a *root) sqlFileUpdate(win *mygo.Window, fn func()) {
	if win == nil {
		fn()
		return
	}
	a.safeUpdate(win, fn)
}

func (a *root) startSQLDump(p app.ConnProfile) {
	st := &a.sqlDump
	if st.Busy || p.ID == "" {
		return
	}
	var schemas []string
	for _, s := range st.Schemas {
		if st.Selected[s] {
			schemas = append(schemas, s)
		}
	}
	if len(schemas) == 0 {
		st.Status, st.StatusErr = locales.DumpNoSchemas(), true
		return
	}
	if strings.TrimSpace(st.Path) == "" {
		st.Status, st.StatusErr = locales.DumpNeedPath(), true
		return
	}
	if st.Encrypt && st.Passphrase == "" {
		st.Status, st.StatusErr = locales.DumpNeedPassphrase(), true
		return
	}
	opt := app.DumpOptions{
		Kind: p.Kind, Schemas: schemas, Mode: app.DumpMode(st.Mode),
		Passphrase: st.Passphrase,
	}
	if !st.Encrypt {
		opt.Passphrase = ""
	}
	ctx, cancel := context.WithCancel(context.Background())
	st.Cancel = cancel
	st.Busy = true
	st.StatusErr = false
	st.Status = locales.DumpPlanning()
	win := a.win
	var existing engine.Session
	if p.Kind == "sqlite" && p.Path == ":memory:" {
		existing = a.sessionFor(p.ID)
	}
	a.runBackground(func() {
		var res app.DumpResult
		var err error
		sess := existing
		closeSess := false
		if sess == nil {
			sess, err = engine.Open(engineProfile(p))
			if err == nil {
				openCtx, openCancel := context.WithTimeout(ctx, 5*time.Second)
				err = sess.Open(openCtx)
				openCancel()
				if err != nil {
					_ = sess.Close()
					sess = nil
				}
			}
			closeSess = sess != nil
		}
		if err == nil && sess == nil {
			err = errors.New("datasource is not connected")
		}
		if sess != nil {
			if closeSess {
				defer sess.Close()
			}
			res, err = app.WriteDumpFile(ctx, st.Path, sess, opt, func(pr app.DumpProgress) {
				a.sqlFileUpdate(win, func() {
					st.Status = locales.DumpProgress(pr.Index, pr.Total, pr.Object, int(pr.Rows))
					st.StatusErr = false
				})
			})
		}
		a.sqlFileUpdate(win, func() {
			st.Busy = false
			st.Cancel = nil
			st.CloseConfirm = false
			if err != nil {
				st.Status, st.StatusErr = locales.DumpFailed(app.ErrorText(err)), true
				app.LogError("export", "dump failed", "conn", p.Name, "err", err.Error())
				return
			}
			st.ResultPath = st.Path
			st.Tables, st.Rows = res.Tables, res.Rows
			st.Status, st.StatusErr = locales.DumpDone(res.Tables, int(res.Rows), st.Path), false
			app.LogInfo("export", "dump", "conn", p.Name, "kind", p.Kind, "schemas", strings.Join(schemas, ","),
				"tables", res.Tables, "rows", res.Rows, "encrypted", st.Encrypt)
		})
	}, func() {})
}

func (a *root) sqlImportModal() {
	st := &a.sqlImport
	if !st.Open {
		return
	}
	p, _ := a.store.Get(st.ConnID)
	// TODO(mygo 1.0): legacyModal takes a signal in 1.0, not a pointer: keep st.Open in a *ui.Signal and pass it
	// TODO(mygo 1.0): legacyModal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	legacyModal(&st.Open, func() {
		ui.Column().Style(style.Gap(10)).Children(func() {
			ui.Text(locales.ImportTitle(st.ConnName)).Style(style.FontWeight(style.Bold), style.SingleLine(true))

			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(locales.DumpFile()).Style(style.Width(90), style.TextColor(style.Palette.TextMuted))
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep st.Path in a *ui.Signal and pass it
				ui.TextInput(ptrSignal(&st.Path)).Label(locales.DumpFile()).Style(style.Width(style.Fill), style.Height(style.Fill)).Disabled(st.Busy)
				ui.Button(locales.DumpBrowse()).Disabled(st.Busy).OnClick(func() {
					a.pickSQLImportPath()
				})
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if st.Path != "" {
				kind := locales.ImportKindPlain()
				if st.Encrypted {
					kind = locales.ImportKindEncrypted()
				}
				ui.Text(kind).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
			}

			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if st.Encrypted {
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Text(locales.DumpPassphrase()).Style(style.Width(90), style.TextColor(style.Palette.TextMuted))
					passwordField(&st.Passphrase, &st.ShowPass, controlRadius(),
						locales.DumpPassphrase(), locales.DumpPassphrase(), nil).Disabled(st.Busy)
				})
			}

			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(st.Schemas) > 1 {
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Text(locales.ImportTarget()).Style(style.Width(90), style.TextColor(style.Palette.TextMuted))
					selected := st.Target
					if selected == "" {
						selected = st.Schemas[0]
					}
					labels := st.TargetLabels
					selLabel := dumpSchemaLabel(selected)
					// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep selLabel in a *ui.Signal and pass it
					// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
					if legacyChanged(ui.Select(ptrSignal(&selLabel), labels).Label(locales.ImportTarget()).Style(style.Width(style.Fill), style.Height(style.Fill)).Disabled(st.Busy)) {
						for i, label := range labels {
							if label == selLabel {
								st.Target = st.Schemas[i]
								break
							}
						}
					}
				})
			}

			// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep st.ContinueOnErr in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			legacyChanged(ui.Checkbox(ptrSignal(&st.ContinueOnErr), locales.ImportContinueOnError()).Disabled(st.Busy))
			ui.Text(locales.ImportWarning()).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))

			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if st.Status != "" {
				color := style.Palette.TextMuted
				if st.StatusErr {
					color = style.Palette.Danger
				}
				ui.Text(st.Status).Style(style.FontSize(11), style.TextColor(color), style.SingleLine(true))
			}
			ui.Spacer()
			ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
				// TODO(mygo 1.0): this handler changes st.Open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button(locales.CommonCancel()).Disabled(st.Busy).OnClick(func() {
					st.Open = false
					a.bumpTabs()
				})
				ui.PrimaryButton(locales.ImportStart()).
					Disabled(st.Busy || st.SchemasLoad || st.Path == "" || p.ID == "").OnClick(func() {
					a.startSQLImport(p)
				})
			})
		})
	}).Style(style.Width(640), style.Height(480))
}

func (a *root) startSQLImport(p app.ConnProfile) {
	st := &a.sqlImport
	if st.Busy || p.ID == "" {
		return
	}
	if strings.TrimSpace(st.Path) == "" {
		st.Status, st.StatusErr = locales.ImportNeedFile(), true
		return
	}
	if enc, err := app.IsEncryptedDump(st.Path); err == nil {
		st.Encrypted = enc
	}
	if st.Encrypted && st.Passphrase == "" {
		st.Status, st.StatusErr = locales.ImportNeedPassphrase(), true
		return
	}
	opt := app.ImportOptions{
		Kind: p.Kind, Schema: st.Target, Passphrase: st.Passphrase,
		ContinueOnError: st.ContinueOnErr,
	}
	ctx, cancel := context.WithCancel(context.Background())
	st.Cancel = cancel
	st.Busy = true
	st.StatusErr = false
	st.Status = locales.DumpPlanning()
	win := a.win
	var existing engine.Session
	if p.Kind == "sqlite" && p.Path == ":memory:" {
		existing = a.sessionFor(p.ID)
	}
	a.runBackground(func() {
		var res app.ImportResult
		var err error
		sess := existing
		closeSess := false
		if sess == nil {
			sess, err = engine.Open(engineProfile(p))
			if err == nil {
				openCtx, openCancel := context.WithTimeout(ctx, 5*time.Second)
				err = sess.Open(openCtx)
				openCancel()
				if err != nil {
					_ = sess.Close()
					sess = nil
				}
			}
			closeSess = sess != nil
		}
		if err == nil && sess == nil {
			err = errors.New("datasource is not connected")
		}
		if sess != nil {
			if closeSess {
				defer sess.Close()
			}
			res, err = app.ImportSQLFile(ctx, st.Path, sess, opt, func(pr app.ImportProgress) {
				a.sqlFileUpdate(win, func() {
					st.Status = locales.ImportProgress(int(pr.Statements), int(pr.Bytes), int(pr.TotalBytes), pr.Line)
					st.Statements, st.Tables = pr.Statements, pr.Tables
				})
			})
		}
		a.sqlFileUpdate(win, func() {
			st.Busy = false
			st.Cancel = nil
			st.CloseConfirm = false
			if err != nil {
				var ie *app.ImportError
				switch {
				case errors.As(err, &ie):
					st.Status = locales.ImportFailed(ie.Index, ie.Line, app.ErrorText(ie.Err))
				case errors.Is(err, app.ErrImportEmpty):
					st.Status = locales.ImportNoStatements()
				case errors.Is(err, app.ErrWrongPassphrase):
					st.Status = locales.ImportWrongPassphrase()
				case errors.Is(err, app.ErrCorruptDump):
					st.Status = locales.ImportCorruptFile()
				case errors.Is(err, app.ErrImportOpenTransaction):
					st.Status = locales.ImportOpenTransaction()
				default:
					st.Status = locales.ImportFailed(0, 0, app.ErrorText(err))
				}
				st.StatusErr = true
				app.LogError("import", "sql failed", "conn", p.Name, "err", err.Error())
				return
			}
			st.Statements, st.Tables = res.Statements, res.Tables
			st.Status, st.StatusErr = locales.ImportDone(int(res.Statements), res.Tables), false
			if len(res.Warnings) > 0 {
				st.Status += " · " + locales.ImportWarnings(len(res.Warnings))
			}
			a.closeViewersOf(p.ID)
			a.refreshConnMeta(p.ID)
			a.tree.Expand[p.ID] = true
			app.LogInfo("import", "sql", "conn", p.Name, "kind", p.Kind, "statements", res.Statements,
				"tables", res.Tables, "failed", res.Failed, "encrypted", st.Encrypted)
		})
	}, func() {})
}

func (a *root) sqlDumpCloseModal() {
	st := &a.sqlDump
	if !st.CloseConfirm {
		return
	}
	// TODO(mygo 1.0): legacyModal takes a signal in 1.0, not a pointer: keep st.CloseConfirm in a *ui.Signal and pass it
	// TODO(mygo 1.0): legacyModal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	legacyModal(&st.CloseConfirm, func() {
		ui.Text(locales.DumpCloseConfirm()).Style(style.FontWeight(style.Bold))
		ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
			// TODO(mygo 1.0): this handler changes st.CloseConfirm, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.DumpContinue()).OnClick(func() {
				st.CloseConfirm = false
			})
			// TODO(mygo 1.0): this handler changes st.Busy, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.DumpExitAnyway()).Style(style.TextColor(style.Palette.Danger)).OnClick(func() {
				st.CloseConfirm, st.Busy = false, false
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

func (a *root) sqlImportCloseModal() {
	st := &a.sqlImport
	if !st.CloseConfirm {
		return
	}
	// TODO(mygo 1.0): legacyModal takes a signal in 1.0, not a pointer: keep st.CloseConfirm in a *ui.Signal and pass it
	// TODO(mygo 1.0): legacyModal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	legacyModal(&st.CloseConfirm, func() {
		ui.Text(locales.ImportCloseConfirm()).Style(style.FontWeight(style.Bold))
		ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
			// TODO(mygo 1.0): this handler changes st.CloseConfirm, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.ImportContinue()).OnClick(func() {
				st.CloseConfirm = false
			})
			// TODO(mygo 1.0): this handler changes st.Busy, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.ImportExitAnyway()).Style(style.TextColor(style.Palette.Danger)).OnClick(func() {
				st.CloseConfirm, st.Busy = false, false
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
