package ui

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

func (a *root) keyListBeginInsert(t *keyTab) {
	defer a.tempChanged()
	t.listInsertOpen = true
	t.listInsertIndex.Set("")
	t.listInsertValue.Set("")
	t.listInsertMode.Set(0)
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
	index, err := strconv.ParseInt(strings.TrimSpace(t.listInsertIndex.Peek()), 10, 64)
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
		Op: engine.KeyListInsert, After: t.listInsertMode.Peek() == 1,
		Entries: []engine.KeyEntry{{Index: index, Value: t.listInsertValue.Peek()}},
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
		t.listInsertOpen = false
		t.listInsertIndex.Set("")
		t.listInsertValue.Set("")
		t.conflict, t.conflictOp, t.err = false, "", ""
		a.keyReload(t)
	})
}

// keyListTools 渲染按索引插入表单与删除确认；只在只读列表视图出现。
func (a *root) keyListTools(t *keyTab) {
	if !a.keyEditable(t) {
		return
	}

	if t.listInsertOpen {
		ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Text(locales.KeyListIndex()).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			textInput(t.listInsertIndex).Placeholder(locales.KeyListIndexPlaceholder()).Style(style.Width(120))
			ui.Segmented(t.listInsertMode, locales.KeyListBefore(), locales.KeyListAfter())
			ui.Text(locales.KeyListValue()).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			textInput(t.listInsertValue).Placeholder(locales.KeyListValuePlaceholder()).Style(style.Width(style.Fill), style.Height(style.Fill))
			ui.Button(locales.KeyApply()).OnClick(func() {
				if t.edit != nil {
					a.keyListAddPendingInsert(t)
				} else {
					a.keyListInsert(t, false)
				}
			})
			ui.Button(locales.KeyCancel()).OnClick(func() {
				t.listInsertOpen = false
				t.listInsertIndex.Set("")
				t.listInsertValue.Set("")
			})
		})
	}
	if t.listDelOpen && t.edit == nil {
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text(locales.KeyListDeleteConfirm(int(t.listDelIndex))).Style(style.TextColor(style.Palette.Danger))
			ui.Button(locales.KeyDeleteConfirmAction()).Style(style.TextColor(style.Palette.Danger)).OnClick(func() {
				a.keyListDelete(t, t.listDelIndex, false)
			})
			ui.Button(locales.KeyCancel()).OnClick(func() {
				t.listDelOpen = false
				a.tempChanged()
			})
		})
	}
	// 编辑模式下的插入先挂进待提交列表，和其它改动一起随保存提交。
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
				iconButtonPlain(iconTrash, locales.CommonClose(), style.Palette.Danger).OnClick(func() {
					t.edit.inserts = append(t.edit.inserts[:i], t.edit.inserts[i+1:]...)
				})
			})
		}
	}
}

// keyListAddPendingInsert 把编辑模式下的插入挂到待提交列表。
func (a *root) keyListAddPendingInsert(t *keyTab) {
	defer a.tempChanged()
	if t.edit == nil {
		return
	}
	index, err := strconv.ParseInt(strings.TrimSpace(t.listInsertIndex.Peek()), 10, 64)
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
		index: index, value: t.listInsertValue.Peek(), after: t.listInsertMode.Peek() == 1,
	})
	t.listInsertOpen = false
	t.listInsertIndex.Set("")
	t.listInsertValue.Set("")
	t.err = ""
}
