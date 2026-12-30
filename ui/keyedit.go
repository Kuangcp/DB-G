package ui

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

type keyEditRow struct {
	index     int64
	field     string
	value     string
	score     string
	origField string
	origValue string
	origScore string
	deleted   bool
	isNew     bool
	// 字段/成员或值含不可显示字节：只读展示转义文本，不提供 TextInput。
	fieldBinary bool
	valueBinary bool
}

type keyListInsertDraft struct {
	index int64
	value string
	after bool
}

type keyEditState struct {
	value   *ui.Signal[string]
	rows    []keyEditRow
	push    *ui.Signal[string]
	inserts []keyListInsertDraft
}

func keyEditableType(typ string) bool {
	switch typ {
	case "string", "hash", "list", "set", "zset":
		return true
	}
	return false
}

func (a *root) keyEditable(t *keyTab) bool {
	if t == nil || t.value == nil {
		return false
	}
	sess := a.sessionFor(t.connID)
	return sess != nil && sess.Caps().Has(engine.CapKeyEdit)
}

func (a *root) keyBeginEdit(t *keyTab) {
	defer a.tempChanged()
	if !a.keyEditable(t) || !keyEditableType(t.value.Type) || t.binary {
		return
	}
	st := &keyEditState{value: ui.NewSignal(""), push: ui.NewSignal("")}
	switch t.value.Type {
	case "string":
		if len(t.value.Rows) > 0 && len(t.value.Rows[0]) > 0 {
			st.value.Set(fmt.Sprint(t.value.Rows[0][0]))
		}
	case "hash":
		fi, vi := keyColumn(t.value, "field"), keyColumn(t.value, "value")
		for _, r := range t.value.Rows {
			row := keyEditRow{field: keyCellString(r, fi), value: keyCellString(r, vi)}
			row.origField, row.origValue = row.field, row.value
			st.rows = append(st.rows, row)
		}
	case "set":
		mi := keyColumn(t.value, "member")
		for _, r := range t.value.Rows {
			row := keyEditRow{field: keyCellString(r, mi)}
			row.origField = row.field
			st.rows = append(st.rows, row)
		}
	case "zset":
		si, mi := keyColumn(t.value, "score"), keyColumn(t.value, "member")
		for _, r := range t.value.Rows {
			row := keyEditRow{score: keyCellString(r, si), field: keyCellString(r, mi)}
			row.origScore, row.origField = row.score, row.field
			st.rows = append(st.rows, row)
		}
	case "list":
		ii, vi := keyColumn(t.value, "index"), keyColumn(t.value, "value")
		for _, r := range t.value.Rows {
			row := keyEditRow{index: cellInt(r, ii), value: keyCellString(r, vi)}
			row.origValue = row.value
			st.rows = append(st.rows, row)
		}
	}
	t.edit = st
	t.listDelOpen, t.listInsertOpen = false, false
	t.err = ""
	t.conflict = false
	for i := range st.rows {
		r := &st.rows[i]
		switch t.value.Type {
		case "hash":
			r.fieldBinary = !isTextBytes([]byte(r.field))
			r.valueBinary = !isTextBytes([]byte(r.value))
		case "set", "zset":
			r.fieldBinary = !isTextBytes([]byte(r.field))
		case "list":
			r.valueBinary = !isTextBytes([]byte(r.value))
		}
	}
}

func keyColumn(kv *engine.KeyValue, name string) int {
	for i, c := range kv.Columns {
		if c == name {
			return i
		}
	}
	return -1
}

func keyCellString(row []any, i int) string {
	if i < 0 || i >= len(row) || row[i] == nil {
		return ""
	}
	return fmt.Sprint(row[i])
}

// keyValueHasBinary 报告集合类键里是否有不可直接编辑的字段/成员/值。
func keyValueHasBinary(kv *engine.KeyValue) bool {
	if kv == nil {
		return false
	}
	check := func(row []any, i int) bool {
		if i < 0 || i >= len(row) {
			return false
		}
		s, ok := row[i].(string)
		return ok && !isTextBytes([]byte(s))
	}
	switch kv.Type {
	case "hash":
		fi, vi := keyColumn(kv, "field"), keyColumn(kv, "value")
		for _, r := range kv.Rows {
			if check(r, fi) || check(r, vi) {
				return true
			}
		}
	case "set", "zset":
		mi := keyColumn(kv, "member")
		for _, r := range kv.Rows {
			if check(r, mi) {
				return true
			}
		}
	case "list":
		vi := keyColumn(kv, "value")
		for _, r := range kv.Rows {
			if check(r, vi) {
				return true
			}
		}
	}
	return false
}

func cellInt(row []any, i int) int64 {
	if i < 0 || i >= len(row) {
		return 0
	}
	switch v := row[i].(type) {
	case int64:
		return v
	case int:
		return int64(v)
	case string:
		n, _ := strconv.ParseInt(v, 10, 64)
		return n
	}
	return 0
}

func (a *root) keyCancelEdit(t *keyTab) {
	defer a.tempChanged()
	t.edit = nil
	t.conflict = false
	t.conflictOp = ""
	t.pendingPaste = nil
	t.err = ""
}

func (a *root) keyBuildEdit(t *keyTab, force bool) (engine.KeyEdit, error) {
	edit := engine.KeyEdit{Expect: t.value.Fingerprint, Force: force}
	switch t.value.Type {
	case "string":
		edit.Op = engine.KeyReplaceValue
		edit.Value = t.edit.value.Peek()
	case "list":
		edit.Op = engine.KeyListApply
		deleted := map[int64]bool{}
		for _, r := range t.edit.rows {
			if r.deleted {
				deleted[r.index] = true
				continue
			}
			if r.value != r.origValue {
				edit.Sets = append(edit.Sets, engine.ListSet{Index: r.index, Value: r.value})
			}
		}
		for _, r := range t.edit.rows {
			if r.deleted {
				edit.Deletes = append(edit.Deletes, r.index)
			}
		}
		for _, in := range t.edit.inserts {
			if deleted[in.index] {
				return edit, errors.New(locales.KeyListDeletedTarget())
			}
			edit.Inserts = append(edit.Inserts, engine.ListInsertion{Index: in.index, Value: in.value, After: in.after})
		}
	case "hash":
		edit.Op = engine.KeySetEntries
		for _, r := range t.edit.rows {
			e, err := hashEditEntry(r)
			if err != nil {
				return edit, err
			}
			if e != nil {
				edit.Entries = append(edit.Entries, *e)
			}
		}
	case "set":
		edit.Op = engine.KeySetEntries
		for _, r := range t.edit.rows {
			if r.deleted {
				if !r.isNew && r.origField != "" {
					edit.Entries = append(edit.Entries, engine.KeyEntry{Field: r.origField, Orig: r.origField, Deleted: true})
				}
				continue
			}
			if r.field == "" {
				continue
			}
			if r.isNew || r.field != r.origField {
				edit.Entries = append(edit.Entries, engine.KeyEntry{Field: r.field, Orig: r.origField})
			}
		}
	case "zset":
		edit.Op = engine.KeySetEntries
		for _, r := range t.edit.rows {
			if r.deleted {
				if !r.isNew && r.origField != "" {
					edit.Entries = append(edit.Entries, engine.KeyEntry{Field: r.origField, Orig: r.origField, Deleted: true})
				}
				continue
			}
			if r.field == "" {
				continue
			}
			score, err := strconv.ParseFloat(strings.TrimSpace(r.score), 64)
			if err != nil {
				return edit, fmt.Errorf("score %q: %w", r.score, err)
			}
			if r.isNew || r.field != r.origField || r.score != r.origScore {
				edit.Entries = append(edit.Entries, engine.KeyEntry{Field: r.field, Orig: r.origField, Score: score})
			}
		}
	}
	return edit, nil
}

func hashEditEntry(r keyEditRow) (*engine.KeyEntry, error) {
	if r.deleted {
		if r.isNew || r.origField == "" {
			return nil, nil
		}
		return &engine.KeyEntry{Field: r.origField, Orig: r.origField, Deleted: true}, nil
	}
	if r.field == "" {
		return nil, errors.New("hash field cannot be empty")
	}
	if r.isNew || r.field != r.origField || r.value != r.origValue {
		return &engine.KeyEntry{Field: r.field, Orig: r.origField, Value: r.value}, nil
	}
	return nil, nil
}

func (a *root) keySave(t *keyTab, force bool) {
	if t.saving || t.binary {
		return
	}
	sess := a.sessionFor(t.connID)
	mut, ok := sess.(engine.KeyMutator)
	if !ok {
		t.err = locales.TreeUnsupported()
		return
	}
	edit, err := a.keyBuildEdit(t, force)
	if err != nil {
		t.err = err.Error()
		return
	}
	t.saving = true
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
				t.conflict, t.conflictOp = true, "save"
				t.err = locales.KeyConflict()
			} else {
				t.err = app.ErrorText(err)
			}
			a.tempChanged()
			return
		}
		t.edit = nil
		t.conflict, t.conflictOp, t.err = false, "", ""
		a.keyReload(t)
	})
}

func (a *root) keyAddRow(t *keyTab) {
	defer a.tempChanged()
	if t.edit == nil {
		return
	}
	row := keyEditRow{isNew: true}
	if t.value != nil && t.value.Type == "zset" {
		row.score = "0"
	}
	t.edit.rows = append(t.edit.rows, row)
}

func (a *root) keyToggleDelete(t *keyTab, i int) {
	defer a.tempChanged()
	if t.edit == nil || i < 0 || i >= len(t.edit.rows) {
		return
	}
	t.edit.rows[i].deleted = !t.edit.rows[i].deleted
}

func (a *root) keyPush(t *keyTab, left bool, force bool) {
	if t.saving || t.edit == nil || strings.TrimSpace(t.edit.push.Peek()) == "" {
		return
	}
	sess := a.sessionFor(t.connID)
	mut, ok := sess.(engine.KeyMutator)
	if !ok {
		return
	}
	value := t.edit.push.Peek()
	edit := engine.KeyEdit{
		Op: engine.KeyListPush, Left: left, Force: force,
		Entries: []engine.KeyEntry{{Value: value}},
		Expect:  t.value.Fingerprint,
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
				t.conflict = true
				if left {
					t.conflictOp = "push-left"
				} else {
					t.conflictOp = "push-right"
				}
				t.err = locales.KeyConflict()
			} else {
				t.err = app.ErrorText(err)
			}
			return
		}
		t.edit = nil
		t.conflict, t.conflictOp, t.err = false, "", ""
		a.keyReload(t)
	})
}

func (a *root) keyDelete(t *keyTab, force bool) {
	if t.saving {
		return
	}
	sess := a.sessionFor(t.connID)
	mut, ok := sess.(engine.KeyMutator)
	if !ok {
		return
	}
	t.saving = true
	var err error
	a.runBackground(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err = mut.DeleteKey(ctx, t.db, t.key, t.value.Fingerprint, force)
	}, func() {
		t.saving = false
		if !a.keyAlive(t) {
			return
		}
		if err != nil {
			if errors.Is(err, engine.ErrKeyChanged) {
				t.conflict, t.conflictOp = true, "delete"
				t.err = locales.KeyConflict()
			} else {
				t.err = app.ErrorText(err)
			}
			return
		}
		a.closeKeyTab(t)
		if p, ok := a.store.Get(t.connID); ok {
			a.reloadKeyspace(p, t.db)
		}
	})
}

func (a *root) keyTTLApply(t *keyTab, force bool) {
	if t.saving {
		return
	}
	sess := a.sessionFor(t.connID)
	mut, ok := sess.(engine.KeyMutator)
	if !ok {
		return
	}
	sec, err := strconv.Atoi(strings.TrimSpace(t.ttlText.Peek()))
	if t.ttlText.Peek() != "" && (err != nil || sec < 0) {
		t.ttlErr = locales.KeyTTLInvalid()
		return
	}
	ttl := time.Duration(sec) * time.Second
	edit := engine.KeyEdit{Op: engine.KeyExpire, TTL: ttl, Expect: t.value.Fingerprint, Force: force}
	t.saving = true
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
				t.conflict, t.conflictOp = true, "ttl"
				t.err = locales.KeyConflict()
			} else {
				t.ttlErr = app.ErrorText(err)
			}
			return
		}
		t.ttlOpen = false
		t.ttlText.Set("")
		t.ttlErr = ""
		t.conflict, t.conflictOp, t.err = false, "", ""
		a.keyReload(t)
	})
}

func (a *root) keyRenameApply(t *keyTab, force bool) {
	if t.saving {
		return
	}
	newKey := strings.TrimSpace(t.renameText.Peek())
	if newKey == "" {
		return
	}
	sess := a.sessionFor(t.connID)
	mut, ok := sess.(engine.KeyMutator)
	if !ok {
		return
	}
	t.saving = true
	var err error
	a.runBackground(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err = mut.RenameKey(ctx, t.db, t.key, newKey, t.value.Fingerprint, force)
	}, func() {
		t.saving = false
		if !a.keyAlive(t) {
			return
		}
		if err != nil {
			if errors.Is(err, engine.ErrKeyChanged) {
				t.conflict, t.conflictOp = true, "rename"
				t.err = locales.KeyConflict()
			} else {
				t.err = app.ErrorText(err)
			}
			return
		}
		a.keyViewRenamed(t, newKey)
		t.renameOpen = false
		t.renameText.Set("")
		if p, ok := a.store.Get(t.connID); ok {
			a.reloadKeyspace(p, t.db)
		}
		a.keyReload(t)
	})
}

func (a *root) keyForceConflict(t *keyTab) {
	defer a.tempChanged()
	switch t.conflictOp {
	case "save":
		a.keySave(t, true)
	case "delete":
		a.keyDelete(t, true)
	case "ttl":
		a.keyTTLApply(t, true)
	case "rename":
		a.keyRenameApply(t, true)
	case "push-left":
		a.keyPush(t, true, true)
	case "push-right":
		a.keyPush(t, false, true)
	case "stream-add":
		a.keyStreamAdd(t, true)
	case "stream-del":
		a.keyStreamDelete(t, t.streamDelID, true)
	case "list-del":
		a.keyListDelete(t, t.listDelIndex, true)
	case "list-insert":
		a.keyListInsert(t, true)
	case "paste":
		if t.pendingPaste != nil {
			e := *t.pendingPaste
			e.Force = true
			a.applyKeyViewEdit(t, e)
		}
	}
}

func (a *root) keyEditTable(t *keyTab) {
	st := t.edit
	typ := t.value.Type

	var cols []ui.TableColumn
	switch typ {
	case "hash":
		cols = []ui.TableColumn{{Title: "field", ID: "field", Width: 200}, {Title: "value", ID: "value", Width: 320}, {Title: "", ID: "del", Width: 36}}
	case "set":
		cols = []ui.TableColumn{{Title: "member", ID: "member", Width: 420}, {Title: "", ID: "del", Width: 36}}
	case "zset":
		cols = []ui.TableColumn{{Title: "score", ID: "score", Width: 110}, {Title: "member", ID: "member", Width: 320}, {Title: "", ID: "del", Width: 36}}
	case "list":
		cols = []ui.TableColumn{{Title: "index", ID: "index", Width: 80}, {Title: "value", ID: "value", Width: 460}, {Title: "", ID: "del", Width: 36}}
	}
	items := make([]int, len(st.rows))
	for i := range items {
		items[i] = i
	}
	ui.Table(items, func(i int) int { return i }, cols, func(row, col int) {
		if row < 0 || row >= len(st.rows) {
			return
		}
		r := &st.rows[row]
		last := col == len(cols)-1 && (typ == "hash" || typ == "set" || typ == "zset" || typ == "list")
		if last {
			iconButtonPlain(iconTrash, locales.KeyDelete(), style.Palette.Danger).OnClick(func() {
				a.keyToggleDelete(t, row)
			})
			return
		}
		switch typ {
		case "hash":
			if col == 0 {
				if r.fieldBinary {
					ui.Text(escapeControlChars(r.field)).Style(style.SingleLine(true))
				} else {
					textInput(ptrSignal(&r.field)).Style(style.Width(style.Fill), style.Height(style.Fill)).Disabled(r.deleted)
				}
			} else if r.valueBinary {
				ui.Text(escapeControlChars(r.value)).Style(style.SingleLine(true))
			} else {
				textInput(ptrSignal(&r.value)).Style(style.Width(style.Fill), style.Height(style.Fill)).Disabled(r.deleted)
			}
		case "set":
			if r.fieldBinary {
				ui.Text(escapeControlChars(r.field)).Style(style.SingleLine(true))
			} else {
				textInput(ptrSignal(&r.field)).Style(style.Width(style.Fill), style.Height(style.Fill)).Disabled(r.deleted)
			}
		case "zset":
			if col == 0 {
				textInput(ptrSignal(&r.score)).Style(style.Width(style.Fill), style.Height(style.Fill)).Disabled(r.deleted)
			} else if r.fieldBinary {
				ui.Text(escapeControlChars(r.field)).Style(style.SingleLine(true))
			} else {
				textInput(ptrSignal(&r.field)).Style(style.Width(style.Fill), style.Height(style.Fill)).Disabled(r.deleted)
			}
		case "list":
			if col == 0 {
				ui.Text(strconv.FormatInt(r.index, 10)).Style(style.TextColor(style.Palette.TextMuted))
			} else if r.valueBinary {
				ui.Text(escapeControlChars(r.value)).Style(style.SingleLine(true))
			} else {
				textInput(ptrSignal(&r.value)).Style(style.Width(style.Fill), style.Height(style.Fill)).Disabled(r.deleted)
			}
		}
	}).Key("keyedit:"+t.id).
		Style(style.Grow(1), style.Width(style.Fill))
	ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
		if typ == "hash" || typ == "set" || typ == "zset" {
			ui.Button(locales.KeyAddRow()).OnClick(func() {
				a.keyAddRow(t)
			})
		}
		if typ == "list" {
			textInput(st.push).Placeholder(locales.KeyPushValue()).Style(style.Width(style.Fill), style.Height(style.Fill))
			ui.Button(locales.KeyPushLeft()).OnClick(func() {
				a.keyPush(t, true, false)
			})
			ui.Button(locales.KeyPushRight()).OnClick(func() {
				a.keyPush(t, false, false)
			})
		}
	})
}

func (a *root) keyEditString(t *keyTab) {
	textArea(t.edit.value).Lines(8, 24).Style(style.Grow(1), style.Width(style.Fill))
}
