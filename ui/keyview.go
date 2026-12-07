package ui

import (
	"context"
	"encoding/base64"
	"fmt"
	"slices"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
type keyTab struct {
	parent *dbTab // 所属 DB 页签；键不再是全局标签
	closed bool   // 关闭后异步回调靠它判活

	id     string
	connID string
	db     string
	key    string

	typ          string
	value        *engine.KeyValue
	list         ui.ListState
	stringView   *myeditor.State
	loading      bool
	err          string
	seq          uint64
	offset       int
	pageSize     int
	full         bool // 本次读取是否要求完整 string 值
	binary       bool // string 值不是可显示文本：已转义展示且禁止编辑
	binaryFields bool // 集合类键含二进制字段/成员/值：这些单元格只读展示转义文本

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

	// stream 追加/删除条目的临时状态（内容仍走 KeyMutator，不混进通用编辑集）。
	streamOpen  bool
	streamID    string
	streamRows  []keyEditRow
	streamDelID string

	// list 按索引删除/插入的临时状态（在只读视图里立即执行并刷新）。
	listDelOpen     bool
	listDelIndex    int64
	listInsertOpen  bool
	listInsertIndex string
	listInsertValue string
	listInsertMode  int // 0 = 插到索引之前，1 = 之后

	// stream 消费组 / pending 的懒加载状态。
	groupsLoaded   bool
	groupsLoading  bool
	groupsErr      string
	groups         []engine.StreamGroup
	groupsSeq      uint64
	pendingGroup   string
	pending        *engine.StreamPending
	pendingLoading bool
	pendingErr     string
	pendingSeq     uint64
}

func keyTabID(connID, db, key string) string {
	return "key|" + connID + "|" + db + "|" + base64.RawURLEncoding.EncodeToString([]byte(key))
}

// activeKeyTab 返回当前激活 DB 页签里的当前键视图（没有则 nil）。
func (a *root) activeKeyTab() *keyTab {
	t := a.activeDBTab()
	if t == nil || t.activeKey == "" {
		return nil
	}
	return t.keys[t.activeKey]
}

// keyAlive 报告键视图是否仍挂在它的 DB 页签上（关闭/改名后立即失效）。
func (a *root) keyAlive(t *keyTab) bool {
	return t != nil && !t.closed && t.parent != nil && t.parent.keys[t.key] == t
}

// openKeyTab 在键所属的 DB 页签里打开（或激活）一个键视图；DB 页签不存在时先建。
func (a *root) openKeyTab(p app.ConnProfile, db, key string) {
	parent := a.dbByID(dbTabID(p.ID, db))
	if parent == nil {
		a.openDBTab(p, db)
		parent = a.dbByID(dbTabID(p.ID, db))
	}
	if parent == nil {
		return
	}
	if parent.keys == nil {
		parent.keys = map[string]*keyTab{}
	}
	k := parent.keys[key]
	if k == nil {
		k = &keyTab{
			parent: parent, id: keyTabID(p.ID, db, key),
			connID: p.ID, db: db, key: key, pageSize: keyspacePageSize,
		}
		parent.keys[key] = k
		parent.order = append(parent.order, key)
		app.LogInfo("catalog", "key view open", "conn", p.Name, "key", key)
	}
	a.tree.Selected = "key|" + p.ID + "|" + db + "|" + key
	a.activateKeyView(parent, k)
}

// activateKeyView 把 DB 页签切到某个键视图；父页签不是当前标签时先激活它。
func (a *root) activateKeyView(t *dbTab, k *keyTab) {
	if t == nil || k == nil {
		return
	}
	t.activeKey = k.key
	if a.tabs.ActiveTemp != t.id {
		a.activateDBTab(t.id)
		return
	}
	a.ensureKeyTab(k)
}

func (a *root) ensureKeyTab(t *keyTab) {
	if t == nil || t.closed {
		return
	}
	if t.value == nil && !t.loading && t.err == "" {
		a.loadKeyTab(t, 0, "", "", "")
	}
}

// closeKeyTab 关掉一个键视图：从父页签的 map/顺序里移除，并回退到相邻键。
func (a *root) closeKeyTab(t *keyTab) {
	if t == nil || t.closed {
		return
	}
	parent := t.parent
	idx := -1
	if parent != nil {
		idx = slices.Index(parent.order, t.key)
		if parent.keys[t.key] == t {
			delete(parent.keys, t.key)
		}
		parent.order = removeOrderKey(parent.order, t.key)
	}
	t.closed = true
	if a.tree.Selected == "key|"+t.connID+"|"+t.db+"|"+t.key {
		a.tree.Selected = ""
	}
	if parent != nil && parent.activeKey == t.key {
		switch {
		case len(parent.order) == 0:
			parent.activeKey = ""
		case idx < 0 || idx >= len(parent.order):
			parent.activeKey = parent.order[len(parent.order)-1]
		default:
			parent.activeKey = parent.order[idx]
		}
		if k := parent.keys[parent.activeKey]; k != nil {
			a.ensureKeyTab(k)
		}
	}
	app.LogInfo("catalog", "key view close", "key", t.key)
}

// keyViewRenamed 把键视图原地改名，避免“关旧标签再开新标签”。
func (a *root) keyViewRenamed(t *keyTab, newKey string) {
	parent := t.parent
	if parent == nil || newKey == t.key {
		return
	}
	old := t.key
	if other := parent.keys[newKey]; other != nil && other != t {
		other.closed = true
		delete(parent.keys, newKey)
		parent.order = removeOrderKey(parent.order, newKey)
	}
	if parent.keys[old] == t {
		delete(parent.keys, old)
	}
	t.key = newKey
	t.id = keyTabID(t.connID, t.db, newKey)
	parent.keys[newKey] = t
	for i, key := range parent.order {
		if key == old {
			parent.order[i] = newKey
			break
		}
	}
	if parent.activeKey == old {
		parent.activeKey = newKey
	}
	a.tree.Selected = "key|" + t.connID + "|" + t.db + "|" + newKey
}

func removeOrderKey(order []string, key string) []string {
	i := slices.Index(order, key)
	if i < 0 {
		return order
	}
	return slices.Delete(order, i, i+1)
}

// closeTempTab 关闭任意临时标签（表视图/DB/监控）。
func (a *root) closeTempTab(id string) {
	if a.monitorByID(id) != nil {
		a.closeMonitorTabID(id)
		return
	}
	if a.viewerByID(id) != nil {
		a.closeViewerTab(id)
		return
	}
	a.closeDBTab(id)
}

func (a *root) leaveTemp() {
	if a.viewerActive() {
		a.leaveViewer()
		return
	}
	if a.activeDBTab() != nil || a.activeMonitorTab() != nil {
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

func (a *root) loadKeyTab(t *keyTab, offset int, cursor, after, before string) {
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
		kv, err = scanner.ReadKey(ctx, t.db, t.key, cursor, after, before, offset, limit)
	}, func() {
		if !a.keyAlive(t) || seq != t.seq {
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
		t.binary = false
		t.binaryFields = false
		// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
		t.list = ui.ListState{}
		if kv.Type == "string" {
			text := ""
			if len(kv.Rows) > 0 && len(kv.Rows[0]) > 0 {
				text = fmt.Sprint(kv.Rows[0][0])
			}
			if !isTextBytes([]byte(text)) {
				t.binary = true
				text = escapeControlChars(text)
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
		t.binaryFields = keyValueHasBinary(kv)
	})
}

func (a *root) keyReload(t *keyTab) {
	t.full = false
	t.edit = nil
	t.streamDelID = ""
	t.listDelOpen = false
	t.listInsertOpen = false
	t.groupsLoaded, t.groupsLoading, t.groupsErr = false, false, ""
	t.groups = nil
	t.groupsSeq++
	t.pendingGroup, t.pending, t.pendingErr, t.pendingLoading = "", nil, "", false
	t.pendingSeq++
	t.conflict, t.conflictOp, t.err = false, "", ""
	a.loadKeyTab(t, 0, "", "", "")
}

func (a *root) keyLoadFull(t *keyTab) {
	t.full = true
	a.loadKeyTab(t, 0, "", "", "")
}

func (a *root) keyNext(t *keyTab) {
	if t.value == nil || t.value.Done {
		return
	}
	switch t.value.Type {
	case "hash", "set":
		a.loadKeyTab(t, 0, t.value.Cursor, "", "")
	case "stream":
		a.loadKeyTab(t, 0, "", t.value.After, "")
	default:
		a.loadKeyTab(t, t.offset+t.pageSize, "", "", "")
	}
}

func (a *root) keyPrev(t *keyTab) {
	if t.value != nil && t.value.Type == "stream" {
		if !t.value.HasBefore || t.value.Before == "" {
			return
		}
		a.loadKeyTab(t, 0, "", "", t.value.Before)
		return
	}
	if t.offset <= 0 {
		return
	}
	offset := t.offset - t.pageSize
	if offset < 0 {
		offset = 0
	}
	a.loadKeyTab(t, offset, "", "", "")
}

func (a *root) keyPane(t *keyTab) {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			typ := t.typ
			if typ == "" && t.value != nil {
				typ = t.value.Type
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if typ != "" {
				ui.Badge(keyTypeLabel(typ))
			}
			ui.Text(escapeControlChars(t.key)).Style(s.FontWeight(s.Bold), s.SingleLine(true))
			ui.Spacer()
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if t.value != nil {
				if t.value.TTL > 0 {
					ui.Text("TTL "+formatDuration(t.value.TTL)).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
				} else if t.value.Type != "none" {
					ui.Text(locales.KeyPersistent()).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
				}
				if t.value.Size >= 0 {
					ui.Text(locales.KeySize()+" "+humanBytes(t.value.Size)).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
				}
				if t.value.Encoding != "" {
					ui.Text(locales.KeyEncoding()+" "+t.value.Encoding).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
				}
				if t.value.Type == "stream" {
					if t.value.StreamLastID != "" {
						ui.Text(locales.KeyStreamLastID()+" "+t.value.StreamLastID).Style(s.FontSize(11.5), s.TextColor(s.Palette.
							TextMuted)).Tooltip(locales.KeyStreamMaxDeletedID() + " " + t.value.StreamMaxDeletedID)
					}
					ui.Text(locales.KeyStreamGroups()+" "+strconv.FormatInt(t.value.StreamGroups, 10)).
						Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
				}
			}
			iconButtonPlain(iconRefresh, locales.KeyspaceRefresh(), s.Palette.TextMuted).OnClick(func() {
				a.keyReload(t)
			})
			iconButtonPlain(iconClose, locales.CommonClose(), s.Palette.TextMuted).OnClick(func() {
				a.closeKeyTab(t)
			})
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if t.value != nil && t.value.Type != "none" {
			mutable := a.keyEditable(t)
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				if t.edit != nil {
					ui.Button(locales.KeySave()).OnClick(func() {
						a.keySave(t, false)
					})
					ui.Button(locales.KeyCancel()).OnClick(func() {
						a.keyCancelEdit(t)
					})
				} else if mutable && keyEditableType(t.value.Type) && !t.binary {
					ui.Button(locales.KeyEdit()).OnClick(func() {
						a.keyBeginEdit(t)
					})
				}
				if t.binary {
					ui.Text(locales.KeyBinaryReadOnly()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
				}
				if t.binaryFields {
					ui.Text(locales.KeyBinaryFieldsLocked()).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
				}
				if mutable {
					if t.value.Type == "stream" {
						ui.Button(locales.KeyStreamAppend()).OnClick(func() {
							a.keyStreamBeginAdd(t)
						})
					}
					if t.value.Type == "list" && t.edit == nil {
						ui.Button(locales.KeyListInsert()).OnClick(func() {
							a.keyListBeginInsert(t)
						})
					}
					// TODO(mygo 1.0): this handler changes t.ttlOpen, t.ttlErr, t.ttlText, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					ui.Button(locales.KeyTTL()).OnClick(func() {
						t.ttlOpen, t.ttlErr = !t.ttlOpen, ""
						if t.ttlOpen && t.value.TTL > 0 {
							t.ttlText = strconv.Itoa(int(t.value.TTL / time.Second))
						} else {
							t.ttlText = ""
						}
					})
					// TODO(mygo 1.0): this handler changes t.renameOpen, t.renameText, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					ui.Button(locales.KeyRename()).OnClick(func() {
						t.renameOpen = !t.renameOpen
						t.renameText = t.key
					})
					// TODO(mygo 1.0): this handler changes t.deleteOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					ui.Button(locales.KeyDelete()).Style(s.TextColor(s.Palette.Danger)).OnClick(func() {
						t.deleteOpen = true
					})
				}
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if t.conflict {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(locales.KeyConflict()).Style(s.TextColor(s.Palette.Danger))
				label := locales.KeyForce()
				if t.conflictOp == "save" {
					label = locales.KeyForceSave()
				}
				ui.Button(label).OnClick(func() {
					a.keyForceConflict(t)
				})
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if t.ttlOpen {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text(locales.KeyTTL()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep t.ttlText in a *ui.Signal and pass it
				ui.TextInput(&t.ttlText).Placeholder(locales.KeyTTLPlaceholder()).Style(s.Width(220))
				ui.Button(locales.KeyApply()).OnClick(func() {
					a.keyTTLApply(t, false)
				})
				ui.Button(locales.KeyCancel()).OnClick(func() {
					t.ttlOpen, t.ttlErr = false, ""
				})
				if t.ttlErr != "" {
					ui.Text(t.ttlErr).Style(s.FontSize(11), s.TextColor(s.Palette.Danger), s.SingleLine(true))
				}
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if t.renameOpen {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text(locales.KeyRename()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep t.renameText in a *ui.Signal and pass it
				ui.TextInput(&t.renameText).Placeholder(locales.KeyRenamePlaceholder()).Style(s.Width(s.Fill), s.Height(s.Fill))
				ui.Button(locales.KeyApply()).OnClick(func() {
					a.keyRenameApply(t, false)
				})
				ui.Button(locales.KeyCancel()).OnClick(func() {
					t.renameOpen = false
				})
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if t.deleteOpen {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(locales.KeyDeleteConfirm()).Style(s.TextColor(s.Palette.Danger))
				ui.Button(locales.KeyDeleteConfirmAction()).Style(s.TextColor(s.Palette.Danger)).OnClick(func() {
					a.keyDelete(t, false)
				})
				ui.Button(locales.KeyCancel()).OnClick(func() {
					t.deleteOpen = false
				})
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if t.err != "" {
			ui.Text(t.err).Style(s.TextColor(s.Palette.Danger))
		}
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case t.loading:
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Spinner()
				ui.Text(locales.TreeLoadingMeta()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})
		case t.value == nil:
			ui.Text(locales.TreeLoadingMeta()).Style(s.TextColor(s.Palette.TextMuted))
		case t.edit != nil:
			if t.value.Type == "string" {
				a.keyEditString(t)
			} else {
				a.keyEditTable(t)
				if t.value.Type == "list" {
					a.keyListTools(t)
				}
			}
		case t.value.Unsupported:
			ui.Text(locales.KeyUnsupportedType(t.value.Type)).Style(s.TextColor(s.Palette.TextMuted))
		case t.value.Type == "none":
			ui.Text(locales.KeyMissing()).Style(s.TextColor(s.Palette.TextMuted))
		case t.value.Type == "string":
			if t.value.Truncated {
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Badge(locales.KeyTruncated(keyValueLen(t.value)))
					ui.Button(locales.KeyLoadFull()).OnClick(func() {
						a.keyLoadFull(t)
					})
				})
			}
			if t.stringView != nil {
				myeditor.View(t.stringView).Style(s.Grow(1), s.Width(s.Fill))
			}
		default:
			a.keyValueTable(t)
			if t.value.Type == "stream" {
				a.keyStreamTools(t)
			}
			if t.value.Type == "list" {
				a.keyListTools(t)
			}
		}
	})
}

func keyValueLen(kv *engine.KeyValue) int {
	if len(kv.Rows) > 0 && len(kv.Rows[0]) > 0 {
		return len(fmt.Sprint(kv.Rows[0][0]))
	}
	return 0
}

func (a *root) keyValueTable(t *keyTab) {
	kv := t.value
	if kv == nil || len(kv.Columns) == 0 {
		return
	}
	// stream 的行是“条目的一个字段”；list 的行是元素本身。两者都在行首放删除动作。
	rowAction := a.keyEditable(t) && (kv.Type == "stream" || kv.Type == "list")
	cols := make([]ui.TableColumn, 0, len(kv.Columns)+1)
	if rowAction {
		cols = append(cols, ui.TableColumn{Title: "", ID: "del", Width: 36})
	}
	for _, name := range kv.Columns {
		cols = append(cols, ui.TableColumn{Title: name, ID: name, Width: keyColumnWidth(name)})
	}
	ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
		prev := (kv.Type == "list" || kv.Type == "zset") && t.offset > 0
		if kv.Type == "stream" && kv.HasBefore && kv.Before != "" {
			prev = true
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if prev {
			ui.Button(locales.KeyPrevious()).OnClick(func() {
				a.keyPrev(t)
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !kv.Done {
			ui.Button(locales.KeyNext()).OnClick(func() {
				a.keyNext(t)
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if kv.Total >= 0 {
			ui.Text(locales.KeyTotal(int(kv.Total))).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
		}
		ui.Spacer()
	})
	// TODO(mygo 1.0): ui.Table takes the items and a key in 1.0, not a *ListState: ui.Table(items, key, columns, func(it T, col int) { … }); selection is .Select or .SelectMany
	ui.Table(&t.list, cols, len(kv.Rows), func(row, col int) {
		if row < 0 || row >= len(kv.Rows) {
			return
		}
		if rowAction && col == 0 {
			label := locales.KeyListDeleteElement()
			if kv.Type == "stream" {
				label = locales.KeyStreamDeleteEntry()
			}
			// TODO(mygo 1.0): this handler changes t.streamDelID, t.listDelIndex, t.listDelOpen, t.listInsertOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			iconButtonPlain(iconTrash, label, s.Palette.Danger).OnClick(func() {
				switch kv.Type {
				case "stream":
					if len(kv.Rows[row]) > 0 {
						t.streamDelID = fmt.Sprint(kv.Rows[row][0])
					}
				case "list":
					t.listDelIndex = cellInt(kv.Rows[row], 0)
					t.listDelOpen = true
					t.listInsertOpen = false
				}
			})
			return
		}
		dataCol := col
		if rowAction {
			dataCol--
		}
		if dataCol < 0 || dataCol >= len(kv.Rows[row]) {
			return
		}
		ui.Text(escapeControlChars(cellTextDisplay(kv.Rows[row][dataCol]))).Style(s.SingleLine(true))
	}).Key("keyvalue:"+t.id).
		Style(s.Grow(1), s.Width(s.Fill))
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

// keyViewTabs 渲染 DB 页签内部的键子标签条：可横向滚动，Ctrl+拖拽排序。
func (a *root) keyViewTabs(t *dbTab) {
	size := a.tabFontSize()
	height := a.tabContentHeight()
	reveal := t.activeKey != "" && t.shownKey != t.activeKey
	sc := ui.ScrollView().Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Grow(1), s.MinWidth(0)).TrackScroll(&t.tabScroll).
		ScrollbarAxes(true, false).
		ScrollbarStyle(ui.ScrollbarStyle{ThumbWidth: 2, TrackWidth: 6})
	// 竖向滚轮转成横向滚动；横向滚轮/触控板交给容器。
	// TODO(mygo 1.0): HandleInput is gone: use OnPointer, OnPointerMove, OnKey, OnScroll and OnTouch
	sc.HandleInput(func(ev ui.InputEvent) bool {
		// TODO(mygo 1.0): this ui.InputKind is gone: use OnPointer (ui.PointerEvent), OnPointerMove, OnKey (ui.KeyEvent), OnScroll, OnPinch and OnTouch
		if ev.Kind != ui.InputScroll || ev.DX != 0 || ev.DY == 0 {
			return false
		}
		x := max(float32(0), min(t.tabScroll.MaxX, t.tabScroll.X+ev.DY))
		if x == t.tabScroll.X {
			return false
		}
		t.tabScroll.X = x
		return true
	})
	sc.Children(func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for i, key := range t.order {
			k := t.keys[key]
			if k == nil {
				continue
			}
			active := t.activeKey == key
			// TODO(mygo 1.0): .Height(height) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			btn := ui.ButtonBase().Label(escapeControlChars(key)).Style(s.Gap(5), s.Height(height), s.Padding(2, 9))
			if i > 0 {
				// TODO(mygo 1.0): .BorderColor is an attribute now: put s.BorderColor(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .BorderWidth is an attribute now: put s.BorderWidth(…) in the element's Style, given a signal or a function of the state
				btn.BorderWidth(0, 0, 0, 1).BorderColor(s.Palette.Border)
			}
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if active {
				btn.Draw(func(p *ui.Painter, r ui.Rect) {
					p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 2}, s.Palette.Accent, 0)
				})
			} else if btn.Hovered() {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				btn.Background(s.Palette.SurfaceHover)
			}
			btn.Children(func() {
				// TODO(mygo 1.0): .FontSize(size) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(iconHash).Style(s.FontSize(size), s.TextColor(s.Palette.TextMuted))
				// TODO(mygo 1.0): .FontSize(size) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				txt := ui.Text(escapeControlChars(key)).Style(s.FontSize(size), s.SingleLine(true))
				if active {
					// TODO(mygo 1.0): .Bold is an attribute now: put s.FontWeight(s.Bold) in the element's Style, given a signal or a function of the state
					txt.Bold()
				}
			})
			btn.Tooltip(key)
			btn.OnClick(func() {
				a.activateKeyView(t, k)
			})
			attachKeyTabDrag(btn, t, key)
			a.attachKeyTabDrop(btn, t, key)
			btn.ContextMenu(func(m *ui.Menu) {
				m.Item(locales.KeyspaceRefresh()).OnClick(func() {
					a.keyReload(k)
				})
				m.Item(locales.CommonClose()).OnClick(func() {
					a.closeKeyTab(k)
				})
			})
			if reveal && active {
				// TODO(mygo 1.0): .ScrollIntoView takes ui.ScrollIntoViewOptions{Align: …} in 1.0 (zero: as little as shows it) and returns nothing
				btn.ScrollIntoView()
			}
		}
	})
	if reveal {
		t.shownKey = t.activeKey
	}
}

// keyTabDrag 是键子标签拖拽的值；只允许在同一 DB 内重排。
type keyTabDrag struct {
	connID string
	db     string
	key    string
}

// attachKeyTabDrag 与控制台标签一致：按住 Ctrl 才开始拖，避免单击误拖。
func attachKeyTabDrag(btn ui.Element, t *dbTab, key string) {
	c := ui.Current()
	held := c.Modifiers()&ui.Ctrl != 0
	// TODO(mygo 1.0): Dragging() is gone: use .OnDragging(func(bool) { … })
	if !held && !btn.Dragging() {
		return
	}
	btn.Drag(keyTabDrag{connID: t.connID, db: t.db, key: key})
	if held {
		// TODO(mygo 1.0): .Cursor is an attribute now: put s.Cursor(…) in the element's Style, given a signal or a function of the state
		btn.Cursor(s.CursorGrab).Tooltip(locales.TabDragTooltip())
	}
	// TODO(mygo 1.0): Dragging() is gone: use .OnDragging(func(bool) { … })
	if btn.Dragging() {
		// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
		btn.Style(ui.LiveOpacity(0.45))
	}
}

func (a *root) attachKeyTabDrop(btn ui.Element, t *dbTab, key string) {
	c := ui.Current()
	// TODO(mygo 1.0): ui.DragOver is gone: use el.OnDragOver(func(v T, over bool) { … })
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if drag, over := ui.DragOver[keyTabDrag](btn); over {
		if spot, ok := keyTabDropSpot(btn, drag, t, key); ok {
			styleTabDrop(btn, spot, false, c.Theme())
		}
	}
	// TODO(mygo 1.0): ui.Drop is gone: use el.OnDrop(func(v T, at ui.Point) { … })
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if drag, ok := ui.Drop[keyTabDrag](btn); ok {
		if spot, ok := keyTabDropSpot(btn, drag, t, key); ok {
			a.applyKeyTabDrop(drag, t, key, spot)
		}
	}
}

func keyTabDropSpot(btn ui.Element, drag keyTabDrag, t *dbTab, key string) (dropSpot, bool) {
	if drag.connID != t.connID || drag.db != t.db || drag.key == key {
		return dropNone, false
	}
	// TODO(mygo 1.0): PointerPosition is gone: .OnPointerMove(func(x, y float32) { … }), or X and Y of .OnPointer's ui.PointerEvent
	x, _, ok := btn.PointerPosition()
	if !ok {
		return dropNone, false
	}
	if x < btn.Bounds().W/2 {
		return dropBefore, true
	}
	return dropAfter, true
}

// applyKeyTabDrop 把拖动的键子标签移到目标前/后；首次打开顺序即显示顺序。
func (a *root) applyKeyTabDrop(drag keyTabDrag, t *dbTab, targetKey string, spot dropSpot) {
	if drag.connID != t.connID || drag.db != t.db || drag.key == targetKey {
		return
	}
	from := slices.Index(t.order, drag.key)
	to := slices.Index(t.order, targetKey)
	if from < 0 || to < 0 {
		return
	}
	moved := t.order[from]
	t.order = append(t.order[:from], t.order[from+1:]...)
	to = slices.Index(t.order, targetKey)
	if spot == dropAfter {
		to++
	}
	t.order = slices.Insert(t.order, to, moved)
	app.LogInfo("catalog", "key tab moved", "key", drag.key, "before", targetKey)
}
