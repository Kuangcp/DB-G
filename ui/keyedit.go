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
	value   string
	rows    []keyEditRow
	push    string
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
	defer a.bumpTabs()
	if !a.keyEditable(t) || !keyEditableType(t.value.Type) || t.binary {
		return
	}
	st := &keyEditState{}
	switch t.value.Type {
	case "string":
		if len(t.value.Rows) > 0 && len(t.value.Rows[0]) > 0 {
			st.value = fmt.Sprint(t.value.Rows[0][0])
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
	defer a.bumpTabs()
	t.edit = nil
	t.conflict = false
	t.conflictOp = ""
	t.err = ""
}

func (a *root) keyBuildEdit(t *keyTab, force bool) (engine.KeyEdit, error) {
	edit := engine.KeyEdit{Expect: t.value.Fingerprint, Force: force}
	switch t.value.Type {
	case "string":
		edit.Op = engine.KeyReplaceValue
		edit.Value = t.edit.value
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
			a.bumpTabs()
			return
		}
		t.edit = nil
		t.conflict, t.conflictOp, t.err = false, "", ""
		a.keyReload(t)
	})
}

func (a *root) keyAddRow(t *keyTab) {
	defer a.bumpTabs()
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
	defer a.bumpTabs()
	if t.edit == nil || i < 0 || i >= len(t.edit.rows) {
		return
	}
	t.edit.rows[i].deleted = !t.edit.rows[i].deleted
}

func (a *root) keyPush(t *keyTab, left bool, force bool) {
	if t.saving || t.edit == nil || strings.TrimSpace(t.edit.push) == "" {
		return
	}
	sess := a.sessionFor(t.connID)
	mut, ok := sess.(engine.KeyMutator)
	if !ok {
		return
	}
	value := t.edit.push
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
	sec, err := strconv.Atoi(strings.TrimSpace(t.ttlText))
	if t.ttlText != "" && (err != nil || sec < 0) {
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
		t.ttlOpen, t.ttlText, t.ttlErr = false, "", ""
		t.conflict, t.conflictOp, t.err = false, "", ""
		a.keyReload(t)
	})
}

func (a *root) keyRenameApply(t *keyTab, force bool) {
	if t.saving {
		return
	}
	newKey := strings.TrimSpace(t.renameText)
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
		t.renameOpen, t.renameText = false, ""
		if p, ok := a.store.Get(t.connID); ok {
			a.reloadKeyspace(p, t.db)
		}
		a.keyReload(t)
	})
}

func (a *root) keyStreamBeginAdd(t *keyTab) {
	defer a.bumpTabs()
	t.streamOpen = true
	t.streamID = ""
	t.streamRows = []keyEditRow{{}}
	t.streamDelID = ""
	t.err = ""
}

func (a *root) keyStreamRemoveRow(t *keyTab, i int) {
	if i < 0 || i >= len(t.streamRows) {
		return
	}
	t.streamRows = append(t.streamRows[:i], t.streamRows[i+1:]...)
}

func (a *root) keyStreamAdd(t *keyTab, force bool) {
	if t.saving {
		return
	}
	sess := a.sessionFor(t.connID)
	mut, ok := sess.(engine.KeyMutator)
	if !ok {
		return
	}
	entries := make([]engine.KeyEntry, 0, len(t.streamRows))
	for _, r := range t.streamRows {
		if r.field == "" {
			continue
		}
		entries = append(entries, engine.KeyEntry{Field: r.field, Value: r.value})
	}
	if len(entries) == 0 {
		t.err = locales.KeyStreamFieldsRequired()
		return
	}
	edit := engine.KeyEdit{
		Op: engine.KeyStreamAdd, ID: strings.TrimSpace(t.streamID),
		Entries: entries, Expect: t.value.Fingerprint, Force: force,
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
				t.conflict, t.conflictOp = true, "stream-add"
				t.err = locales.KeyConflict()
			} else {
				t.err = app.ErrorText(err)
			}
			return
		}
		t.streamOpen, t.streamID, t.streamRows = false, "", nil
		t.conflict, t.conflictOp, t.err = false, "", ""
		a.keyReload(t)
	})
}

func (a *root) keyStreamDelete(t *keyTab, id string, force bool) {
	if t.saving || id == "" {
		return
	}
	sess := a.sessionFor(t.connID)
	mut, ok := sess.(engine.KeyMutator)
	if !ok {
		return
	}
	edit := engine.KeyEdit{
		Op: engine.KeyStreamDelete, IDs: []string{id},
		Expect: t.value.Fingerprint, Force: force,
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
				t.conflict, t.conflictOp = true, "stream-del"
				t.err = locales.KeyConflict()
			} else {
				t.err = app.ErrorText(err)
			}
			return
		}
		t.streamDelID = ""
		t.conflict, t.conflictOp, t.err = false, "", ""
		a.keyReload(t)
	})
}

// keyStreamTools 渲染追加/删除条目的写操作与消费组只读信息。
func (a *root) keyStreamTools(t *keyTab) {
	mutable := a.keyEditable(t)
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if mutable && t.streamOpen {
		ui.Column().Style(style.Gap(4)).Children(func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				ui.Text(locales.KeyStreamID()).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep t.streamID in a *ui.Signal and pass it
				ui.TextInput(ptrSignal(&t.streamID)).Placeholder(locales.KeyStreamIDPlaceholder()).Style(style.Width(220))
			})
			for i := range t.streamRows {
				r := &t.streamRows[i]
				ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep r.field in a *ui.Signal and pass it
					ui.TextInput(ptrSignal(&r.field)).Placeholder(locales.KeyStreamField()).Style(style.Width(style.Fill), style.Height(style.Fill))
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep r.value in a *ui.Signal and pass it
					ui.TextInput(ptrSignal(&r.value)).Placeholder(locales.KeyStreamValue()).Style(style.Width(style.Fill), style.Height(style.Fill))
					iconButtonPlain(iconTrash, locales.KeyStreamDeleteEntry(), style.Palette.Danger).OnClick(func() {
						a.keyStreamRemoveRow(t, i)
					})
				})
			}
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				// TODO(mygo 1.0): this handler changes t.streamRows, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button(locales.KeyAddRow()).OnClick(func() {
					t.streamRows = append(t.streamRows, keyEditRow{})
				})
				ui.Button(locales.KeySave()).OnClick(func() {
					a.keyStreamAdd(t, false)
				})
				// TODO(mygo 1.0): this handler changes t.streamOpen, t.streamID, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button(locales.KeyCancel()).OnClick(func() {
					t.streamOpen, t.streamID, t.streamRows = false, "", nil
				})
			})
		})
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if mutable && t.streamDelID != "" {
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text(locales.KeyStreamDeleteConfirm(t.streamDelID)).Style(style.TextColor(style.Palette.Danger))
			ui.Button(locales.KeyDeleteConfirmAction()).Style(style.TextColor(style.Palette.Danger)).OnClick(func() {
				a.keyStreamDelete(t, t.streamDelID, false)
			})
			// TODO(mygo 1.0): this handler changes t.streamDelID, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.KeyCancel()).OnClick(func() {
				t.streamDelID = ""
			})
		})
	}
	a.keyStreamGroupsSection(t)
}

func (a *root) keyStreamLoadGroups(t *keyTab) {
	sess := a.sessionFor(t.connID)
	inspector, ok := sess.(engine.StreamInspector)
	if !ok {
		return
	}
	t.groupsLoading = true
	t.groupsSeq++
	seq := t.groupsSeq
	var groups []engine.StreamGroup
	var err error
	a.runBackground(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		groups, err = inspector.StreamGroups(ctx, t.db, t.key)
	}, func() {
		if !a.keyAlive(t) || seq != t.groupsSeq {
			return
		}
		t.groupsLoading = false
		if err != nil {
			t.groupsErr = app.ErrorText(err)
			return
		}
		t.groups, t.groupsLoaded, t.groupsErr = groups, true, ""
	})
}

func (a *root) keyStreamEnsureGroups(t *keyTab) {
	if t.groupsLoaded || t.groupsLoading || t.groupsErr != "" {
		return
	}
	a.keyStreamLoadGroups(t)
}

func (a *root) keyStreamReloadGroups(t *keyTab) {
	t.groupsLoaded, t.groupsLoading, t.groupsErr = false, false, ""
	t.groups = nil
	t.pendingGroup, t.pending, t.pendingErr, t.pendingLoading = "", nil, "", false
	t.groupsSeq++
	t.pendingSeq++
	a.keyStreamLoadGroups(t)
}

func (a *root) keyStreamLoadPending(t *keyTab, group string) {
	sess := a.sessionFor(t.connID)
	inspector, ok := sess.(engine.StreamInspector)
	if !ok {
		return
	}
	t.pendingGroup = group
	t.pending, t.pendingErr = nil, ""
	t.pendingLoading = true
	t.pendingSeq++
	seq := t.pendingSeq
	var pending engine.StreamPending
	var err error
	a.runBackground(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		pending, err = inspector.StreamPending(ctx, t.db, t.key, group)
	}, func() {
		if !a.keyAlive(t) || seq != t.pendingSeq || t.pendingGroup != group {
			return
		}
		t.pendingLoading = false
		if err != nil {
			t.pendingErr = app.ErrorText(err)
			return
		}
		t.pending = &pending
		a.bumpTabs()
	})
}

// keyStreamGroupsSection 渲染消费组列表与选中组的 pending 摘要（只读）。
func (a *root) keyStreamGroupsSection(t *keyTab) {
	if t.value == nil || t.value.Type != "stream" {
		return
	}
	a.keyStreamEnsureGroups(t)

	ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
		ui.Text(locales.KeyStreamGroupsTitle()).Style(style.FontWeight(style.Bold), style.FontSize(12))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if t.groupsLoading {
			ui.Spinner()
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if t.groupsLoaded {
			ui.Text(strconv.Itoa(len(t.groups))).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
		}
		iconButtonPlain(iconRefresh, locales.KeyspaceRefresh(), style.Palette.TextMuted).OnClick(func() {
			a.keyStreamReloadGroups(t)
		})
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if t.groupsErr != "" {
		ui.Text(t.groupsErr).Style(style.TextColor(style.Palette.Danger), style.FontSize(11.5), style.SingleLine(true)).Tooltip(t.groupsErr)
	} else if t.groupsLoaded && len(t.groups) == 0 {
		ui.Text(locales.KeyStreamGroupsEmpty()).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
	}
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	for _, g := range t.groups {
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text(g.Name).Style(style.FontWeight(style.Bold), style.FontSize(11.5))
			ui.Text(locales.KeyStreamGroupConsumers()+" "+strconv.FormatInt(g.Consumers, 10)).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
			ui.Text(locales.KeyStreamGroupPending()+" "+strconv.FormatInt(g.Pending, 10)).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
			if g.LastDeliveredID != "" {
				ui.Text(locales.KeyStreamLastID()+" "+g.LastDeliveredID).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
			}
			if g.Lag >= 0 {
				ui.Text(locales.KeyStreamGroupLag()+" "+strconv.FormatInt(g.Lag, 10)).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
			}
			ui.Spacer()
			// TODO(mygo 1.0): this handler changes t.pendingGroup, t.pending, t.pendingErr, t.pendingLoading, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.KeyStreamPendingTitle()).OnClick(func() {
				if t.pendingGroup == g.Name {
					t.pendingGroup, t.pending, t.pendingErr, t.pendingLoading = "", nil, "", false
				} else {
					a.keyStreamLoadPending(t, g.Name)
				}
			})
		})
		if t.pendingGroup != g.Name {
			continue
		}
		ui.Column().Style(style.Gap(2), style.PaddingStart(12)).Children(func() {
			switch {
			case t.pendingLoading:
				ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
					ui.Spinner()
					ui.Text(locales.TreeLoadingMeta()).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
				})
			case t.pendingErr != "":
				ui.Text(t.pendingErr).Style(style.FontSize(11), style.TextColor(style.Palette.Danger), style.SingleLine(true)).Tooltip(t.pendingErr)
			case t.pending != nil:
				if t.pending.Count == 0 {
					ui.Text(locales.KeyStreamPendingEmpty()).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
					return
				}
				ui.Text(locales.KeyStreamPendingRange(int(t.pending.Count), t.pending.MinID, t.pending.MaxID)).
					Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
				if len(t.pending.Consumers) > 0 {
					ui.Text(locales.KeyStreamPendingConsumers()).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
					for _, pc := range t.pending.Consumers {
						ui.Text(pc.Name+" · "+strconv.FormatInt(pc.Pending, 10)).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
					}
				}
			}
		})
	}
}

func (a *root) keyListBeginInsert(t *keyTab) {
	defer a.bumpTabs()
	t.listInsertOpen = true
	t.listInsertIndex = ""
	t.listInsertValue = ""
	t.listInsertMode = 0
	t.listDelOpen = false
	t.err = ""
}

func (a *root) keyListDelete(t *keyTab, index int64, force bool) {
	if t.saving || index < 0 {
		return
	}
	sess := a.sessionFor(t.connID)
	mut, ok := sess.(engine.KeyMutator)
	if !ok {
		return
	}
	edit := engine.KeyEdit{
		Op: engine.KeyListDelete, Entries: []engine.KeyEntry{{Index: index}},
		Expect: t.value.Fingerprint, Force: force,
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
				t.conflict, t.conflictOp = true, "list-del"
				t.err = locales.KeyConflict()
			} else {
				t.err = app.ErrorText(err)
			}
			return
		}
		t.listDelOpen = false
		t.conflict, t.conflictOp, t.err = false, "", ""
		a.keyReload(t)
	})
}

func (a *root) keyListInsert(t *keyTab, force bool) {
	if t.saving || t.edit != nil {
		return
	}
	index, err := strconv.ParseInt(strings.TrimSpace(t.listInsertIndex), 10, 64)
	if err != nil || index < 0 || (t.value.Total >= 0 && index >= t.value.Total) {
		t.err = locales.KeyListIndexInvalid()
		return
	}
	sess := a.sessionFor(t.connID)
	mut, ok := sess.(engine.KeyMutator)
	if !ok {
		return
	}
	edit := engine.KeyEdit{
		Op: engine.KeyListInsert, After: t.listInsertMode == 1,
		Entries: []engine.KeyEntry{{Index: index, Value: t.listInsertValue}},
		Expect:  t.value.Fingerprint, Force: force,
	}
	t.saving = true
	var editErr error
	a.runBackground(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		editErr = mut.EditKey(ctx, t.db, t.key, edit)
	}, func() {
		t.saving = false
		if !a.keyAlive(t) {
			return
		}
		if editErr != nil {
			if errors.Is(editErr, engine.ErrKeyChanged) {
				t.conflict, t.conflictOp = true, "list-insert"
				t.err = locales.KeyConflict()
			} else {
				t.err = app.ErrorText(editErr)
			}
			return
		}
		t.listInsertOpen, t.listInsertIndex, t.listInsertValue = false, "", ""
		t.conflict, t.conflictOp, t.err = false, "", ""
		a.keyReload(t)
	})
}

// keyListTools 渲染按索引插入表单与删除确认；只在只读列表视图出现。
func (a *root) keyListTools(t *keyTab) {
	if !a.keyEditable(t) {
		return
	}

	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if t.listInsertOpen {
		ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Text(locales.KeyListIndex()).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep t.listInsertIndex in a *ui.Signal and pass it
			ui.TextInput(ptrSignal(&t.listInsertIndex)).Placeholder(locales.KeyListIndexPlaceholder()).Style(style.Width(120))
			// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep t.listInsertMode in a *ui.Signal and pass it
			ui.Segmented(ptrSignal(&t.listInsertMode), locales.KeyListBefore(), locales.KeyListAfter())
			ui.Text(locales.KeyListValue()).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep t.listInsertValue in a *ui.Signal and pass it
			ui.TextInput(ptrSignal(&t.listInsertValue)).Placeholder(locales.KeyListValuePlaceholder()).Style(style.Width(style.Fill), style.Height(style.Fill))
			ui.Button(locales.KeyApply()).OnClick(func() {
				if t.edit != nil {
					a.keyListAddPendingInsert(t)
				} else {
					a.keyListInsert(t, false)
				}
			})
			// TODO(mygo 1.0): this handler changes t.listInsertOpen, t.listInsertIndex, t.listInsertValue, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.KeyCancel()).OnClick(func() {
				t.listInsertOpen, t.listInsertIndex, t.listInsertValue = false, "", ""
			})
		})
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if t.listDelOpen && t.edit == nil {
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text(locales.KeyListDeleteConfirm(int(t.listDelIndex))).Style(style.TextColor(style.Palette.Danger))
			ui.Button(locales.KeyDeleteConfirmAction()).Style(style.TextColor(style.Palette.Danger)).OnClick(func() {
				a.keyListDelete(t, t.listDelIndex, false)
			})
			// TODO(mygo 1.0): this handler changes t.listDelOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.KeyCancel()).OnClick(func() {
				t.listDelOpen = false
				a.bumpTabs()
			})
		})
	}
	// 编辑模式下的插入先挂进待提交列表，和其它改动一起随保存提交。
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if t.edit != nil {
		for i, in := range t.edit.inserts {
			dir := locales.KeyListBefore()
			if in.after {
				dir = locales.KeyListAfter()
			}
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				ui.Text(locales.KeyListInsert()+" "+strconv.FormatInt(in.index, 10)+" "+dir+" → "+escapeControlChars(in.value)).
					Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
				ui.Spacer()
				// TODO(mygo 1.0): this handler changes t.edit.inserts, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				iconButtonPlain(iconTrash, locales.CommonClose(), style.Palette.Danger).OnClick(func() {
					t.edit.inserts = append(t.edit.inserts[:i], t.edit.inserts[i+1:]...)
				})
			})
		}
	}
}

// keyListAddPendingInsert 把编辑模式下的插入挂到待提交列表。
func (a *root) keyListAddPendingInsert(t *keyTab) {
	defer a.bumpTabs()
	if t.edit == nil {
		return
	}
	index, err := strconv.ParseInt(strings.TrimSpace(t.listInsertIndex), 10, 64)
	if err != nil || index < 0 || (t.value.Total >= 0 && index >= t.value.Total) {
		t.err = locales.KeyListIndexInvalid()
		return
	}
	for _, r := range t.edit.rows {
		if r.index == index && r.deleted {
			t.err = locales.KeyListDeletedTarget()
			return
		}
	}
	t.edit.inserts = append(t.edit.inserts, keyListInsertDraft{
		index: index, value: t.listInsertValue, after: t.listInsertMode == 1,
	})
	t.listInsertOpen, t.listInsertIndex, t.listInsertValue = false, "", ""
	t.err = ""
}

func (a *root) keyForceConflict(t *keyTab) {
	defer a.bumpTabs()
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
	// TODO(mygo 1.0): ui.Table takes the items and a key in 1.0, not a *ListState: legacyTable(items, key, columns, func(it T, col int) { … }); selection is .Select or .SelectMany
	legacyTable(&t.list, cols, len(st.rows), func(row, col int) {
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
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch typ {
		case "hash":
			if col == 0 {
				if r.fieldBinary {
					ui.Text(escapeControlChars(r.field)).Style(style.SingleLine(true))
				} else {
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep r.field in a *ui.Signal and pass it
					ui.TextInput(ptrSignal(&r.field)).Style(style.Width(style.Fill), style.Height(style.Fill)).Disabled(r.deleted)
				}
			} else if r.valueBinary {
				ui.Text(escapeControlChars(r.value)).Style(style.SingleLine(true))
			} else {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep r.value in a *ui.Signal and pass it
				ui.TextInput(ptrSignal(&r.value)).Style(style.Width(style.Fill), style.Height(style.Fill)).Disabled(r.deleted)
			}
		case "set":
			if r.fieldBinary {
				ui.Text(escapeControlChars(r.field)).Style(style.SingleLine(true))
			} else {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep r.field in a *ui.Signal and pass it
				ui.TextInput(ptrSignal(&r.field)).Style(style.Width(style.Fill), style.Height(style.Fill)).Disabled(r.deleted)
			}
		case "zset":
			if col == 0 {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep r.score in a *ui.Signal and pass it
				ui.TextInput(ptrSignal(&r.score)).Style(style.Width(style.Fill), style.Height(style.Fill)).Disabled(r.deleted)
			} else if r.fieldBinary {
				ui.Text(escapeControlChars(r.field)).Style(style.SingleLine(true))
			} else {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep r.field in a *ui.Signal and pass it
				ui.TextInput(ptrSignal(&r.field)).Style(style.Width(style.Fill), style.Height(style.Fill)).Disabled(r.deleted)
			}
		case "list":
			if col == 0 {
				ui.Text(strconv.FormatInt(r.index, 10)).Style(style.TextColor(style.Palette.TextMuted))
			} else if r.valueBinary {
				ui.Text(escapeControlChars(r.value)).Style(style.SingleLine(true))
			} else {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep r.value in a *ui.Signal and pass it
				ui.TextInput(ptrSignal(&r.value)).Style(style.Width(style.Fill), style.Height(style.Fill)).Disabled(r.deleted)
			}
		}
	}).Key("keyedit:"+t.id).
		Style(style.Grow(1), style.Width(style.Fill))
	ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if typ == "hash" || typ == "set" || typ == "zset" {
			ui.Button(locales.KeyAddRow()).OnClick(func() {
				a.keyAddRow(t)
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if typ == "list" {
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep st.push in a *ui.Signal and pass it
			ui.TextInput(ptrSignal(&st.push)).Placeholder(locales.KeyPushValue()).Style(style.Width(style.Fill), style.Height(style.Fill))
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
	// TODO(mygo 1.0): ui.TextArea takes a signal in 1.0, not a pointer: keep t.edit.value in a *ui.Signal and pass it
	ui.TextArea(ptrSignal(&t.edit.value)).Lines(8, 24).Style(style.Grow(1), style.Width(style.Fill))
}
