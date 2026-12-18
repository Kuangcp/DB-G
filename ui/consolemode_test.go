package ui

import (
	"strings"
	"testing"

	"db-g/app"
	"db-g/engine"
	myeditor "github.com/egoist/mygo/ui/editor"
)

func TestRedisConsoleSyntaxFromMetadata(t *testing.T) {
	a := newConsoleRoot(t)
	p := app.ConnProfile{Name: "R", Kind: "redis", Host: "127.0.0.1", Port: 6379}
	added, err := a.store.AddProfile(p)
	if err != nil {
		t.Fatal(err)
	}
	if got := a.consoleSyntaxForConn(added.ID); got != engine.SyntaxCommands {
		t.Fatalf("redis console syntax = %v", got)
	}
}

func TestCommandTokenizer(t *testing.T) {
	tokens, _ := tokenizeCommandLine(`SET "a b" 42`, 0, nil)
	if len(tokens) != 3 {
		t.Fatalf("tokens = %+v", tokens)
	}
	if tokens[0].Kind != myeditor.TokenKeyword || tokens[1].Kind != myeditor.TokenString || tokens[2].Kind != myeditor.TokenNumber {
		t.Fatalf("kinds = %+v", tokens)
	}
	tokens, _ = tokenizeCommandLine("# note", 0, nil)
	if len(tokens) != 1 || tokens[0].Kind != myeditor.TokenComment {
		t.Fatalf("comment = %+v", tokens)
	}
}

func TestExecRangesForCommandConsole(t *testing.T) {
	text := "SET a \"x;y\"\nGET a\nDEL a"
	got := execRangesFor(engine.SyntaxCommands, text, 0, 0, 1)
	if len(got) != 1 || text[got[0].Start:got[0].End] != "SET a \"x;y\"" {
		t.Fatalf("cursor command = %+v", got)
	}
	// 分号不是命令分隔符。
	got = execRangesFor(engine.SyntaxCommands, text, 0, len(text), 0)
	if len(got) != 3 {
		t.Fatalf("selection commands = %d, want 3", len(got))
	}
	if s := text[got[1].Start:got[1].End]; s != "GET a" {
		t.Fatalf("second = %q", s)
	}
}

func TestExecRangesForSQLConsoleUnchanged(t *testing.T) {
	text := "select 1; select 2"
	got := execRangesFor(engine.SyntaxSQL, text, 0, 0, 0)
	if len(got) != 1 || text[got[0].Start:got[0].End] != "select 1" {
		t.Fatalf("cursor statement = %+v", got)
	}
	got = execRangesFor(engine.SyntaxSQL, text, 0, len(text), 0)
	if len(got) != 2 {
		t.Fatalf("selection statements = %d, want 2", len(got))
	}
}

func TestCommandLanguageSelection(t *testing.T) {
	if got := languageForKind("clickhouse", engine.SyntaxCommands); got != commandsLanguage {
		t.Fatalf("command console language = %v", got)
	}
	if got := languageForKind("clickhouse", engine.SyntaxSQL); got == commandsLanguage || got == nil {
		t.Fatalf("sql console language = %v", got)
	}
	if commandsLanguage.LineComment != "#" {
		t.Fatalf("command line comment = %q", commandsLanguage.LineComment)
	}
}

func TestRequestsConsoleExecRangesSplitsAndFollowsCursor(t *testing.T) {
	text := "GET /a\n\nPOST /b\n{\"x\":1}\n\nGET /c"
	// 光标在第二条请求内。
	pos := strings.Index(text, `{"x":1}`)
	got := execRangesFor(engine.SyntaxRequests, text, 0, 0, pos)
	if len(got) != 1 || text[got[0].Start:got[0].End] != "POST /b\n{\"x\":1}" {
		t.Fatalf("cursor request = %+v", got)
	}
	// 光标在分隔空行上取前一条。
	blank := strings.Index(text, "\n\nGET /c") + 1
	got = execRangesFor(engine.SyntaxRequests, text, 0, 0, blank)
	if len(got) != 1 || text[got[0].Start:got[0].End] != "POST /b\n{\"x\":1}" {
		t.Fatalf("blank line request = %+v", got)
	}
	// 选区按空行拆成多条请求。
	got = execRangesFor(engine.SyntaxRequests, text, 0, len(text), 0)
	if len(got) != 3 || text[got[2].Start:got[2].End] != "GET /c" {
		t.Fatalf("selection requests = %+v", got)
	}
	// 纯空白选区退回光标当前请求。
	blankSel := strings.Index(text, "\n\nGET /c") + 1
	got = execRangesFor(engine.SyntaxRequests, text, blankSel, blankSel+1, 0)
	if len(got) != 1 || text[got[0].Start:got[0].End] != "GET /a" {
		t.Fatalf("whitespace selection = %+v", got)
	}
	if got := execRangesFor(engine.SyntaxRequests, "  \n\n", 0, 0, 0); len(got) != 0 {
		t.Fatalf("blank requests = %+v", got)
	}
}

func TestRequestsConsoleLanguageUsesCommandTokenizer(t *testing.T) {
	if got := languageForKind("elasticsearch", engine.SyntaxRequests); got != commandsLanguage {
		t.Fatalf("requests console language = %v", got)
	}
}

func TestDocumentConsoleExecRangesWholeBuffer(t *testing.T) {
	text := "{\n  \"query\": {\"match_all\": {}},\n  \"size\": 10\n}"
	got := execRangesFor(engine.SyntaxDocument, text, 0, 0, 0)
	if len(got) != 1 || got[0].Start != 0 || got[0].End != len(text) {
		t.Fatalf("document ranges = %+v", got)
	}
	if textSlice(text, got[0].Start, got[0].End) != text {
		t.Fatal("document console must execute the whole buffer")
	}
	if got := execRangesFor(engine.SyntaxDocument, "   ", 0, 0, 0); len(got) != 0 {
		t.Fatalf("blank document must not execute: %+v", got)
	}
}
