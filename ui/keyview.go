package ui

import (
	"context"
	"encoding/base64"
	"fmt"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"
	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

type keyTab struct {
	id     string
	connID string
	db     string
	key    string

	typ        string
	value      *engine.KeyValue
	list       ui.ListState
	stringView *myeditor.State
	loading    bool
	err        string
	seq        uint64
	offset     int
	pageSize   int
	full       bool // 本次读取是否要求完整 string 值

	edit       *keyEditState
	conflict   bool
	conflictOp string
	saving     bool
	ttlOpen    bool
	ttlText    string
	ttlErr     string
	renameOpen bool
	renameText string
	deleteOpen bool
}

func (t *keyTab) tempID() string     { return t.id }
func (t *keyTab) tempConnID() string { return t.connID }

func keyTabID(connID, db, key string) string {
	return "key|" + connID + "|" + db + "|" + base64.RawURLEncoding.EncodeToString([]byte(key))
}

func (a *root) keyByID(id string) *keyTab {
	t, _ := a.tabs.TempTabs[id].(*keyTab)
	return t
}

func (a *root) activeKeyTab() *keyTab {
	return a.keyByID(a.tabs.ActiveTemp)
}

func (a *root) openKeyTab(p app.ConnProfile, db, key string) {
	id := keyTabID(p.ID, db, key)
	if a.tabs.TempTabs == nil {
		a.tabs.TempTabs = map[string]tempTab{}
	}
	t := a.keyByID(id)
	if t == nil {
		t = &keyTab{id: id, connID: p.ID, db: db, key: key, pageSize: keyspacePageSize}
		a.tabs.TempTabs[id] = t
		a.tabs.TempOrder = append(a.tabs.TempOrder, id)
		app.LogInfo("catalog", "key tab open", "conn", p.Name, "key", key)
	}
	a.activateKeyTab(id)
}

func (a *root) activateKeyTab(id string) {
	t := a.keyByID(id)
	if t == nil {
		return
	}
	if a.tabs.ActiveTemp == id {
		return
	}
	if a.viewerActive() {
		a.leaveViewer()
	}
	a.tabs.ActiveTemp = id
	a.stopInlineEdit()
	a.edit.CellOpen, a.edit.PreviewOpen, a.grid.filterOpen = false, false, false
	a.ensureKeyTab(t)
}

func (a *root) ensureKeyTab(t *keyTab) {
	if t.value == nil && !t.loading && t.err == "" {
		a.loadKeyTab(t, 0, "", "")
	}
}

func (a *root) closeKeyTab(id string) {
	t := a.keyByID(id)
	if t == nil {
		return
	}
	delete(a.tabs.TempTabs, id)
	for i, v := range a.tabs.TempOrder {
		if v == id {
			a.tabs.TempOrder = append(a.tabs.TempOrder[:i], a.tabs.TempOrder[i+1:]...)
			break
		}
	}
	if a.tabs.ActiveTemp == id {
		a.tabs.ActiveTemp = ""
		if a.tabs.ConsoleGrid == nil {
			a.tabs.ConsoleGrid = newGridState()
		}
		a.grid = a.tabs.ConsoleGrid
	}
	app.LogInfo("catalog", "key tab close", "key", t.key)
}

// closeTempTab 关闭任意临时标签（表视图/键查看器）。
func (a *root) closeTempTab(id string) {
	if a.monitorByID(id) != nil {
		a.closeMonitorTabID(id)
		return
	}
	if a.viewerByID(id) != nil {
		a.closeViewerTab(id)
		return
	}
	if a.keyByID(id) != nil {
		a.closeKeyTab(id)
		return
	}
	a.closeDBTab(id)
}

func (a *root) leaveTemp() {
	if a.viewerActive() {
		a.leaveViewer()
		return
	}
	if a.activeDBTab() != nil || a.activeKeyTab() != nil || a.activeMonitorTab() != nil {
		a.closeActiveTemp()
	}
}

func (a *root) closeActiveTemp() {
	a.tabs.ActiveTemp = ""
	if a.tabs.ConsoleGrid == nil {
		a.tabs.ConsoleGrid = newGridState()
	}
	a.grid = a.tabs.ConsoleGrid
	a.stopInlineEdit()
	a.edit.CellOpen, a.edit.PreviewOpen, a.grid.filterOpen = false, false, false
}

func (a *root) tempActive() bool { return a.tabs.ActiveTemp != "" }

func (a *root) loadKeyTab(t *keyTab, offset int, cursor, after string) {
	if t.loading {
		return
	}
	sess := a.sessionFor(t.connID)
	scanner, ok := sess.(engine.KeyScanner)
	if !ok {
		t.err = locales.TreeUnsupported()
		return
	}
	if offset < 0 {
		offset = 0
	}
	t.loading = true
	t.err = ""
	t.seq++
	seq := t.seq
	var kv *engine.KeyValue
	var err error
	limit := t.pageSize
	if t.full {
		limit = -1
	}
	a.runBackground(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		kv, err = scanner.ReadKey(ctx, t.db, t.key, cursor, after, offset, limit)
	}, func() {
		if a.tabs.TempTabs[t.id] != t || seq != t.seq {
			return
		}
		t.loading = false
		if err != nil {
			t.err = app.ErrorText(err)
			return
		}
		t.value = kv
		t.typ = kv.Type
		t.offset = offset
		t.list = ui.ListState{}
		if kv.Type == "string" {
			text := ""
			if len(kv.Rows) > 0 && len(kv.Rows[0]) > 0 {
				text = fmt.Sprint(kv.Rows[0][0])
			}
			if t.stringView == nil {
				t.stringView = &myeditor.State{
					Buffer:       myeditor.NewBuffer(text),
					ReadOnly:     true,
					LineNumbers:  myeditor.LineNumbersOff,
					NoActiveLine: true,
					NoFolding:    true,
				}
			} else {
				t.stringView.Buffer.Reset(text)
			}
		}
	})
}

func (a *root) keyReload(t *keyTab) {
	t.full = false
	t.edit = nil
	t.conflict, t.conflictOp, t.err = false, "", ""
	a.loadKeyTab(t, 0, "", "")
}

func (a *root) keyLoadFull(t *keyTab) {
	t.full = true
	a.loadKeyTab(t, 0, "", "")
}

func (a *root) keyNext(t *keyTab) {
	if t.value == nil || t.value.Done {
		return
	}
	switch t.value.Type {
	case "hash", "set":
		a.loadKeyTab(t, 0, t.value.Cursor, "")
	case "stream":
		a.loadKeyTab(t, 0, "", t.value.After)
	default:
		a.loadKeyTab(t, t.offset+t.pageSize, "", "")
	}
}

func (a *root) keyPrev(t *keyTab) {
	if t.offset <= 0 {
		return
	}
	offset := t.offset - t.pageSize
	if offset < 0 {
		offset = 0
	}
	a.loadKeyTab(t, offset, "", "")
}

func (a *root) keyPane(c *ui.Context, t *keyTab) {
	th := c.Theme()
	ui.Column(c).Fill().Gap(8).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			typ := t.typ
			if typ == "" && t.value != nil {
				typ = t.value.Type
			}
			if typ != "" {
				ui.Badge(c, keyTypeLabel(typ))
			}
			ui.Text(c, displayKey(t.key)).Bold().SingleLine()
			ui.Spacer(c)
			if t.value != nil {
				if t.value.TTL > 0 {
					ui.Text(c, "TTL "+formatDuration(t.value.TTL)).FontSize(11.5).TextColor(th.TextMuted)
				} else if t.value.Type != "none" {
					ui.Text(c, locales.KeyPersistent()).FontSize(11.5).TextColor(th.TextMuted)
				}
				if t.value.Size >= 0 {
					ui.Text(c, locales.KeySize()+" "+humanBytes(t.value.Size)).FontSize(11.5).TextColor(th.TextMuted)
				}
				if t.value.Encoding != "" {
					ui.Text(c, locales.KeyEncoding()+" "+t.value.Encoding).FontSize(11.5).TextColor(th.TextMuted)
				}
			}
			if iconButtonPlain(c, iconRefresh, locales.KeyspaceRefresh(), th.TextMuted).Clicked() {
				a.keyReload(t)
			}
		})
		if t.value != nil && t.value.Type != "none" {
			mutable := a.keyEditable(t)
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				if t.edit != nil {
					if ui.Button(c, locales.KeySave()).Clicked() {
						a.keySave(t, false)
					}
					if ui.Button(c, locales.KeyCancel()).Clicked() {
						a.keyCancelEdit(t)
					}
				} else if mutable && keyEditableType(t.value.Type) {
					if ui.Button(c, locales.KeyEdit()).Clicked() {
						a.keyBeginEdit(t)
					}
				}
				if mutable {
					if ui.Button(c, locales.KeyTTL()).Clicked() {
						t.ttlOpen, t.ttlErr = !t.ttlOpen, ""
						if t.ttlOpen && t.value.TTL > 0 {
							t.ttlText = strconv.Itoa(int(t.value.TTL / time.Second))
						} else {
							t.ttlText = ""
						}
					}
					if ui.Button(c, locales.KeyRename()).Clicked() {
						t.renameOpen = !t.renameOpen
						t.renameText = t.key
					}
					if ui.Button(c, locales.KeyDelete()).TextColor(th.Danger).Clicked() {
						t.deleteOpen = true
					}
				}
			})
		}
		if t.conflict {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, locales.KeyConflict()).TextColor(th.Danger)
				label := locales.KeyForce()
				if t.conflictOp == "save" {
					label = locales.KeyForceSave()
				}
				if ui.Button(c, label).Clicked() {
					a.keyForceConflict(t)
				}
			})
		}
		if t.ttlOpen {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, locales.KeyTTL()).FontSize(12).TextColor(th.TextMuted)
				ui.TextInput(c, &t.ttlText).Placeholder(locales.KeyTTLPlaceholder()).Width(220)
				if ui.Button(c, locales.KeyApply()).Clicked() {
					a.keyTTLApply(t, false)
				}
				if ui.Button(c, locales.KeyCancel()).Clicked() {
					t.ttlOpen, t.ttlErr = false, ""
				}
				if t.ttlErr != "" {
					ui.Text(c, t.ttlErr).FontSize(11).TextColor(th.Danger).SingleLine()
				}
			})
		}
		if t.renameOpen {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, locales.KeyRename()).FontSize(12).TextColor(th.TextMuted)
				ui.TextInput(c, &t.renameText).Placeholder(locales.KeyRenamePlaceholder()).Fill()
				if ui.Button(c, locales.KeyApply()).Clicked() {
					a.keyRenameApply(t, false)
				}
				if ui.Button(c, locales.KeyCancel()).Clicked() {
					t.renameOpen = false
				}
			})
		}
		if t.deleteOpen {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, locales.KeyDeleteConfirm()).TextColor(th.Danger)
				if ui.Button(c, locales.KeyDeleteConfirmAction()).TextColor(th.Danger).Clicked() {
					a.keyDelete(t, false)
				}
				if ui.Button(c, locales.KeyCancel()).Clicked() {
					t.deleteOpen = false
				}
			})
		}
		if t.err != "" {
			ui.Text(c, t.err).TextColor(th.Danger)
		}
		switch {
		case t.loading:
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spinner(c)
				ui.Text(c, locales.TreeLoadingMeta()).FontSize(12).TextColor(th.TextMuted)
			})
		case t.value == nil:
			ui.Text(c, locales.TreeLoadingMeta()).TextColor(th.TextMuted)
		case t.edit != nil:
			if t.value.Type == "string" {
				a.keyEditString(c, t)
			} else {
				a.keyEditTable(c, t)
			}
		case t.value.Type == "none":
			ui.Text(c, locales.KeyMissing()).TextColor(th.TextMuted)
		case t.value.Type == "string":
			if t.value.Truncated {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Badge(c, locales.KeyTruncated(keyValueLen(t.value)))
					if ui.Button(c, locales.KeyLoadFull()).Clicked() {
						a.keyLoadFull(t)
					}
				})
			}
			if t.stringView != nil {
				myeditor.View(c, t.stringView).Grow(1).FillWidth()
			}
		default:
			a.keyValueTable(c, t)
		}
	})
}

func keyValueLen(kv *engine.KeyValue) int {
	if len(kv.Rows) > 0 && len(kv.Rows[0]) > 0 {
		return len(fmt.Sprint(kv.Rows[0][0]))
	}
	return 0
}

func (a *root) keyValueTable(c *ui.Context, t *keyTab) {
	kv := t.value
	if kv == nil || len(kv.Columns) == 0 {
		return
	}
	cols := make([]ui.TableColumn, len(kv.Columns))
	for i, name := range kv.Columns {
		cols[i] = ui.TableColumn{Title: name, ID: name, Width: keyColumnWidth(name)}
	}
	ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
		if (kv.Type == "list" || kv.Type == "zset") && t.offset > 0 {
			if ui.Button(c, locales.KeyPrevious()).Clicked() {
				a.keyPrev(t)
			}
		}
		if !kv.Done {
			if ui.Button(c, locales.KeyNext()).Clicked() {
				a.keyNext(t)
			}
		}
		if kv.Total >= 0 {
			ui.Text(c, locales.KeyTotal(int(kv.Total))).FontSize(11.5).TextColor(c.Theme().TextMuted)
		}
		ui.Spacer(c)
	})
	ui.Table(c.Key("keyvalue:"+t.id), &t.list, cols, len(kv.Rows), func(row, col int) {
		if row < 0 || row >= len(kv.Rows) || col >= len(kv.Rows[row]) {
			return
		}
		ui.Text(c, cellTextDisplay(kv.Rows[row][col])).SingleLine()
	}).Grow(1).FillWidth()
}

func keyColumnWidth(name string) float32 {
	switch name {
	case "index", "score":
		return 90
	case "id":
		return 180
	case "field", "member":
		return 220
	}
	return 320
}

func (a *root) keyTabButton(c *ui.Context, t *keyTab, first bool) ui.Element {
	th := c.Theme()
	size := a.tabFontSize()
	height := a.tabContentHeight(c)
	active := a.tabs.ActiveTemp == t.id
	btn := ui.ButtonBase(c).Label(t.key).Gap(5).Height(height).Padding(2, 9)
	if !first {
		btn.BorderWidth(0, 0, 0, 1).BorderColor(th.Border)
	}
	if active {
		btn.Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 2}, th.Accent, 0)
		})
	} else if btn.Hovered() {
		btn.Background(th.SurfaceHover)
	}
	btn.Children(func() {
		ui.Icon(c, iconHash).FontSize(size).TextColor(th.TextMuted)
		txt := ui.Text(c, displayKey(t.key)).FontSize(size).SingleLine()
		if active {
			txt.Bold()
		}
	})
	btn.Tooltip(t.key)
	if btn.Clicked() {
		a.activateKeyTab(t.id)
	}
	btn.ContextMenu(func(m *ui.Menu) {
		if m.Item(locales.KeyspaceRefresh()).Chosen() {
			a.keyReload(t)
		}
		if m.Item(locales.CommonClose()).Chosen() {
			a.closeKeyTab(t.id)
		}
	})
	return btn
}

func (a *root) tabPanelKeyRow(c *ui.Context, t *keyTab, collapsed bool) ui.Element {
	th := c.Theme()
	active := a.tabs.ActiveTemp == t.id
	row := a.tabPanelRowFrame(c, displayKey(t.key), collapsed, active)
	row.Tooltip(t.key)
	row.Children(func() {
		ui.Icon(c, iconHash).FontSize(15).TextColor(th.TextMuted)
		if collapsed {
			return
		}
		txt := ui.Text(c, displayKey(t.key)).FontSize(a.tabFontSize()).SingleLine()
		if active {
			txt.Bold()
		}
	})
	if row.Clicked() {
		a.activateKeyTab(t.id)
	}
	row.ContextMenu(func(m *ui.Menu) {
		if m.Item(locales.KeyspaceRefresh()).Chosen() {
			a.keyReload(t)
		}
		if m.Item(locales.CommonClose()).Chosen() {
			a.closeKeyTab(t.id)
		}
	})
	return row
}
