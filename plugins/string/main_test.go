package main

import (
	"context"
	"strings"
	"testing"

	"db-g/plugin/protocol"
	"db-g/toolui"
)

func TestConvert(t *testing.T) {
	cases := []struct {
		name string
		in   string
		o    options
		want string
	}{
		{"empty", "", options{}, ""},
		{"blank lines", "a\n\n \n", options{}, "a\n "},
		{"dedupe", "a\nb\na\n", options{dedupe: true}, "a\nb"},
		{"sort", "b\na\nc", options{sort: true}, "a\nb\nc"},
		{"single quote", "a\nb", options{quote: "single"}, "'a'\n'b'"},
		{"double quote", "a\nb", options{quote: "double"}, `"a"` + "\n" + `"b"`},
		{"join", "a\nb", options{join: true}, "in (a,b)"},
		{"join blank", "\n\n", options{join: true}, ""},
		{"all", "b\na\nb\n\n", options{dedupe: true, sort: true, quote: "single", join: true}, "in ('a','b')"},
		{"crlf", "a\r\nb\r\n", options{}, "a\nb"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := convert(tc.in, tc.o); got != tc.want {
				t.Fatalf("convert(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestDiffText(t *testing.T) {
	for _, tc := range [][2]string{{"", "abc"}, {"abc", ""}, {"", ""}, {"  \n", "abc"}} {
		if segs := diffText(tc[0], tc[1], true); len(segs) != 0 {
			t.Fatalf("one-sided diff %q vs %q = %#v", tc[0], tc[1], segs)
		}
	}
	segs := diffText("abc", "abc", true)
	if len(segs) != 1 || segs[0].Op != toolui.DiffEqual || segs[0].Text != "abc" {
		t.Fatalf("identical = %#v", segs)
	}
	segs = diffText("abc", "ac", false)
	if len(segs) < 2 {
		t.Fatalf("delete segments = %#v", segs)
	}
	var seen toolui.DiffSegment
	for _, s := range segs {
		if s.Op == toolui.DiffDelete {
			seen = s
		}
	}
	if seen.Text != "b" {
		t.Fatalf("deleted text = %q, all = %#v", seen.Text, segs)
	}

	long := strings.Repeat("a", collapseAfter+collapseKeep)
	segs = diffText(long, long+"!", true)
	if len(segs) != 4 {
		t.Fatalf("collapsed = %#v", segs)
	}
	if segs[1].Op != toolui.DiffSkip || segs[1].Text != "100" {
		t.Fatalf("skip marker = %#v", segs[1])
	}
	if segs[2].Op != toolui.DiffEqual || len([]rune(segs[2].Text)) != collapseKeep {
		t.Fatalf("tail = %#v", segs[2])
	}
	if segs[3].Op != toolui.DiffInsert || segs[3].Text != "!" {
		t.Fatalf("insert = %#v", segs[3])
	}

	segs = diffText(long, long+"!", false)
	if segs[0].Op != toolui.DiffEqual || len([]rune(segs[0].Text)) != len(long) {
		t.Fatalf("uncollapsed = %#v", segs[0])
	}
}

func TestRunToolDiff(t *testing.T) {
	out, err := runTool(context.Background(), protocol.ToolRunParams{
		ToolID: "string", ActionID: "diff",
		Values: map[string]any{"before": "a\nb", "after": "a\nc", "collapse": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	segs, ok := out.Values["diff_out"].([]toolui.DiffSegment)
	if !ok || len(segs) == 0 {
		t.Fatalf("diff_out = %#v", out.Values["diff_out"])
	}
	empty, err := runTool(context.Background(), protocol.ToolRunParams{
		ToolID: "string", ActionID: "diff",
		Values: map[string]any{"before": "", "after": "only one side"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if segs, ok := empty.Values["diff_out"].([]toolui.DiffSegment); !ok || len(segs) != 0 {
		t.Fatalf("one-sided diff_out = %#v", empty.Values["diff_out"])
	}
	var deleted, inserted bool
	for _, s := range segs {
		deleted = deleted || (s.Op == toolui.DiffDelete && s.Text == "b")
		inserted = inserted || (s.Op == toolui.DiffInsert && s.Text == "c")
	}
	if !deleted || !inserted {
		t.Fatalf("segments = %#v", segs)
	}
	big := strings.Repeat("a", maxDiffBytes+1)
	if _, err := runTool(context.Background(), protocol.ToolRunParams{
		ToolID: "string", ActionID: "diff",
		Values: map[string]any{"before": big},
	}); err == nil {
		t.Fatal("oversized diff input must fail")
	}
}

func TestEscapeNewlines(t *testing.T) {
	if got := unescapeNewlines(`a\nb\nc`); got != "a\nb\nc" {
		t.Fatalf("unescape = %q", got)
	}
	if got := escapeNewlines("a\nb\nc"); got != `a\nb\nc` {
		t.Fatalf("escape = %q", got)
	}
	if got := escapeNewlines("a\n"); got != `a\n` {
		t.Fatalf("trailing newline = %q", got)
	}
	if got := unescapeNewlines("plain"); got != "plain" {
		t.Fatalf("plain = %q", got)
	}
}

func TestJSONQuote(t *testing.T) {
	unquote := []struct{ in, want string }{
		{`"{\"name\":12}"`, `{"name":12}`},
		{`"a\nb"`, "a\nb"},
		{`"\u4f60\u597d"`, "你好"},
		{"", ""},
		{"  ", ""},
	}
	for _, tc := range unquote {
		got, err := unquoteJSON(tc.in)
		if err != nil {
			t.Fatalf("unquote(%q): %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("unquote(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	quote := []struct{ in, want string }{
		{`{"name":12}`, `"{\"name\":12}"`},
		{"a\nb", `"a\nb"`},
		{"<b>&", `"<b>&"`},
		{"", `""`},
	}
	for _, tc := range quote {
		got, err := quoteJSON(tc.in)
		if err != nil {
			t.Fatalf("quote(%q): %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("quote(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	for _, bad := range []string{`{"name":12}`, `not json`, `"unterminated`} {
		if _, err := unquoteJSON(bad); err == nil {
			t.Fatalf("unquote(%q) must fail", bad)
		}
	}
}

func TestRunToolEscape(t *testing.T) {
	cases := []struct {
		action, in, want string
	}{
		{"unescape_lines", `a\nb`, "a\nb"},
		{"escape_lines", "a\nb", `a\nb`},
		{"unquote_json", `"{\"name\":12}"`, `{"name":12}`},
		{"quote_json", `{"name":12}`, `"{\"name\":12}"`},
	}
	for _, tc := range cases {
		out, err := runTool(context.Background(), protocol.ToolRunParams{
			ToolID: "string", ActionID: tc.action,
			Values: map[string]any{"esc_input": tc.in},
		})
		if err != nil {
			t.Fatalf("%s: %v", tc.action, err)
		}
		if got, _ := out.Values["esc_output"].(string); got != tc.want {
			t.Fatalf("%s(%q) = %q, want %q", tc.action, tc.in, got, tc.want)
		}
	}
	if _, err := runTool(context.Background(), protocol.ToolRunParams{
		ToolID: "string", ActionID: "unquote_json",
		Values: map[string]any{"esc_input": `{"name":12}`},
	}); err == nil {
		t.Fatal("unquote_json must reject a non-string literal")
	}
}

func TestRunToolJSON(t *testing.T) {
	out, err := runTool(context.Background(), protocol.ToolRunParams{
		ToolID: "string", ActionID: "json",
		Values: map[string]any{"json_input": `{"name":12}`},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := out.Values["json_tree"].(string); got != `{"name":12}` {
		t.Fatalf("json_tree = %q", got)
	}
}

func TestRunTool(t *testing.T) {
	out, err := runTool(context.Background(), protocol.ToolRunParams{
		ToolID: "string", ActionID: "convert",
		Values: map[string]any{
			"input":  "b\na\nb\n",
			"dedupe": true,
			"sort":   true,
			"quote":  "single",
			"join":   true,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Values["output"] != "in ('a','b')" {
		t.Fatalf("output = %#v", out.Values["output"])
	}
	if _, err := runTool(context.Background(), protocol.ToolRunParams{ActionID: "nope"}); err == nil {
		t.Fatal("unknown action must fail")
	}
}
