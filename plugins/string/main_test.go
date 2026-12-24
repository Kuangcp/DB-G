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
