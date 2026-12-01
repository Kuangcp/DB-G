package app

import "testing"

func commandText(t *testing.T, text string, s SQLStatement) string {
	t.Helper()
	if s.Start < 0 || s.End > len(text) || s.Start > s.End {
		t.Fatalf("bad range %+v for %q", s, text)
	}
	return text[s.Start:s.End]
}

func TestSplitCommandsByLine(t *testing.T) {
	text := "SET a 1\nGET a\n\n# comment\nHGETALL h\r\n"
	got := SplitCommands(text)
	want := []string{"SET a 1", "GET a", "HGETALL h"}
	if len(got) != len(want) {
		t.Fatalf("got %d commands: %+v", len(got), got)
	}
	for i := range want {
		if got := commandText(t, text, got[i]); got != want[i] {
			t.Fatalf("command %d = %q, want %q", i, got, want[i])
		}
	}
}

func TestSplitCommandsSemicolonIsArgument(t *testing.T) {
	text := "SET key \"a;b\"\nGET key"
	got := SplitCommands(text)
	if len(got) != 2 {
		t.Fatalf("got %d commands: %+v", len(got), got)
	}
	if c := commandText(t, text, got[0]); c != `SET key "a;b"` {
		t.Fatalf("first = %q", c)
	}
}

func TestSplitCommandsContinuation(t *testing.T) {
	text := "SET key \\\n  \"hello world\"\nGET key"
	got := SplitCommands(text)
	if len(got) != 2 {
		t.Fatalf("got %d commands: %+v", len(got), got)
	}
	if c := commandText(t, text, got[0]); c != "SET key \\\n  \"hello world\"" {
		t.Fatalf("continued = %q", c)
	}
}

func TestSplitCommandsEvenBackslashesDoNotContinue(t *testing.T) {
	text := "SET key a\\\\\nGET key"
	got := SplitCommands(text)
	if len(got) != 2 {
		t.Fatalf("got %d commands: %+v", len(got), got)
	}
}

func TestSplitCommandsTrimsWhitespace(t *testing.T) {
	text := "   SET a 1   \n\tGET a\t"
	got := SplitCommands(text)
	if len(got) != 2 {
		t.Fatalf("got %d commands: %+v", len(got), got)
	}
	if c := commandText(t, text, got[0]); c != "SET a 1" {
		t.Fatalf("first = %q", c)
	}
	if c := commandText(t, text, got[1]); c != "GET a" {
		t.Fatalf("second = %q", c)
	}
}

func TestSplitCommandsCommentOnly(t *testing.T) {
	for _, text := range []string{"", "\n\n", "# just a comment\n", "  # x\n\t\n"} {
		if got := SplitCommands(text); len(got) != 0 {
			t.Fatalf("%q → %+v", text, got)
		}
	}
}

func TestCommandAtCursor(t *testing.T) {
	text := "SET a 1\nGET a\n\nDEL a"
	if s, ok := CommandAt(text, 2); !ok || commandText(t, text, s) != "SET a 1" {
		t.Fatalf("inside first: %+v ok=%v", s, ok)
	}
	// 空行取前一条。
	if s, ok := CommandAt(text, 9); !ok || commandText(t, text, s) != "GET a" {
		t.Fatalf("blank line: %+v ok=%v", s, ok)
	}
	// 末尾取最后一条。
	if s, ok := CommandAt(text, len(text)); !ok || commandText(t, text, s) != "DEL a" {
		t.Fatalf("at end: %+v ok=%v", s, ok)
	}
	if _, ok := CommandAt("", 0); ok {
		t.Fatal("empty text should have no command")
	}
}
