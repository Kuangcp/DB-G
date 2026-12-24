package ui

import (
	"strings"
	"testing"
)

func TestJSONTreeLoad(t *testing.T) {
	var st jsonTreeState
	if err := st.load([]byte(`{"a":{"b":1}}`)); err != nil {
		t.Fatal(err)
	}
	if st.root == nil || len(st.rows) != 2 || st.parseErr != nil {
		t.Fatalf("loaded tree = %+v", st)
	}
	if st.raw != `{"a":{"b":1}}` {
		t.Fatalf("raw = %q", st.raw)
	}
	st.toggle(st.root.children[0])
	if len(st.rows) != 3 {
		t.Fatalf("rows after expand = %d", len(st.rows))
	}
	st.expandAll(false)
	if len(st.rows) != 2 {
		t.Fatalf("rows after collapse all = %d", len(st.rows))
	}
}

func TestJSONTreeParseError(t *testing.T) {
	var st jsonTreeState
	if err := st.load([]byte("{\n  \"a\": }")); err == nil {
		t.Fatal("invalid JSON must fail")
	}
	pe := st.parseErr
	if pe == nil || st.root != nil || len(st.rows) != 0 {
		t.Fatalf("failed load = %+v", st)
	}
	if pe.line != 2 || pe.col != 8 {
		t.Fatalf("position = %d:%d", pe.line, pe.col)
	}
	if pe.lineText != `  "a": }` {
		t.Fatalf("line = %q", pe.lineText)
	}
	if pe.caret != strings.Repeat(" ", 7)+"^" {
		t.Fatalf("caret = %q", pe.caret)
	}
	if !strings.Contains(pe.detail, "invalid character") {
		t.Fatalf("detail = %q", pe.detail)
	}
}

func TestJSONTreeParseErrorUnicodeColumn(t *testing.T) {
	var st jsonTreeState
	if err := st.load([]byte(`{"名":}`)); err == nil {
		t.Fatal("invalid JSON must fail")
	}
	if st.parseErr.line != 1 || st.parseErr.col != 6 {
		t.Fatalf("position = %d:%d, want 1:6", st.parseErr.line, st.parseErr.col)
	}
}
