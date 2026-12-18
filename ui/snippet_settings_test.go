package ui

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/locales"
)

func openSnippetSettings(t *testing.T) (*root, *testRootTester) {
	t.Helper()
	a := newConsoleRoot(t)
	a.settings.SnippetsPath = filepath.Join(t.TempDir(), "snippets.json")
	return a, openSettingsSection(t, a, locales.SettingsSnippets())
}

func TestSnippetSettingsSectionShowsEmptyState(t *testing.T) {
	_, tt := openSnippetSettings(t)
	for _, want := range []string{locales.SnippetsTitle(), locales.SnippetsAdd(), locales.SnippetsEmpty()} {
		if !tt.HasText(want) {
			t.Fatalf("snippet section missing %q: %q", want, tt.Texts())
		}
	}
}

func TestSnippetSettingsAddSaves(t *testing.T) {
	a, tt := openSnippetSettings(t)
	if err := tt.Click(locales.SnippetsAdd()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(locales.SnippetsNewTitle()) {
		t.Fatalf("new snippet modal missing: %q", tt.Texts())
	}
	tt.Type("ccount")
	tt.Key(0, ui.KeyTab)
	tt.Type("select count(*) from ")
	if err := tt.Click(locales.CommonSave()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.settings.SnippetEdit.Open {
		t.Fatalf("modal must close after save: %q", a.settings.SnippetEdit.Err)
	}
	items := a.settings.Snippets.Items
	if len(items) != 1 || items[0].Key != "ccount" || items[0].Body != "select count(*) from " {
		t.Fatalf("saved snippets = %+v", items)
	}
	prefs, warn := app.LoadSnippets(a.settings.SnippetsPath)
	if warn != "" {
		t.Fatal(warn)
	}
	if len(prefs.Items) != 1 || prefs.Items[0] != items[0] {
		t.Fatalf("persisted snippets = %+v", prefs.Items)
	}
	if !tt.HasText("ccount") {
		t.Fatalf("saved snippet not listed: %q", tt.Texts())
	}
}

func TestSnippetSettingsRejectsDuplicate(t *testing.T) {
	a, tt := openSnippetSettings(t)
	a.settings.Snippets = app.SnippetPrefs{Items: []app.Snippet{{Key: "ccount", Body: "select 1"}}}
	a.settingsChanged()
	tt.Frame()
	if err := tt.Click(locales.SnippetsAdd()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Type("CCount")
	tt.Key(0, ui.KeyTab)
	tt.Type("select 2")
	if err := tt.Click(locales.CommonSave()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.settings.SnippetEdit.Open {
		t.Fatal("invalid snippet must keep the modal open")
	}
	if a.settings.SnippetEdit.Err == "" || !tt.HasText(a.settings.SnippetEdit.Err) {
		t.Fatalf("duplicate error not shown: %q", a.settings.SnippetEdit.Err)
	}
	if len(a.settings.Snippets.Items) != 1 || a.settings.Snippets.Items[0].Key != "ccount" {
		t.Fatalf("snippets changed: %+v", a.settings.Snippets.Items)
	}
	if _, warn := app.LoadSnippets(a.settings.SnippetsPath); warn != "" {
		t.Fatalf("invalid save must not create a file: %q", warn)
	}
}

func TestSnippetSettingsEditRow(t *testing.T) {
	a, tt := openSnippetSettings(t)
	a.settings.Snippets = app.SnippetPrefs{Items: []app.Snippet{
		{Key: "ccount", Body: "select count(*) from "},
		{Key: "sel", Body: "select * from "},
	}}
	a.settingsChanged()
	tt.Frame()
	if err := tt.Click("ccount"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.settings.SnippetEdit.Open || a.settings.SnippetEdit.Index != 0 {
		t.Fatalf("row click did not open the editor: %+v", a.settings.SnippetEdit)
	}
	if a.settings.SnippetEdit.Key.Get() != "ccount" || a.settings.SnippetEdit.Body.Get() != "select count(*) from " {
		t.Fatalf("editor not prefilled: %+v", a.settings.SnippetEdit)
	}
	// 输入交互由新增用例覆盖；这里改正文并保存，验证更新落盘。
	a.settings.SnippetEdit.Body.Set("select count(*) ")
	if err := tt.Click(locales.CommonSave()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	items := a.settings.Snippets.Items
	if len(items) != 2 || items[0].Body != "select count(*) " || items[1].Key != "sel" {
		t.Fatalf("edited snippets = %+v", items)
	}
	prefs, warn := app.LoadSnippets(a.settings.SnippetsPath)
	if warn != "" {
		t.Fatal(warn)
	}
	if len(prefs.Items) != 2 || prefs.Items[0].Body != "select count(*) " {
		t.Fatalf("persisted snippets = %+v", prefs.Items)
	}
}

func TestSnippetSettingsDeleteNeedsConfirm(t *testing.T) {
	a, tt := openSnippetSettings(t)
	a.settings.Snippets = app.SnippetPrefs{Items: []app.Snippet{{Key: "ccount", Body: "select 1"}}}
	a.settingsChanged()
	tt.Frame()
	if err := tt.Click("ccount"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(locales.SnippetsDelete()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.settings.SnippetEdit.ConfirmDelete {
		t.Fatal("first delete click must ask for confirmation")
	}
	if len(a.settings.Snippets.Items) != 1 {
		t.Fatal("first delete click must not remove anything")
	}
	if err := tt.Click(locales.SnippetsDeleteConfirm()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.settings.SnippetEdit.Open {
		t.Fatal("modal must close after delete")
	}
	if len(a.settings.Snippets.Items) != 0 {
		t.Fatalf("snippet not deleted: %+v", a.settings.Snippets.Items)
	}
	prefs, warn := app.LoadSnippets(a.settings.SnippetsPath)
	if warn != "" {
		t.Fatal(warn)
	}
	if len(prefs.Items) != 0 {
		t.Fatalf("persisted snippets = %+v", prefs.Items)
	}
}

func TestSnippetRowsAlignPreviewColumn(t *testing.T) {
	a, tt := openSnippetSettings(t)
	a.settings.Snippets = app.SnippetPrefs{Items: []app.Snippet{
		{Key: "sel", Body: "select 1"},
		{Key: "ccount", Body: "select 2"},
	}}
	a.settingsChanged()
	tt.Frame()
	first, ok := tt.Find("select 1")
	if !ok {
		t.Fatalf("short row preview missing: %q", tt.Texts())
	}
	second, ok := tt.Find("select 2")
	if !ok {
		t.Fatalf("long row preview missing: %q", tt.Texts())
	}
	if first.X != second.X {
		t.Fatalf("preview columns not aligned: %v vs %v", first.X, second.X)
	}
}
