package ui

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

type uiExportSession struct{}

func (uiExportSession) Open(context.Context) error { return nil }
func (uiExportSession) Close() error               { return nil }
func (uiExportSession) Caps() engine.Capabilities  { return engine.CapResources }
func (uiExportSession) RunStatement(context.Context, string) (*engine.QueryResult, error) {
	return &engine.QueryResult{IsQuery: true}, nil
}
func (uiExportSession) ExportResource(_ context.Context, _ engine.ResourceID, cursor string, opts engine.ResourceExportOptions) (*engine.ResourceExportPage, error) {
	if cursor == "" {
		return &engine.ResourceExportPage{Data: []byte("{\n  \"format\": \"db-g.etcd.config\""), Next: "n2", Entries: 2}, nil
	}
	return &engine.ResourceExportPage{Data: []byte("\n}\n"), Done: true, Entries: 1}, nil
}

func TestResourceExportMenuDialogAndRun(t *testing.T) {
	a := newSidebarRoot(t)
	kind := "test-resource-export-ui"
	if err := engine.RegisterExternal(kind, engine.DriverMeta{
		Label: "Export UI", Caps: engine.CapResources, ResourceExport: true,
		Fields: []engine.ConnField{{Key: "endpoint", Label: "Endpoint", Type: engine.FieldText, Required: true}},
	}, func(engine.Profile) (engine.Session, error) { return uiExportSession{}, nil }); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.RemoveExternal(kind) })
	if err := a.store.Add(app.ConnProfile{Name: "配置库", Kind: kind, Options: map[string]string{"endpoint": "http://x"}}); err != nil {
		t.Fatal(err)
	}
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if err := tt.RightClick("配置库"); err != nil {
		t.Fatal(err)
	}
	menu := map[string]bool{}
	for _, item := range tt.Menu() {
		menu[item] = true
	}
	if !menu[locales.ConnMenuResourceExport()] {
		t.Fatalf("missing export menu: %v", tt.Menu())
	}
	if err := tt.ChooseMenuItem(locales.ConnMenuResourceExport()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.resourceExport.Open {
		t.Fatal("export modal must open")
	}
	if !tt.HasText(locales.ResourceExportTitle("配置库")) || !tt.HasText(locales.ResourceExportHint()) ||
		!tt.HasText(locales.ResourceExportStart()) {
		t.Fatalf("export modal missing content: %v", tt.Texts())
	}
	out := filepath.Join(t.TempDir(), "config.json")
	a.resourceExport.Path.Set(out)
	tt.Frame()
	if err := tt.Click(locales.ResourceExportStart()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.resourceExport.Busy || a.resourceExport.StatusErr {
		t.Fatalf("export state busy=%v status=%q err=%v", a.resourceExport.Busy, a.resourceExport.Status, a.resourceExport.StatusErr)
	}
	if a.resourceExport.Keys != 3 || a.resourceExport.Status != locales.ResourceExportDone(3, out) {
		t.Fatalf("export state = %+v", a.resourceExport)
	}
	data, err := os.ReadFile(out)
	if err != nil || string(data) != "{\n  \"format\": \"db-g.etcd.config\"\n}\n" {
		t.Fatalf("export file = %q err=%v", data, err)
	}
	if err := tt.Click(locales.CommonCancel()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.resourceExport.Open {
		t.Fatal("cancel must close export modal")
	}
}
