package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/app"
)

func findCompletion(items []myeditor.Completion, label string) (myeditor.Completion, bool) {
	for _, it := range items {
		if it.Label == label {
			return it, true
		}
	}
	return myeditor.Completion{}, false
}

func TestSnippetsAppearWithoutSession(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	rec, err := a.consoleMgr().Create(prof.ID, "片段")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate")
	}
	a.settings.Snippets = app.SnippetPrefs{Items: []app.Snippet{
		{Key: "ccount", Body: "select count(*) from "},
	}}
	a.setActiveText("ccou")
	a.setSelection(len("ccou"), len("ccou"))

	items := a.completionItemsAt(len("ccou"))
	it, ok := findCompletion(items, "ccount")
	if !ok {
		t.Fatalf("snippet missing without a session: %v", len(items))
	}
	if it.Kind != myeditor.CompletionSnippet {
		t.Fatalf("kind = %v, want snippet", it.Kind)
	}
	if it.Insert != "select count(*) from " {
		t.Fatalf("insert = %q", it.Insert)
	}
}

func TestSnippetCompletionInsertsBody(t *testing.T) {
	a := newConsoleRoot(t)
	prof := seedConsoleConn(t, a, "本地")
	if err := a.openConn(prof); err != nil {
		t.Fatal(err)
	}
	rec, err := a.consoleMgr().Create(prof.ID, "片段")
	if err != nil {
		t.Fatal(err)
	}
	if !a.activateConsole(rec.ID) {
		t.Fatal("activate")
	}
	a.settings.Snippets = app.SnippetPrefs{Items: []app.Snippet{
		{Key: "ccount", Body: "select count(*) from "},
	}}
	tt := ui.NewTester(rootView(a), 1400, 800)
	tt.Frame()
	tt.Click("编辑器")
	tt.Frame()
	for _, ch := range "ccou" {
		tt.TypeKey(0, 0, string(ch))
		tt.Frame()
	}
	if !tt.HasText("ccount") {
		t.Fatalf("snippet not in the completion menu: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := a.code.Text(); got != "select count(*) from " {
		t.Fatalf("editor text = %q after accepting the snippet", got)
	}
}

func TestSnippetReplacesSameNamedBuiltin(t *testing.T) {
	a := newConsoleRoot(t)
	a.settings.Snippets = app.SnippetPrefs{Items: []app.Snippet{
		{Key: "count", Body: "count(*) "},
	}}
	items := a.withSnippets([]myeditor.Completion{
		{Label: "count", Kind: myeditor.CompletionKeyword},
		{Label: "COUNT", Kind: myeditor.CompletionKeyword},
		{Label: "other", Kind: myeditor.CompletionKeyword},
	})
	var count int
	for _, it := range items {
		if it.Label == "count" || it.Label == "COUNT" {
			count++
			if it.Kind != myeditor.CompletionSnippet {
				t.Fatalf("snippet must win the name: %+v", it)
			}
		}
	}
	if count != 1 {
		t.Fatalf("same-named candidates = %d, want 1 (%+v)", count, items)
	}
	if _, ok := findCompletion(items, "other"); !ok {
		t.Fatal("unrelated candidate dropped")
	}
}

func TestSnippetItemsSkipInvalidEntries(t *testing.T) {
	a := newConsoleRoot(t)
	a.settings.Snippets = app.SnippetPrefs{Items: []app.Snippet{
		{Key: "", Body: "x"},
		{Key: "ok", Body: "  "},
		{Key: "good", Body: "select 1"},
	}}
	items := a.snippetItems()
	if len(items) != 1 || items[0].Label != "good" {
		t.Fatalf("snippet items = %+v", items)
	}
}
