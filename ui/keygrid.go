package ui

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

// keyGridState 是 Redis 键值表（查看态）的选择与滚动状态；每个键视图各自持有。
type keyGridState struct {
	chosen      *ui.Set[int]
	cells       *ui.Signal[ui.ColumnRange]
	layout      *ui.Signal[ui.TableLayout]
	hscroll     *ui.ScrollState
	headerCells map[int]ui.Element
	headerIDs   map[int]string
}

func newKeyGridState() *keyGridState {
	return &keyGridState{
		chosen:      ui.NewSet[int](),
		cells:       ui.NewSignal(ui.ColumnRange{}),
		layout:      ui.NewSignalFunc(ui.TableLayout{}, ui.TableLayout.Equal),
		hscroll:     ui.NewScrollState(),
		headerCells: map[int]ui.Element{},
		headerIDs:   map[int]string{},
	}
}

func (a *root) keyGridEnsure(t *keyTab) *keyGridState {
	if t.grid == nil {
		t.grid = newKeyGridState()
	}
	return t.grid
}

// resetKeyGrid 在键值重载后清空选择，并把列光标放回第一列。
func (a *root) resetKeyGrid(t *keyTab, kv *engine.KeyValue) {
	g := a.keyGridEnsure(t)
	g.chosen.Clear()
	g.headerCells = map[int]ui.Element{}
	g.headerIDs = map[int]string{}
	rng := ui.ColumnRange{}
	if kv != nil && len(kv.Columns) > 0 {
		rng = ui.ColumnRange{Anchor: kv.Columns[0], Cursor: kv.Columns[0]}
	}
	g.cells.Set(rng)
}

// keyCellClipValue 返回复制/预览用的原始文本；二进制值转义成可显示的文本。
func keyCellClipValue(v any) string {
	if s, ok := v.(string); ok {
		if !isTextBytes([]byte(s)) {
			return escapeControlChars(s)
		}
		return s
	}
	return fmt.Sprint(v)
}

// keyPointerColumn 用表头单元格的实际边界找指针下的数据列（Ctrl+双击不会
// 移动表格选择，需要按指针位置定位）。返回 kv.Columns 下标，找不到为 -1。
func (a *root) keyPointerColumn(t *keyTab, kv *engine.KeyValue) int {
	g := a.keyGridEnsure(t)
	for col, cell := range g.headerCells {
		b := cell.Bounds()
		if a.lastPointerX < b.X || a.lastPointerX > b.X+b.W {
			continue
		}
		id := g.headerIDs[col]
		if id == "" || id == "del" {
			return -1
		}
		for i, name := range kv.Columns {
			if name == id {
				return i
			}
		}
		return -1
	}
	return -1
}

func (a *root) keyCursorColumn(t *keyTab, kv *engine.KeyValue) int {
	g := a.keyGridEnsure(t)
	id := g.cells.Peek().Cursor
	if id == "" || id == "del" {
		return -1
	}
	for i, name := range kv.Columns {
		if name == id {
			return i
		}
	}
	return -1
}

// keyGridSelection 返回当前选区里的数据行（kv.Rows 下标）与数据列下标。
func (a *root) keyGridSelection(t *keyTab, kv *engine.KeyValue) (rows, cols []int, multi bool) {
	if t == nil || kv == nil {
		return nil, nil, false
	}
	g := a.keyGridEnsure(t)
	for _, r := range g.chosen.PeekKeys() {
		if r >= 0 && r < len(kv.Rows) {
			rows = append(rows, r)
		}
	}
	slices.Sort(rows)
	rng := g.cells.Peek()
	switch {
	case rng.All:
		cols = make([]int, len(kv.Columns))
		for i := range cols {
			cols[i] = i
		}
	default:
		anchor, cursor := -1, -1
		for j, name := range kv.Columns {
			if name == rng.Anchor {
				anchor = j
			}
			if name == rng.Cursor {
				cursor = j
			}
		}
		if anchor >= 0 || cursor >= 0 {
			if anchor < 0 {
				anchor = cursor
			}
			if cursor < 0 {
				cursor = anchor
			}
			if anchor > cursor {
				anchor, cursor = cursor, anchor
			}
			for j := anchor; j <= cursor; j++ {
				cols = append(cols, j)
			}
		}
	}
	return rows, cols, len(rows) > 1 || len(cols) > 1
}

func keyGridTSV(kv *engine.KeyValue, rows, cols []int, header bool) string {
	var b strings.Builder
	writeRow := func(texts []string) {
		for i, text := range texts {
			if i > 0 {
				b.WriteByte('\t')
			}
			b.WriteString(tsvField(text))
		}
	}
	if header {
		heads := make([]string, len(cols))
		for i, c := range cols {
			heads[i] = kv.Columns[c]
		}
		writeRow(heads)
		b.WriteByte('\n')
	}
	for r, row := range rows {
		if r > 0 {
			b.WriteByte('\n')
		}
		vals := make([]string, len(cols))
		for i, c := range cols {
			vals[i] = keyCellClipValue(kv.Rows[row][c])
		}
		writeRow(vals)
	}
	return b.String()
}

func keyGridCSV(kv *engine.KeyValue, rows, cols []int) string {
	var b strings.Builder
	w := csv.NewWriter(&b)
	for _, row := range rows {
		rec := make([]string, len(cols))
		for i, c := range cols {
			rec[i] = keyCellClipValue(kv.Rows[row][c])
		}
		_ = w.Write(rec)
	}
	w.Flush()
	return strings.TrimSuffix(b.String(), "\n")
}

// copyKeySelection 复制键值表当前选区（多格为 TSV）；Ctrl+C 与右键「复制」共用。
func (a *root) copyKeySelection(t *keyTab) {
	kv := t.value
	if kv == nil {
		return
	}
	rows, cols, multi := a.keyGridSelection(t, kv)
	if len(rows) == 0 || len(cols) == 0 {
		return
	}
	c := ui.Current()
	if multi {
		c.WriteClipboard(keyGridTSV(kv, rows, cols, false))
		return
	}
	c.WriteClipboard(keyCellClipValue(kv.Rows[rows[0]][cols[0]]))
}

func (a *root) openKeyCellViewer(t *keyTab, row, col int) {
	kv := t.value
	if kv == nil || row < 0 || row >= len(kv.Rows) || col < 0 || col >= len(kv.Columns) {
		return
	}
	format := keyFormatText
	if t.viewMode != nil {
		format = normalizeKeyFormat(t.viewMode.Peek())
	}
	a.showCellViewerFormat(kv.Columns[col], keyCellClipValue(kv.Rows[row][col]), "", format)
}

// keyCellMenu 是键值表的右键菜单：复制、粘贴、查看完整内容，与结果网格一致。
func (a *root) keyCellMenu(t *keyTab, kv *engine.KeyValue, m *ui.Menu, row, col, dataOffset int) {
	c := ui.Current()
	if kv == nil || row < 0 || row >= len(kv.Rows) {
		return
	}
	dataCol := col - dataOffset
	if dataCol < 0 || dataCol >= len(kv.Columns) {
		return
	}
	g := a.keyGridEnsure(t)
	// 右键点在当前选区外时，先把选择落到被点的单元格。
	rows, cols, _ := a.keyGridSelection(t, kv)
	if !slices.Contains(rows, row) || !slices.Contains(cols, dataCol) {
		g.chosen.Clear()
		g.chosen.Add(row)
		id := kv.Columns[dataCol]
		g.cells.Set(ui.ColumnRange{Anchor: id, Cursor: id})
	}
	a.menuShortcut(m.Item(locales.MenuCopy()), "copyCell").OnClick(func() { a.copyKeySelection(t) })
	canPaste := t.edit == nil && a.keyEditable(t) && keyViewPasteable(kv.Type) && !t.binaryFields
	if canPaste {
		a.menuShortcut(m.Item(locales.MenuPaste()), "pasteCells").OnClick(func() { a.pasteKeySelection(t) })
	}
	m.Separator()
	m.Item(locales.CopyCell()).OnClick(func() {
		c.WriteClipboard(keyCellClipValue(kv.Rows[row][dataCol]))
	})
	m.Item(locales.CopyRow()).OnClick(func() {
		all := make([]int, len(kv.Columns))
		for i := range all {
			all[i] = i
		}
		c.WriteClipboard(keyGridTSV(kv, []int{row}, all, false))
	})
	if rows, cols, multi := a.keyGridSelection(t, kv); multi {
		m.Submenu(locales.CopySelection(), func(sm *ui.Menu) {
			sm.Item(locales.CopySelectionTSV()).OnClick(func() {
				c.WriteClipboard(keyGridTSV(kv, rows, cols, false))
			})
			sm.Item(locales.CopySelectionTSVHeader()).OnClick(func() {
				c.WriteClipboard(keyGridTSV(kv, rows, cols, true))
			})
			sm.Item(locales.CopySelectionCSV()).OnClick(func() {
				c.WriteClipboard(keyGridCSV(kv, rows, cols))
			})
		})
	}
	m.Item(locales.ViewFullContent()).OnClick(func() { a.openKeyCellViewer(t, row, dataCol) })
}

func keyViewPasteable(typ string) bool {
	switch typ {
	case "hash", "list", "set", "zset":
		return true
	}
	return false
}

// pasteKeySelection 把剪贴板 TSV 粘贴为键值表当前选区的修改（与结果网格同一套
// 选区对齐规则），通过 KeyMutator 提交后刷新键视图。
func (a *root) pasteKeySelection(t *keyTab) {
	defer a.tempChanged()
	if t == nil || t.value == nil || t.edit != nil {
		return
	}
	kv := t.value
	if !a.keyEditable(t) {
		t.err = locales.KeyPasteUnsupported()
		return
	}
	if t.binaryFields {
		t.err = locales.KeyBinaryFieldsLocked()
		return
	}
	if !keyViewPasteable(kv.Type) {
		t.err = locales.KeyPasteUnsupported()
		return
	}
	values := pasteGridText(ui.Current().Clipboard().Text())
	if len(values) == 0 {
		return
	}
	rows, cols, _ := a.keyGridSelection(t, kv)
	if len(rows) == 0 || len(cols) == 0 {
		return
	}
	grid, targetRows, targetCols, ok := alignPasteGrid(values, rows, cols, len(kv.Rows), len(kv.Columns))
	if !ok {
		t.err = locales.EditPasteMismatch(len(rows), len(cols))
		return
	}
	edit, err := buildKeyPasteEdit(kv, targetRows, targetCols, grid)
	if err != nil {
		t.err = err.Error()
		return
	}
	if keyPasteEmpty(edit) {
		return
	}
	edit.Expect = kv.Fingerprint
	t.err = ""
	t.conflict, t.conflictOp = false, ""
	a.applyKeyViewEdit(t, edit)
}

func keyPasteEmpty(edit engine.KeyEdit) bool {
	switch edit.Op {
	case engine.KeyListApply:
		return len(edit.Sets) == 0 && len(edit.Inserts) == 0 && len(edit.Deletes) == 0
	case engine.KeySetEntries:
		return len(edit.Entries) == 0
	}
	return false
}

func buildKeyPasteEdit(kv *engine.KeyValue, rows, cols []int, grid [][]string) (engine.KeyEdit, error) {
	var edit engine.KeyEdit
	targets := map[int]map[string]string{}
	for i, row := range rows {
		if row < 0 || row >= len(kv.Rows) {
			continue
		}
		m := targets[row]
		if m == nil {
			m = map[string]string{}
			targets[row] = m
		}
		for j, col := range cols {
			if col >= 0 && col < len(kv.Columns) {
				m[kv.Columns[col]] = grid[i][j]
			}
		}
	}
	rowOrder := make([]int, 0, len(targets))
	for row := range targets {
		rowOrder = append(rowOrder, row)
	}
	slices.Sort(rowOrder)

	switch kv.Type {
	case "list":
		edit.Op = engine.KeyListApply
		vi, ii := keyColumn(kv, "value"), keyColumn(kv, "index")
		for _, row := range rowOrder {
			text, ok := targets[row]["value"]
			if !ok || text == keyCellString(kv.Rows[row], vi) {
				continue
			}
			edit.Sets = append(edit.Sets, engine.ListSet{Index: cellInt(kv.Rows[row], ii), Value: text})
		}
	case "hash":
		edit.Op = engine.KeySetEntries
		fi, vi := keyColumn(kv, "field"), keyColumn(kv, "value")
		for _, row := range rowOrder {
			origField, origValue := keyCellString(kv.Rows[row], fi), keyCellString(kv.Rows[row], vi)
			field, value := origField, origValue
			if s, ok := targets[row]["field"]; ok {
				field = s
			}
			if s, ok := targets[row]["value"]; ok {
				value = s
			}
			if field == origField && value == origValue {
				continue
			}
			if field == "" {
				return engine.KeyEdit{}, errors.New(locales.KeyPasteFieldEmpty())
			}
			edit.Entries = append(edit.Entries, engine.KeyEntry{Field: field, Orig: origField, Value: value})
		}
	case "set":
		edit.Op = engine.KeySetEntries
		mi := keyColumn(kv, "member")
		for _, row := range rowOrder {
			text, ok := targets[row]["member"]
			if !ok {
				continue
			}
			orig := keyCellString(kv.Rows[row], mi)
			if text == orig {
				continue
			}
			if text == "" {
				return engine.KeyEdit{}, errors.New(locales.KeyPasteFieldEmpty())
			}
			edit.Entries = append(edit.Entries, engine.KeyEntry{Field: text, Orig: orig})
		}
	case "zset":
		edit.Op = engine.KeySetEntries
		si, mi := keyColumn(kv, "score"), keyColumn(kv, "member")
		for _, row := range rowOrder {
			origScore, origMember := keyCellString(kv.Rows[row], si), keyCellString(kv.Rows[row], mi)
			scoreText, member := origScore, origMember
			if s, ok := targets[row]["score"]; ok {
				scoreText = s
			}
			if s, ok := targets[row]["member"]; ok {
				member = s
			}
			if scoreText == origScore && member == origMember {
				continue
			}
			score, err := strconv.ParseFloat(strings.TrimSpace(scoreText), 64)
			if err != nil {
				return engine.KeyEdit{}, errors.New(locales.KeyPasteScoreInvalid(scoreText))
			}
			if member == "" {
				return engine.KeyEdit{}, errors.New(locales.KeyPasteFieldEmpty())
			}
			edit.Entries = append(edit.Entries, engine.KeyEntry{Field: member, Orig: origMember, Score: score})
		}
	}
	return edit, nil
}

// applyKeyViewEdit 直接提交键值表里的粘贴修改；冲突时保留待重试的编辑。
func (a *root) applyKeyViewEdit(t *keyTab, edit engine.KeyEdit) {
	if t.saving {
		return
	}
	sess := a.sessionFor(t.connID)
	mut, ok := sess.(engine.KeyMutator)
	if !ok {
		t.err = locales.TreeUnsupported()
		return
	}
	t.saving = true
	var err error
	a.runBackground(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err = mut.EditKey(ctx, t.db, t.key, edit)
	}, func() {
		t.saving = false
		if !a.keyAlive(t) {
			return
		}
		if err != nil {
			if errors.Is(err, engine.ErrKeyChanged) {
				e := edit
				t.conflict, t.conflictOp, t.pendingPaste = true, "paste", &e
				t.err = locales.KeyConflict()
			} else {
				t.err = app.ErrorText(err)
			}
			a.tempChanged()
			return
		}
		t.conflict, t.conflictOp, t.pendingPaste, t.err = false, "", nil, ""
		a.keyReload(t)
	})
}

// keyCellTextDisplay 是键值表单元格的展示文本（与结果表格一致，长文本截断）。
func keyCellTextDisplay(v any) string {
	return escapeControlChars(cellTextDisplay(v))
}
