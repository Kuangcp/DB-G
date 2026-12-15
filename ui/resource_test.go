package ui

import (
	"context"
	"testing"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

type uiResourceSession struct {
	opened bool
}

func (s *uiResourceSession) Open(context.Context) error { s.opened = true; return nil }
func (s *uiResourceSession) Close() error               { return nil }
func (s *uiResourceSession) Caps() engine.Capabilities {
	return engine.CapResources | engine.CapRecords | engine.CapHealth
}
func (s *uiResourceSession) RunStatement(context.Context, string) (*engine.QueryResult, error) {
	return &engine.QueryResult{IsQuery: true}, nil
}
func (s *uiResourceSession) ServerInfo(context.Context) (engine.ServerInfo, error) {
	return engine.ServerInfo{Version: "1.0"}, nil
}
func (s *uiResourceSession) ResourceRoots(context.Context) ([]engine.Resource, error) {
	return []engine.Resource{{ID: "idx", Kind: "index", Name: "idx-one", HasChildren: false}}, nil
}
func (s *uiResourceSession) ResourceChildren(context.Context, engine.ResourceID, string, string, int) (*engine.ResourcePage, error) {
	return &engine.ResourcePage{Done: true}, nil
}
func (s *uiResourceSession) ResourceDetail(context.Context, engine.ResourceID) (*engine.ResourceDetail, error) {
	return &engine.ResourceDetail{Properties: []engine.Property{{Key: "health", Label: "Health", Value: "green"}}}, nil
}
func (s *uiResourceSession) RecordPage(context.Context, engine.ResourceID, string, int) (*engine.RecordPage, error) {
	return &engine.RecordPage{
		Columns: []string{"id", "name"}, IDs: []string{"r1"}, Done: true, Total: 1,
		Rows: [][]any{{"r1", "hello"}},
	}, nil
}
func (s *uiResourceSession) RecordDetail(context.Context, engine.ResourceID, string) (*engine.RecordDetail, error) {
	return &engine.RecordDetail{Body: []byte(`{"id":"r1"}`)}, nil
}
func (s *uiResourceSession) Health(context.Context) (engine.Health, error) {
	return engine.Health{Status: engine.HealthOK, Version: "1.0"}, nil
}

func registerUIResourceKind(t *testing.T) string {
	t.Helper()
	kind := "test-resource-ui"
	err := engine.RegisterExternal(kind, engine.DriverMeta{
		Label: "Resource UI", Console: engine.SyntaxNone,
		Caps: engine.CapResources | engine.CapRecords | engine.CapHealth,
		Fields: []engine.ConnField{
			{Key: "endpoint", Label: "Endpoint", Type: engine.FieldText, Required: true},
			{Key: "auth", Label: "Auth", Type: engine.FieldSelect, Default: "none", Options: []engine.ConnFieldOption{{Value: "none", Label: "None"}, {Value: "token", Label: "Token"}}},
			{Key: "token", Label: "Token", Type: engine.FieldSecret, VisibleWhen: &engine.ConnFieldCondition{Key: "auth", Equals: "token"}},
			{Key: "insecure", Label: "Insecure", Type: engine.FieldBool},
		},
	}, func(engine.Profile) (engine.Session, error) {
		return &uiResourceSession{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.RemoveExternal(kind) })
	return kind
}

func TestResourceTabBrowse(t *testing.T) {
	a := newSidebarRoot(t)
	kind := registerUIResourceKind(t)
	p := app.ConnProfile{Name: "资源库", Kind: kind, Options: map[string]string{"endpoint": "http://x"}}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	p = a.store.List()[0]
	a.expandConnAndTree(p)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("idx-one") {
		t.Fatalf("resource tree missing: %v", tt.Texts())
	}
	if !tt.HasText("Resource UI") && !tt.HasText("资源库") {
		t.Fatalf("resource tab title missing: %v", tt.Texts())
	}
	if err := tt.Click("idx-one"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("hello") {
		t.Fatalf("record page missing: %v", tt.Texts())
	}
	if !tt.HasText("green") {
		t.Fatalf("resource detail missing: %v", tt.Texts())
	}
	if a.tabs.ActiveTemp != resourceTabID(p.ID) {
		t.Fatalf("resource tab not active: %q", a.tabs.ActiveTemp)
	}
}

func TestConnFormPluginFields(t *testing.T) {
	a := newSidebarRoot(t)
	kind := registerUIResourceKind(t)
	a.openNewConnForm("")
	a.switchConnKind(kind)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if !tt.HasText("Endpoint") {
		t.Fatalf("plugin field label missing: %v", tt.Texts())
	}
	a.connForm.Fields["endpoint"].Set("http://example")
	a.connForm.Fields["auth"].Set("token")
	a.bumpConnForm()
	tt.Frame()
	if !tt.HasText("Token") {
		t.Fatalf("visibleWhen secret field missing: %v", tt.Texts())
	}
	a.connForm.Fields["token"].Set("top-secret")
	a.connForm.FieldBools["insecure"].Set(true)
	a.connForm.Name.Set("资源库")
	p, err := a.connFormProfile()
	if err != nil {
		t.Fatal(err)
	}
	if p.Options["endpoint"] != "http://example" || p.Options["auth"] != "token" || p.Options["insecure"] != "true" {
		t.Fatalf("options = %+v", p.Options)
	}
	if p.Secrets["token"] != "top-secret" {
		t.Fatalf("secrets = %+v", p.Secrets)
	}
	if !tt.HasText(locales.CommonSave()) {
		t.Fatalf("form save button missing")
	}
}
