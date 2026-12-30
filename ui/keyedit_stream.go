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

func (a *root) keyStreamBeginAdd(t *keyTab) {
	defer a.tempChanged()
	t.streamOpen = true
	t.streamID.Set("")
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
		Op: engine.KeyStreamAdd, ID: strings.TrimSpace(t.streamID.Peek()),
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
		t.streamOpen, t.streamRows = false, nil
		t.streamID.Set("")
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
	if mutable && t.streamOpen {
		ui.Column().Style(style.Gap(4)).Children(func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				ui.Text(locales.KeyStreamID()).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
				textInput(t.streamID).Placeholder(locales.KeyStreamIDPlaceholder()).Style(style.Width(220))
			})
			for i := range t.streamRows {
				r := &t.streamRows[i]
				ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
					textInput(ptrSignal(&r.field)).Placeholder(locales.KeyStreamField()).Style(style.Width(style.Fill), style.Height(style.Fill))
					textInput(ptrSignal(&r.value)).Placeholder(locales.KeyStreamValue()).Style(style.Width(style.Fill), style.Height(style.Fill))
					iconButtonPlain(iconTrash, locales.KeyStreamDeleteEntry(), style.Palette.Danger).OnClick(func() {
						a.keyStreamRemoveRow(t, i)
					})
				})
			}
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				ui.Button(locales.KeyAddRow()).OnClick(func() {
					t.streamRows = append(t.streamRows, keyEditRow{})
				})
				ui.Button(locales.KeySave()).OnClick(func() {
					a.keyStreamAdd(t, false)
				})
				ui.Button(locales.KeyCancel()).OnClick(func() {
					t.streamOpen, t.streamRows = false, nil
					t.streamID.Set("")
				})
			})
		})
	}
	if mutable && t.streamDelID != "" {
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text(locales.KeyStreamDeleteConfirm(t.streamDelID)).Style(style.TextColor(style.Palette.Danger))
			ui.Button(locales.KeyDeleteConfirmAction()).Style(style.TextColor(style.Palette.Danger)).OnClick(func() {
				a.keyStreamDelete(t, t.streamDelID, false)
			})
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
		a.tempChanged()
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
		if t.groupsLoading {
			ui.Spinner()
		}
		if t.groupsLoaded {
			ui.Text(strconv.Itoa(len(t.groups))).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
		}
		iconButtonPlain(iconRefresh, locales.KeyStreamGroupsRefresh(), style.Palette.TextMuted).OnClick(func() {
			a.keyStreamReloadGroups(t)
		})
	})
	if t.groupsErr != "" {
		ui.Text(t.groupsErr).Style(style.TextColor(style.Palette.Danger), style.FontSize(11.5), style.SingleLine(true)).Tooltip(t.groupsErr)
	} else if t.groupsLoaded && len(t.groups) == 0 {
		ui.Text(locales.KeyStreamGroupsEmpty()).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
	}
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
