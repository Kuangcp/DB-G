package ui

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
)

type triggerTreeSession struct {
	treeFakeSession
	ddlCalls int
}

func (f *triggerTreeSession) Caps() engine.Capabilities {
	return engine.CapObjects | engine.CapObjectDDL
}

func (f *triggerTreeSession) ObjectDDLIn(_ context.Context, _ string, obj engine.DBObject) (string, error) {
	f.ddlCalls++
	return "CREATE TRIGGER " + obj.Name + " ...", nil
}

func TestObjectTreeListsTriggersAndOpensDDL(t *testing.T) {
	a := newSidebarRoot(t)
	p := app.ConnProfile{Name: "lib", Kind: "sqlite", Path: seedConnFile(t)}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	stored := a.store.List()[0]
	fake := &triggerTreeSession{treeFakeSession: treeFakeSession{objs: []engine.DBObject{
		{Kind: engine.ObjectTable, Name: "users"},
		{Kind: engine.ObjectTrigger, Name: "users_audit", Owner: "users"},
	}}}
	a.testSetSession(stored.ID, fake)
	a.tree.Expand[stored.ID] = true
	a.groupOpenPtr(stored.ID+"|"+kindKey(engine.ObjectTrigger), true)
	tt := newRootTester(a, 1400, 800)
	tt.Frame()

	if !tt.HasText("触发器 (1)") {
		t.Fatalf("trigger group missing: %q", tt.Texts())
	}
	if !tt.HasText("users_audit") {
		t.Fatalf("trigger leaf missing: %q", tt.Texts())
	}
	// 触发器叶子带上所属表，避免 PG 同名触发器分不清。
	if !tt.HasText("users") {
		t.Fatalf("trigger owner missing: %q", tt.Texts())
	}

	rect, ok := tt.Find("users_audit")
	if !ok {
		t.Fatalf("trigger row not found: %q", tt.Texts())
	}
	tt.ClickAtWith(ui.Ctrl, rect.X+2, rect.Y+rect.H/2)
	tt.Frame()
	if !a.modal.DDLOpen.Get() || fake.ddlCalls != 1 {
		t.Fatalf("Ctrl+click must open trigger DDL: open=%v calls=%d", a.modal.DDLOpen.Get(), fake.ddlCalls)
	}
}
