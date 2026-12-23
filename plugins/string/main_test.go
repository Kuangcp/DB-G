package main

import (
	"context"
	"testing"

	"db-g/plugin/protocol"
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
