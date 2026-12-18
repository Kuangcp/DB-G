package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

type uiResourceSession struct {
	opened        bool
	detailProps   []engine.Property
	roots         []engine.Resource
	recordPages   map[engine.ResourceID]*engine.RecordPage
	recordDetails map[engine.ResourceID]*engine.RecordDetail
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
	if len(s.roots) > 0 {
		return s.roots, nil
	}
	return []engine.Resource{{ID: "idx", Kind: "index", Name: "idx-one", HasChildren: false}}, nil
}
func (s *uiResourceSession) ResourceChildren(context.Context, engine.ResourceID, string, string, int) (*engine.ResourcePage, error) {
	return &engine.ResourcePage{Done: true}, nil
}
func (s *uiResourceSession) ResourceDetail(context.Context, engine.ResourceID) (*engine.ResourceDetail, error) {
	if len(s.detailProps) > 0 {
		return &engine.ResourceDetail{Properties: s.detailProps}, nil
	}
	return &engine.ResourceDetail{Properties: []engine.Property{{Key: "health", Label: "Health", Value: "green"}}}, nil
}
func (s *uiResourceSession) RecordPage(_ context.Context, id engine.ResourceID, _ string, _ int) (*engine.RecordPage, error) {
	if page := s.recordPages[id]; page != nil {
		return page, nil
	}
	return &engine.RecordPage{
		Columns: []string{"id", "name"}, IDs: []string{"r1"}, Done: true, Total: 1,
		Rows: [][]any{{"r1", "hello"}},
	}, nil
}
func (s *uiResourceSession) RecordDetail(_ context.Context, id engine.ResourceID, _ string) (*engine.RecordDetail, error) {
	if detail := s.recordDetails[id]; detail != nil {
		return detail, nil
	}
	return &engine.RecordDetail{
		Columns: []string{"_index", "_id", "_source"},
		Row:     []any{"idx-one", "doc1", `{"id":"r1"}`},
		Body:    []byte(`{"id":"r1"}`),
	}, nil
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

func TestActivateConsoleLeavesResourceTab(t *testing.T) {
	a := newConsoleRoot(t)
	kind := registerUIResourceKind(t)
	p := app.ConnProfile{Name: "资源库", Kind: kind, Options: map[string]string{"endpoint": "http://x"}}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	p = a.store.List()[0]
	a.testSetSession(p.ID, &uiResourceSession{})
	rec, err := a.consoleMgr().Create(p.ID, "控制台")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate console failed")
	}
	a.openResourceTab(p)
	if !a.tempActive() || a.activeResourceTab() == nil {
		t.Fatalf("resource tab should be active: active=%q", a.tabs.ActiveTemp)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("switch back to console failed")
	}
	if a.tempActive() || a.activeResourceTab() != nil {
		t.Fatalf("resource tab still active after console switch: active=%q", a.tabs.ActiveTemp)
	}
	if a.tabs.ActiveConsole != rec.ID {
		t.Fatalf("console not active: got=%q want=%q", a.tabs.ActiveConsole, rec.ID)
	}
}

func TestResourceInfoPaneStaysFixedWithManyProperties(t *testing.T) {
	a := newSidebarRoot(t)
	kind := registerUIResourceKind(t)
	p := app.ConnProfile{Name: "资源库", Kind: kind, Options: map[string]string{"endpoint": "http://x"}}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	p = a.store.List()[0]
	props := make([]engine.Property, 40)
	for i := range props {
		props[i] = engine.Property{Key: fmt.Sprintf("k%d", i), Label: fmt.Sprintf("Label %d", i), Value: fmt.Sprintf("value %d", i)}
	}
	a.testSetSession(p.ID, &uiResourceSession{detailProps: props})
	a.openResourceTab(p)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("idx-one"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	row, ok := tt.Find("hello")
	if !ok {
		t.Fatalf("record table should remain visible with many info properties: %v", tt.Texts())
	}
	if row.Y > 420 {
		t.Fatalf("info pane pushed record table too far down: %.1f", row.Y)
	}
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
	row, ok := tt.Find("hello")
	if !ok {
		t.Fatalf("record cell missing: %v", tt.Texts())
	}
	tt.ClickAtWith(0, row.X+4, row.Y+4)
	tt.ClickAtWith(0, row.X+4, row.Y+4)
	tt.Frame()
	tt.Frame()
	if !a.cellView.Open || !a.cellView.JSONOK {
		t.Fatalf("double-click record should open JSON modal: open=%v json=%v err=%v",
			a.cellView.Open, a.cellView.JSONOK, tt.Texts())
	}
	if !strings.Contains(a.cellView.Text, `"id": "r1"`) || !strings.Contains(a.cellView.Text, `"_source"`) {
		t.Fatalf("record modal text = %q", a.cellView.Text)
	}
}

func TestResourceInnerTabsKeepMultipleIndices(t *testing.T) {
	a := newSidebarRoot(t)
	kind := registerUIResourceKind(t)
	p := app.ConnProfile{Name: "资源库", Kind: kind, Options: map[string]string{"endpoint": "http://x"}}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	p = a.store.List()[0]
	sess := &uiResourceSession{
		roots: []engine.Resource{
			{ID: "index:a", Kind: "index", Name: "idx-a"},
			{ID: "index:b", Kind: "index", Name: "idx-b"},
		},
		recordPages: map[engine.ResourceID]*engine.RecordPage{
			"index:a": {
				Columns: []string{"_index", "_id", "_source"}, IDs: []string{"id-a"}, Done: true, Total: 1,
				Rows: [][]any{{"idx-a", "id-a", `{"which":"a"}`}},
			},
			"index:b": {
				Columns: []string{"_index", "_id", "_source"}, IDs: []string{"id-b"}, Done: true, Total: 1,
				Rows: [][]any{{"idx-b", "id-b", `{"which":"b"}`}},
			},
		},
	}
	a.testSetSession(p.ID, sess)
	a.openResourceTab(p)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("idx-a"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	tab := a.activeResourceTab()
	if tab == nil || len(tab.viewOrder) != 1 || tab.activeView != "index:a" {
		t.Fatalf("first view not opened: tab=%+v", tab)
	}
	if !tt.HasText(`{"which":"a"}`) {
		t.Fatalf("first record missing: %v", tt.Texts())
	}
	if err := tt.Click("idx-b"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if len(tab.viewOrder) != 2 || tab.activeView != "index:b" {
		t.Fatalf("second view not active: order=%v active=%q", tab.viewOrder, tab.activeView)
	}
	if !tt.HasText(`{"which":"b"}`) || tt.HasText(`{"which":"a"}`) {
		t.Fatalf("second record should replace first: %v", tt.Texts())
	}
	// 点击右侧页内标签回到第一个索引，数据仍在。
	var tabBtn ui.Rect
	found := false
	for _, n := range tt.AccessAll() {
		if n.Role != ui.RoleButton || n.Name != "idx-a" {
			continue
		}
		if !found || n.Bounds.X > tabBtn.X {
			tabBtn, found = n.Bounds, true
		}
	}
	if !found {
		t.Fatalf("inner tab button for idx-a missing: %v", tt.AccessAll())
	}
	tt.ClickAt(tabBtn.X+3, tabBtn.Y+3)
	tt.Frame()
	if tab.activeView != "index:a" || !tt.HasText(`{"which":"a"}`) {
		t.Fatalf("switch back to first view failed: active=%q texts=%v", tab.activeView, tt.Texts())
	}
	// 关闭第二个标签，不影响当前第一个标签。
	if err := tt.Click(locales.ResourceTabClose("idx-b")); err != nil {
		t.Fatalf("close inner tab: %v", err)
	}
	tt.Frame()
	if len(tab.viewOrder) != 1 || tab.viewOrder[0] != "index:a" || tab.activeView != "index:a" {
		t.Fatalf("after close b: order=%v active=%q", tab.viewOrder, tab.activeView)
	}
	if err := tt.Click(locales.ResourceTabClose("idx-a")); err != nil {
		t.Fatalf("close last inner tab: %v", err)
	}
	tt.Frame()
	if len(tab.viewOrder) != 0 || tab.activeView != "" || !tt.HasText(locales.ResourceSelectHint()) {
		t.Fatalf("after close last: order=%v active=%q texts=%v", tab.viewOrder, tab.activeView, tt.Texts())
	}
}

func TestResourcePaneSplitDragAndPersist(t *testing.T) {
	a := newSidebarRoot(t)
	a.settings.ConsolePrefsPath = filepath.Join(t.TempDir(), "console.json")
	kind := registerUIResourceKind(t)
	p := app.ConnProfile{Name: "资源库", Kind: kind, Options: map[string]string{"endpoint": "http://x"}}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	p = a.store.List()[0]
	a.testSetSession(p.ID, &uiResourceSession{})
	a.openResourceTab(p)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	tt.Frame()
	leftRow, ok := tt.Find("idx-one")
	if !ok {
		t.Fatalf("left tree item missing: %v", tt.Texts())
	}
	hint, ok := tt.Find(locales.ResourceSelectHint())
	if !ok {
		t.Fatalf("right hint missing: %v", tt.Texts())
	}
	midY := leftRow.Y + leftRow.H/2
	var div ui.Rect
	found := false
	for _, n := range tt.AccessAll() {
		if n.Role != ui.RoleSplitter || midY < n.Bounds.Y || midY > n.Bounds.Y+n.Bounds.H {
			continue
		}
		if n.Bounds.X < leftRow.X || n.Bounds.X > hint.X {
			continue
		}
		if !found || absf(n.Bounds.X-(leftRow.X+leftRow.W)) < absf(div.X-(leftRow.X+leftRow.W)) {
			div, found = n.Bounds, true
		}
	}
	if !found {
		t.Fatalf("resource split divider not found: left=%+v hint=%+v", leftRow, hint)
	}
	beforeW := a.settings.ConsolePrefs.ResourcePaneWidth
	divX, divY := div.X+div.W/2, div.Y+div.H/2
	tt.Press(divX, divY)
	tt.Frame()
	for k := 1; k <= 4; k++ {
		tt.Move(divX+float32(10*k), divY)
		tt.Frame()
	}
	tt.Release(divX+40, divY)
	tt.Frame()
	if a.settings.ConsolePrefs.ResourcePaneWidth <= beforeW {
		t.Fatalf("drag right should widen resource pane: %v -> %v", beforeW, a.settings.ConsolePrefs.ResourcePaneWidth)
	}
	leftAfter, _ := tt.Find("idx-one")
	hintAfter, _ := tt.Find(locales.ResourceSelectHint())
	if leftAfter.W <= leftRow.W {
		t.Fatalf("left pane should widen: %v -> %v", leftRow.W, leftAfter.W)
	}
	if hintAfter.X <= hint.X {
		t.Fatalf("right pane should shift right: %v -> %v", hint.X, hintAfter.X)
	}
	tt.Advance(resourcePaneWidthSaveDelay + 100*time.Millisecond)
	prefs, warn := app.LoadConsolePrefs(a.settings.ConsolePrefsPath)
	if warn != "" || prefs.ResourcePaneWidth != a.settings.ConsolePrefs.ResourcePaneWidth {
		t.Fatalf("resource pane width not persisted: prefs=%+v want=%v warn=%q",
			prefs, a.settings.ConsolePrefs.ResourcePaneWidth, warn)
	}
}

type pagedResourceSession struct {
	filters []string
	cursors []string
	limits  []int
}

func (s *pagedResourceSession) Open(context.Context) error { return nil }
func (s *pagedResourceSession) Close() error               { return nil }
func (s *pagedResourceSession) Caps() engine.Capabilities {
	return engine.CapResources | engine.CapHealth
}
func (s *pagedResourceSession) RunStatement(context.Context, string) (*engine.QueryResult, error) {
	return &engine.QueryResult{IsQuery: true}, nil
}
func (s *pagedResourceSession) ResourceRoots(context.Context) ([]engine.Resource, error) {
	return []engine.Resource{{ID: "root", Kind: "group", Name: "Indices", Label: "Indices", HasChildren: true}}, nil
}
func (s *pagedResourceSession) ResourceChildren(_ context.Context, id engine.ResourceID, cursor, filter string, limit int) (*engine.ResourcePage, error) {
	if id != engine.ResourceID("root") {
		return &engine.ResourcePage{Done: true}, nil
	}
	s.filters = append(s.filters, filter)
	s.cursors = append(s.cursors, cursor)
	s.limits = append(s.limits, limit)
	names := make([]string, 0, 60)
	for i := range 60 {
		name := fmt.Sprintf("idx-%03d", i)
		if filter != "" && !containsFold(name, filter) {
			continue
		}
		names = append(names, name)
	}
	start := 0
	if cursor == "c1" {
		start = 50
	}
	end := start + limit
	if end > len(names) {
		end = len(names)
	}
	page := &engine.ResourcePage{}
	for _, name := range names[start:end] {
		page.Resources = append(page.Resources, engine.Resource{
			ID: engine.ResourceID("index:" + name), Parent: engine.ResourceID(id), Kind: "index", Name: name,
			Actions: []engine.ResourceAction{{ID: "info", Label: "查看索引信息"}},
		})
	}
	if end < len(names) {
		page.Cursor = "c1"
		return page, nil
	}
	page.Done = true
	return page, nil
}
func (s *pagedResourceSession) ResourceDetail(context.Context, engine.ResourceID) (*engine.ResourceDetail, error) {
	return &engine.ResourceDetail{}, nil
}
func (s *pagedResourceSession) RunResourceAction(_ context.Context, id engine.ResourceID, action string) (*engine.ResourceActionResult, error) {
	return &engine.ResourceActionResult{
		Title:      "Index info",
		Properties: []engine.Property{{Key: "index", Label: "Index", Value: string(id)}},
		Body:       []byte("index body " + action),
	}, nil
}
func (s *pagedResourceSession) Health(context.Context) (engine.Health, error) {
	return engine.Health{Status: engine.HealthOK, Version: "1.0"}, nil
}

func containsFold(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestResourceTabPagingSearchAndActions(t *testing.T) {
	a := newSidebarRoot(t)
	sess := &pagedResourceSession{}
	kind := "test-resource-paged"
	if err := engine.RegisterExternal(kind, engine.DriverMeta{
		Label: "Paged", Console: engine.SyntaxNone,
		Caps:   engine.CapResources | engine.CapHealth,
		Fields: []engine.ConnField{{Key: "endpoint", Label: "Endpoint", Type: engine.FieldText}},
	}, func(engine.Profile) (engine.Session, error) { return sess, nil }); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.RemoveExternal(kind) })
	p := app.ConnProfile{Name: "es", Kind: kind, Options: map[string]string{"endpoint": "http://x"}}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	p = a.store.List()[0]
	a.testSetSession(p.ID, sess)
	a.openResourceTab(p)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	tt.Frame()
	if len(sess.limits) == 0 || sess.limits[0] != resourceChildPageSize {
		t.Fatalf("children page size = %v, want %d", sess.limits, resourceChildPageSize)
	}
	if !tt.HasText("idx-000") || tt.HasText("idx-055") {
		t.Fatalf("first page should stop at %d: %v", resourceChildPageSize, tt.Texts())
	}
	if !tt.HasText(locales.ResourceLoadMore()) {
		t.Fatalf("load more button missing: %v", tt.Texts())
	}
	tab := a.activeResourceTab()
	if tab == nil {
		t.Fatal("resource tab missing")
	}
	a.loadResourceChildren(tab, "root", "c1")
	tt.Frame()
	if len(sess.cursors) < 2 || sess.cursors[1] != "c1" {
		t.Fatalf("load more cursors = %v", sess.cursors)
	}
	if !tt.HasText("idx-059") {
		t.Fatalf("second page missing: %v", tt.Texts())
	}
	if err := tt.Focus(locales.ResourceSearch()); err != nil {
		t.Fatalf("focus search: %v", err)
	}
	tt.Type("055")
	tt.Frame()
	tt.Frame()
	if got := sess.filters[len(sess.filters)-1]; got != "055" {
		t.Fatalf("server filter = %q, want 055", got)
	}
	if !tt.HasText("idx-055") || tt.HasText("idx-000") {
		t.Fatalf("filtered result wrong: %v", tt.Texts())
	}
	if err := tt.RightClick("idx-055"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("查看索引信息"); err != nil {
		t.Fatalf("action menu: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("index body info") {
		t.Fatalf("action result not shown: %v", tt.Texts())
	}
	if err := tt.Click(locales.ResourceCopyAll()); err != nil {
		t.Fatalf("copy action button: %v", err)
	}
	if got := tt.Clipboard(); !strings.Contains(got, "index body info") || !strings.Contains(got, "Index info") {
		t.Fatalf("copied action text = %q", got)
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

func registerUIResourceConsoleKind(t *testing.T) string {
	t.Helper()
	kind := "test-resource-console-ui"
	err := engine.RegisterExternal(kind, engine.DriverMeta{
		Label: "Resource Console", Console: engine.SyntaxRequests,
		Caps: engine.CapResources | engine.CapRecords | engine.CapHealth,
		Fields: []engine.ConnField{
			{Key: "endpoint", Label: "Endpoint", Type: engine.FieldText, Required: true},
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

func TestResourceConsolePluginSidebar(t *testing.T) {
	a := newSidebarRoot(t)
	kind := registerUIResourceConsoleKind(t)
	p := app.ConnProfile{Name: "ES", Kind: kind, Options: map[string]string{"endpoint": "http://x"}}
	if err := a.store.Add(p); err != nil {
		t.Fatal(err)
	}
	p = a.store.List()[0]
	a.testSetSession(p.ID, &uiResourceSession{})
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()

	// 资源类插件带控制台时，点击数据源展开侧栏而不是强制打开资源标签。
	if err := tt.Click("ES"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !a.tree.connExpanded(p.ID) {
		t.Fatal("resource console datasource must expand")
	}
	if a.activeResourceTab() != nil {
		t.Fatal("expanding must not open the resource tab")
	}
	if !tt.HasText(locales.ConsoleSection()) || !tt.HasText(locales.ResourceSection()) {
		t.Fatalf("expanded children missing: %q", tt.Texts())
	}

	// 控制台分组下的 + 能创建并激活控制台，多个控制台都显示在树下。
	if err := tt.Click(locales.ConsoleNew()); err != nil {
		t.Fatalf("new console button: %v", err)
	}
	tt.Frame()
	tt.Frame()
	recs := a.consoleMgr().ConsolesOf(p.ID)
	if len(recs) != 1 {
		t.Fatalf("console created via sidebar = %+v", recs)
	}
	if a.tabs.ActiveConsole != recs[0].ID {
		t.Fatalf("new console not active: got=%q want=%q", a.tabs.ActiveConsole, recs[0].ID)
	}
	second, err := a.consoleMgr().Create(p.ID, "Second")
	if err != nil {
		t.Fatal(err)
	}
	a.connChanged()
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Second") {
		t.Fatalf("second console missing from sidebar: %q", tt.Texts())
	}
	if err := tt.Click("Second"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if a.tabs.ActiveConsole != second.ID {
		t.Fatalf("clicking second console did not activate it: got=%q want=%q", a.tabs.ActiveConsole, second.ID)
	}

	// 资源浏览入口仍可打开资源标签。
	if err := tt.Click(locales.ResourceSection()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if a.activeResourceTab() == nil {
		t.Fatal("resource section click must open resource tab")
	}
	if !tt.HasText("idx-one") {
		t.Fatalf("resource tab content missing: %q", tt.Texts())
	}
	a.toggleExpandConn(p)
	if a.tree.connExpanded(p.ID) {
		t.Fatal("second toggle must collapse")
	}
}

func TestResourceConsolePluginNewConnOpensConsole(t *testing.T) {
	a := newSidebarRoot(t)
	kind := registerUIResourceConsoleKind(t)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	a.openNewConnForm("")
	a.switchConnKind(kind)
	a.connForm.Name.Set("ES")
	a.connForm.Fields["endpoint"].Set("http://x")
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	conns := a.store.List()
	if len(conns) != 1 {
		t.Fatalf("store = %+v", conns)
	}
	recs := a.consoleMgr().ConsolesOf(conns[0].ID)
	if len(recs) != 1 {
		t.Fatalf("resource console conn must get a default console, got %+v", recs)
	}
	if a.tabs.ActiveConsole != recs[0].ID {
		t.Fatalf("default console not active: got=%q want=%q", a.tabs.ActiveConsole, recs[0].ID)
	}
	if a.activeResourceTab() != nil {
		t.Fatal("new resource console conn must not auto-open the resource tab")
	}
	if err := tt.Click("ES"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.tree.connExpanded(conns[0].ID) {
		t.Fatal("new resource console conn must expand from the sidebar")
	}
}
