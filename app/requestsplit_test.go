package app

import "testing"

func requestText(t *testing.T, text string, s SQLStatement) string {
	t.Helper()
	if s.Start < 0 || s.End > len(text) || s.Start > s.End {
		t.Fatalf("bad range %+v for %q", s, text)
	}
	return text[s.Start:s.End]
}

func TestSplitRequestsByBlankLine(t *testing.T) {
	text := "  GET /_cluster/health  \n\nPOST /logs/_search\n{\n  \"query\": {\"match_all\": {}}\n}\n\n\nGET /_cat/indices?format=json\r\n"
	got := SplitRequests(text)
	want := []string{
		"GET /_cluster/health",
		"POST /logs/_search\n{\n  \"query\": {\"match_all\": {}}\n}",
		"GET /_cat/indices?format=json",
	}
	if len(got) != len(want) {
		t.Fatalf("got %d requests: %+v", len(got), got)
	}
	for i := range want {
		if s := requestText(t, text, got[i]); s != want[i] {
			t.Fatalf("request %d = %q, want %q", i, s, want[i])
		}
	}
}

func TestSplitRequestsWhitespaceOnly(t *testing.T) {
	for _, text := range []string{"", "   \n\n\t\n"} {
		if got := SplitRequests(text); len(got) != 0 {
			t.Fatalf("%q → %+v", text, got)
		}
	}
}

func TestRequestAtCursor(t *testing.T) {
	text := "GET /a\n\nPOST /b\n{\n  \"x\": 1\n}\n\nGET /c"
	firstEnd := len("GET /a")
	secondStart := len("GET /a\n\n")
	secondEnd := secondStart + len("POST /b\n{\n  \"x\": 1\n}")
	thirdStart := secondEnd + 2
	cases := []struct {
		name   string
		offset int
		want   string
	}{
		{"first", 2, "GET /a"},
		{"first end", firstEnd, "GET /a"},
		{"blank line picks previous", firstEnd + 1, "GET /a"},
		{"second start", secondStart, "POST /b\n{\n  \"x\": 1\n}"},
		{"second body", secondStart + len("POST /b\n{"), "POST /b\n{\n  \"x\": 1\n}"},
		{"second end", secondEnd, "POST /b\n{\n  \"x\": 1\n}"},
		{"blank line after second picks previous", secondEnd + 1, "POST /b\n{\n  \"x\": 1\n}"},
		{"third start", thirdStart, "GET /c"},
		{"end of text", len(text), "GET /c"},
	}
	for _, tc := range cases {
		got, ok := RequestAt(text, tc.offset)
		if !ok || requestText(t, text, got) != tc.want {
			t.Fatalf("%s (offset %d): %+v ok=%v", tc.name, tc.offset, got, ok)
		}
	}
	if _, ok := RequestAt("  \n\n", 0); ok {
		t.Fatal("blank text must have no request")
	}
	// 光标在最前面的空行时取后一条。
	lead := "\n\nGET /a\n\nGET /b"
	if got, ok := RequestAt(lead, 0); !ok || requestText(t, lead, got) != "GET /a" {
		t.Fatalf("leading blank: %+v ok=%v", got, ok)
	}
}
