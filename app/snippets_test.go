package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeSnippet(t *testing.T) {
	sn, err := NormalizeSnippet("  ccount  ", "select count(*) from ")
	if err != nil {
		t.Fatal(err)
	}
	if sn.Key != "ccount" || sn.Body != "select count(*) from " {
		t.Fatalf("normalized = %+v", sn)
	}
	for _, key := range []string{"", "   ", "1abc", "a-b", "a b", "a.b", strings.Repeat("a", MaxSnippetKeyLength+1)} {
		if _, err := NormalizeSnippet(key, "x"); !errors.Is(err, ErrSnippetKeyInvalid) && !errors.Is(err, ErrSnippetKeyEmpty) {
			t.Fatalf("key %q: err = %v", key, err)
		}
	}
	if _, err := NormalizeSnippet(strings.Repeat("a", MaxSnippetKeyLength), "x"); err != nil {
		t.Fatalf("max length key rejected: %v", err)
	}
	if _, err := NormalizeSnippet("k", "  \n\t "); !errors.Is(err, ErrSnippetBodyEmpty) {
		t.Fatalf("empty body err = %v", err)
	}
	if _, err := NormalizeSnippet("k", strings.Repeat("a", MaxSnippetBodyBytes)); err != nil {
		t.Fatalf("max body rejected: %v", err)
	}
	if _, err := NormalizeSnippet("k", strings.Repeat("a", MaxSnippetBodyBytes+1)); !errors.Is(err, ErrSnippetBodyTooLarge) {
		t.Fatalf("oversized body err = %v", err)
	}
}

func TestValidateSnippetDuplicateAndLimit(t *testing.T) {
	items := []Snippet{{Key: "One", Body: "1"}, {Key: "two", Body: "2"}}
	if _, err := ValidateSnippet(items, "one", "x", -1); !errors.Is(err, ErrSnippetKeyDuplicate) {
		t.Fatalf("case-insensitive duplicate err = %v", err)
	}
	if sn, err := ValidateSnippet(items, "one", "x", 0); err != nil || sn.Key != "one" {
		t.Fatalf("editing own key: %+v, %v", sn, err)
	}
	full := make([]Snippet, MaxSnippetCount)
	for i := range full {
		full[i] = Snippet{Key: "k" + strings.Repeat("x", i), Body: "v"}
	}
	if _, err := ValidateSnippet(full, "new", "v", -1); !errors.Is(err, ErrSnippetsFull) {
		t.Fatalf("limit err = %v", err)
	}
}

func TestNormalizeSnippetsDropsInvalidAndDuplicates(t *testing.T) {
	in := []Snippet{
		{Key: "good", Body: "a"},
		{Key: "bad-key", Body: "b"},
		{Key: "", Body: "c"},
		{Key: "GOOD", Body: "d"},
		{Key: "other", Body: " "},
		{Key: "second", Body: "e"},
	}
	got := NormalizeSnippets(in)
	if len(got) != 2 || got[0].Key != "good" || got[1].Key != "second" {
		t.Fatalf("normalized = %+v", got)
	}
	if got := NormalizeSnippets([]Snippet{{Key: "k", Body: "v"}}); len(got) != 1 || got[0].Body != "v" {
		t.Fatalf("valid entry changed: %+v", got)
	}
}

func TestSnippetsLoadSaveRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "snippets.json")
	if prefs, warn := LoadSnippets(path); warn != "" || len(prefs.Items) != 0 {
		t.Fatalf("missing file: %+v, %q", prefs, warn)
	}
	want := SnippetPrefs{Items: []Snippet{
		{Key: "ccount", Body: "select count(*) from "},
		{Key: "sel", Body: "select * from "},
	}}
	if err := SaveSnippets(path, want); err != nil {
		t.Fatal(err)
	}
	got, warn := LoadSnippets(path)
	if warn != "" {
		t.Fatalf("load warn: %q", warn)
	}
	if len(got.Items) != 2 || got.Items[0] != want.Items[0] || got.Items[1] != want.Items[1] {
		t.Fatalf("round trip = %+v", got)
	}
}

func TestSnippetsCorruptFileFallsBackEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "snippets.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	prefs, warn := LoadSnippets(path)
	if warn == "" || len(prefs.Items) != 0 {
		t.Fatalf("corrupt file: %+v, %q", prefs, warn)
	}
}

func TestSnippetsPathFromStore(t *testing.T) {
	dir := t.TempDir()
	paths := ConfigPathsForStore(filepath.Join(dir, "connections.json"))
	if got, want := paths.Snippets(), filepath.Join(dir, "snippets.json"); got != want {
		t.Fatalf("snippets path = %q, want %q", got, want)
	}
}
