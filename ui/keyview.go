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

type keyTab struct {
	parent *dbTab // 所属 DB 页签；键不再是全局标签
	closed bool   // 关闭后异步回调靠它判活

	id     string
	connID string
	db     string
	key    string

	typ          string
	value        *engine.KeyValue
	stringView   *myeditor.State
	stringRaw    string             // string 原始值（切换渲染格式时重建展示）
	viewMode     *ui.Signal[string] // 内容区格式：text/binary/json/xml
	viewCache    map[[2]int]string  // 当前格式下单元格预览缓存（行/列 → 文本）
	formatErr    string             // 当前格式解析失败的提示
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
	ttlText    *ui.Signal[string]
	ttlErr     string
	renameOpen bool
	renameText *ui.Signal[string]
	deleteOpen bool

	// stream 追加/删除条目的临时状态（内容仍走 KeyMutator，不混进通用编辑集）。
	grid         *keyGridState
	pendingPaste *engine.KeyEdit

	streamOpen  bool
	streamID    *ui.Signal[string]
	streamRows  []keyEditRow
	streamDelID string

	// list 按索引删除/插入的临时状态（在只读视图里立即执行并刷新）。
	listDelOpen     bool
	listDelIndex    int64
	listInsertOpen  bool
	listInsertIndex *ui.Signal[string]
	listInsertValue *ui.Signal[string]
	listInsertMode  *ui.Signal[int] // 0 = 插到索引之前，1 = 之后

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
			parent: parent, id: keyTabID(p.ID, db, key), connID: p.ID, db: db, key: key, pageSize: keyspacePageSize,
			grid:            newKeyGridState(),
			streamID:        ui.NewSignal(""),
			ttlText:         ui.NewSignal(""),
			renameText:      ui.NewSignal(""),
			listInsertIndex: ui.NewSignal(""),
			listInsertValue: ui.NewSignal(""),
			listInsertMode:  ui.NewSignal(0),
			viewMode:        ui.NewSignal(keyFormatText),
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
	defer a.tempChanged()
	t.activeKey = k.key
	t.replActive = false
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
	defer a.tempChanged()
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
	if a.activeDBTab() != nil || a.activeMonitorTab() != nil || a.activeResourceTab() != nil {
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
	a.edit.CellOpen, a.edit.PreviewOpen = false, false
	a.setDialogFlag(&a.grid.filterOpen, false)
}

func (a *root) tempActive() bool { return a.tabs.tempActive() }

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
		defer a.tempChanged()
		t.loading = false
		if err != nil {
			t.err = app.ErrorText(err)
			return
		}
		t.value = kv
		t.viewCache = nil
		t.typ = kv.Type
		t.offset = offset
		a.resetKeyGrid(t, kv)
		t.binary = false
		t.binaryFields = false
		if kv.Type == "string" {
			t.stringRaw = ""
			if len(kv.Rows) > 0 && len(kv.Rows[0]) > 0 {
				t.stringRaw = fmt.Sprint(kv.Rows[0][0])
			}
			a.applyKeyViewMode(t)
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
	t.conflict, t.conflictOp, t.pendingPaste, t.err = false, "", nil, ""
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
			if typ != "" {
				ui.Badge(keyTypeLabel(typ))
			}
			ui.Text(escapeControlChars(t.key)).Style(s.FontWeight(s.Bold), s.SingleLine(true))
			ui.Spacer()
			if t.value != nil {
				if t.value.TTL > 0 {
					ui.Text("TTL "+formatTTL(t.value.TTL)).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted)).
						Tooltip(exactTTL(t.value.TTL))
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
			iconButtonPlain(iconRefresh, locales.KeyReload(), s.Palette.TextMuted).OnClick(func() {
				a.keyReload(t)
			})
			iconButtonPlain(iconClose, locales.CommonClose(), s.Palette.TextMuted).OnClick(func() {
				a.closeKeyTab(t)
			})
		})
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
					ui.Button(locales.KeyTTL()).OnClick(func() {
						t.ttlOpen, t.ttlErr = !t.ttlOpen, ""
						if t.ttlOpen && t.value.TTL > 0 {
							t.ttlText.Set(strconv.Itoa(int(t.value.TTL / time.Second)))
						} else {
							t.ttlText.Set("")
						}
						a.tempChanged()
					})
					ui.Button(locales.KeyRename()).OnClick(func() {
						t.renameOpen = !t.renameOpen
						t.renameText.Set(t.key)
						a.tempChanged()
					})
					ui.Button(locales.KeyDelete()).Style(s.TextColor(s.Palette.Danger)).OnClick(func() {
						t.deleteOpen = true
						a.tempChanged()
					})
				}
			})
		}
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
		if t.ttlOpen {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text(locales.KeyTTL()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				ui.TextInput(t.ttlText).Placeholder(locales.KeyTTLPlaceholder()).Style(s.Width(220))
				ui.Button(locales.KeyApply()).OnClick(func() {
					a.keyTTLApply(t, false)
				})
				ui.Button(locales.KeyCancel()).OnClick(func() {
					t.ttlOpen, t.ttlErr = false, ""
					a.tempChanged()
				})
				if t.ttlErr != "" {
					ui.Text(t.ttlErr).Style(s.FontSize(11), s.TextColor(s.Palette.Danger), s.SingleLine(true))
				}
			})
		}
		if t.renameOpen {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text(locales.KeyRename()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				ui.TextInput(t.renameText).Placeholder(locales.KeyRenamePlaceholder()).Style(s.Width(s.Fill), s.Height(s.Fill))
				ui.Button(locales.KeyApply()).OnClick(func() {
					a.keyRenameApply(t, false)
				})
				ui.Button(locales.KeyCancel()).OnClick(func() {
					t.renameOpen = false
					a.tempChanged()
				})
			})
		}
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
		if t.err != "" {
			ui.Text(t.err).Style(s.TextColor(s.Palette.Danger))
		}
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
			a.keyFormatRow(t)
			if t.stringView != nil {
				myeditor.View(t.stringView).Style(s.Grow(1), s.Width(s.Fill))
			}
		default:
			a.keyFormatRow(t)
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

// keyFormatRow 是值内容区上方的格式条：左侧提示解析失败，右侧是文本/二进制/JSON/XML 下拉。
// string 与集合类键共用；编辑态不显示（编辑只看原文）。
func (a *root) keyFormatRow(t *keyTab) {
	if t == nil || t.value == nil {
		return
	}
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
		if t.formatErr != "" {
			ui.Text(t.formatErr).Style(s.FontSize(11), s.TextColor(s.Palette.Danger), s.SingleLine(true)).
				Tooltip(t.formatErr)
		}
		ui.Spacer()
		if t.viewMode == nil {
			t.viewMode = ui.NewSignal(keyFormatText)
		}
		ui.SelectNamed(t.viewMode, keyFormatOptions(), keyFormatLabel).
			Label(locales.KeyViewFormat()).
			Style(s.Width(132)).
			OnChange(func() {
				a.applyKeyViewMode(t)
				a.tempChanged()
			})
	})
}

// keyCellDisplay 返回键值表单元格的展示文本，按当前格式缓存，避免逐帧重复解析。
func (a *root) keyCellDisplay(t *keyTab, row, col int, v any) string {
	format := keyFormatText
	if t != nil && t.viewMode != nil {
		format = normalizeKeyFormat(t.viewMode.Peek())
	}
	if format == keyFormatText {
		return keyCellTextDisplay(v)
	}
	key := [2]int{row, col}
	if t.viewCache == nil {
		t.viewCache = map[[2]int]string{}
	}
	if text, ok := t.viewCache[key]; ok {
		return text
	}
	text := cellFormatDisplay(v, format)
	t.viewCache[key] = text
	return text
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
	grid := a.keyGridEnsure(t)
	// stream 的行是“条目的一个字段”；list 的行是元素本身。两者都在行首放删除动作。
	rowAction := a.keyEditable(t) && (kv.Type == "stream" || kv.Type == "list")
	dataOffset := 0
	if rowAction {
		dataOffset = 1
	}
	cols := make([]ui.TableColumn, 0, len(kv.Columns)+1)
	if rowAction {
		cols = append(cols, ui.TableColumn{Title: "", ID: "del", Width: 36, Fixed: true})
	}
	for _, name := range kv.Columns {
		cols = append(cols, ui.TableColumn{Title: name, ID: name, Width: keyColumnWidth(name)})
	}
	ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
		prev := (kv.Type == "list" || kv.Type == "zset") && t.offset > 0
		if kv.Type == "stream" && kv.HasBefore && kv.Before != "" {
			prev = true
		}
		if prev {
			ui.Button(locales.KeyPrevious()).OnClick(func() {
				a.keyPrev(t)
			})
		}
		if !kv.Done {
			ui.Button(locales.KeyNext()).OnClick(func() {
				a.keyNext(t)
			})
		}
		if kv.Total >= 0 {
			ui.Text(locales.KeyTotal(int(kv.Total))).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
		}
		ui.Spacer()
	})
	rows := make([]int, len(kv.Rows))
	for i := range rows {
		rows[i] = i
	}
	tbl := ui.Table(rows, func(i int) int { return i }, cols, func(row, col int) {
		if row < 0 || row >= len(kv.Rows) {
			return
		}
		if rowAction && col == 0 {
			label := locales.KeyListDeleteElement()
			if kv.Type == "stream" {
				label = locales.KeyStreamDeleteEntry()
			}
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
					a.tempChanged()
				}
			})
			return
		}
		dataCol := col - dataOffset
		if dataCol < 0 || dataCol >= len(kv.Columns) || dataCol >= len(kv.Rows[row]) {
			return
		}
		ui.Text(a.keyCellDisplay(t, row, dataCol, kv.Rows[row][dataCol])).Style(s.SingleLine(true))
	})
	tbl.HeaderCell(func(cell ui.Element, col int) {
		grid.headerCells[col] = cell
		if col < len(cols) {
			grid.headerIDs[col] = cols[col].ID
		}
	})
	tbl.CellsStyle(resultCellsStyle()).
		SelectMany(grid.chosen).CellSelect(grid.cells).Columns(grid.layout).
		OnActivate(func(row int) {
			if row < 0 || row >= len(kv.Rows) {
				return
			}
			pointerCol := -1
			if a.pointerDouble {
				pointerCol = a.keyPointerColumn(t, kv)
			}
			ui.Current().After(0, func() {
				if !a.keyAlive(t) || t.value != kv {
					return
				}
				dataCol := pointerCol
				if dataCol < 0 {
					dataCol = a.keyCursorColumn(t, kv)
				}
				if dataCol < 0 || dataCol >= len(kv.Columns) {
					return
				}
				action := a.mouseActionFor(a.resultClickMods)
				if action == mouseCellEdit && t.edit == nil && a.keyEditable(t) && keyCellEditable(kv, dataCol) {
					a.keyBeginEdit(t)
					return
				}
				a.openKeyCellViewer(t, row, dataCol)
			})
		})
	tbl.CellMenu(func(m *ui.Menu, row, col int) {
		a.keyCellMenu(t, kv, m, row, col, dataOffset)
	})
	tbl.Element.TrackScroll(grid.hscroll)
	tbl.Key("keyvalue:"+t.id).Style(s.Grow(1), s.Width(s.Fill))
}

// keyCellEditable 报告键值表某数据列是否能通过编辑模式修改。
func keyCellEditable(kv *engine.KeyValue, dataCol int) bool {
	if kv == nil || dataCol < 0 || dataCol >= len(kv.Columns) {
		return false
	}
	if kv.Type == "stream" {
		return false
	}
	name := kv.Columns[dataCol]
	switch kv.Type {
	case "list":
		return name == "value"
	case "hash":
		return name == "field" || name == "value"
	case "set":
		return name == "member"
	case "zset":
		return name == "score" || name == "member"
	}
	return false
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

// keyViewTabs 是 DB 页签内的页内标签（与资源浏览的页内标签一致）：
// REPL 与每个打开的键各占一个标签，标签带名称与关闭按钮；键标签仍支持 Ctrl 拖拽重排。
func (a *root) keyViewTabs(t *dbTab) {
	size := a.tabFontSize()
	reveal := !t.replActive && t.activeKey != "" && t.shownKey != t.activeKey
	// 标签条只占自身高度：Grow(1) 在 Column 里会让它纵向撑满并和下方 Split 重叠，
	// 页内标签就被盖住看不见了（与资源浏览的页内标签一致，用 Width(Fill)）。
	sc := ui.ScrollView().Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Width(s.Fill), s.MinWidth(0)).TrackScroll(t.tabScroll).
		ScrollbarAxes(true, false).
		ScrollbarStyle(ui.ScrollbarStyle{ThumbWidth: 2, TrackWidth: 6})
	// 竖向滚轮转成横向滚动；横向滚轮/触控板交给容器。
	sc.Children(func() {
		a.keyViewTabStrip(func() {
			if t.replOpen {
				name := locales.ReplTab()
				a.keyViewTab(t.replActive, name, locales.ReplTitle(), iconTerminal, size,
					func() { a.activateReplView(t) },
					func() { a.closeReplView(t) }, nil)
			}
			for _, key := range t.order {
				k := t.keys[key]
				if k == nil {
					continue
				}
				active := !t.replActive && t.activeKey == key
				display := escapeControlChars(key)
				a.keyViewTab(active, display, key, iconHash, size,
					func() { a.activateKeyView(t, k) },
					func() { a.closeKeyTab(k) },
					func(btn ui.Element) {
						attachKeyTabDrag(btn, t, key)
						a.attachKeyTabDrop(btn, t, key)
						btn.ContextMenu(func(m *ui.Menu) {
							m.Item(locales.KeyReload()).OnClick(func() {
								a.keyReload(k)
							})
							m.Item(locales.CommonClose()).OnClick(func() {
								a.closeKeyTab(k)
							})
						})
						if reveal && active {
							btn.ScrollIntoView(ui.ScrollIntoViewOptions{})
						}
					})
			}
		})
	})
	if reveal {
		t.shownKey = t.activeKey
	}
}

// keyViewTabStrip 画页内标签条底边；标签行随内容横向滚动。
func (a *root) keyViewTabStrip(children func()) {
	th := themeOf(ui.Current())
	ui.Row().Style(s.Align(s.Center), s.Gap(2), s.Padding(0, 0, 3, 0),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(th.Border)).Children(children)
}

// keyViewTab 渲染一个页内标签：图标 + 名称 + 关闭按钮，激活标签由名称按钮承担。
// decorate 用来挂拖拽/右键菜单/滚动定位等键标签专属行为。
func (a *root) keyViewTab(active bool, label, tooltip string, icon *ui.SVG, size float32,
	activate, close func(), decorate func(btn ui.Element)) {
	th := themeOf(ui.Current())
	tab := ui.Row().Style(s.Align(s.Center), s.Gap(1), s.Padding(2, 5), s.Radius(controlRadius()))
	if active {
		tab.Style(s.Background(th.Accent.Alpha(0.12)))
	} else {
		tab.Style(s.Hover(s.Background(th.SurfaceHover)))
	}
	tab.Children(func() {
		btn := ui.ButtonBase().Label(label).OnClick(activate)
		btn.Style(s.Justify(s.Start), s.Padding(2, 2), s.Gap(4))
		btn.Tooltip(tooltip)
		btn.Children(func() {
			ui.Icon(icon).Style(s.FontSize(size), s.TextColor(s.Palette.TextMuted))
			txt := ui.Text(label).Style(s.FontSize(size), s.SingleLine(true), s.TextColor(th.Text))
			if active {
				txt.Style(s.FontWeight(s.Bold))
			}
		})
		if decorate != nil {
			decorate(btn)
		}
		closeBtn := iconButtonPlain(iconClose, locales.KeyTabClose(label), s.Palette.TextMuted)
		closeBtn.OnClick(close)
	})
}

// keyTabDrag 是键子标签拖拽的值；只允许在同一 DB 内重排。
type keyTabDrag struct {
	connID string
	db     string
	key    string
}

// attachKeyTabDrag 与控制台标签一致：按住 Ctrl 才开始拖，避免单击误拖。
func attachKeyTabDrag(btn ui.Element, t *dbTab, key string) {
	btn.DragFrom(func() any {
		if ui.Current().Modifiers()&ui.Ctrl == 0 {
			return nil
		}
		return keyTabDrag{connID: t.connID, db: t.db, key: key}
	})
}

func (a *root) attachKeyTabDrop(btn ui.Element, t *dbTab, key string) {
	btn.OnDrop(func(drag keyTabDrag, at ui.Point) {
		spot, ok := keyTabDropSpot(btn, drag, t, key, at)
		if ok {
			a.applyKeyTabDrop(drag, t, key, spot)
		}
	})
}

func keyTabDropSpot(btn ui.Element, drag keyTabDrag, t *dbTab, key string, at ui.Point) (dropSpot, bool) {
	if drag.connID != t.connID || drag.db != t.db || drag.key == key {
		return dropNone, false
	}
	x := at.X - btn.Bounds().X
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
