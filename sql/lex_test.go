package sql

import (
	"strings"
	"testing"
)

func TestLexTokensAndSpans(t *testing.T) {
	text := "select ';' -- c\nfrom t"
	toks := Lex(text)
	if len(toks) == 0 {
		t.Fatal("no tokens")
	}
	var words, strings, comments int
	for _, tok := range toks {
		if tok.Start < 0 || tok.End > len(text) || tok.Start > tok.End {
			t.Fatalf("bad span %+v for %q", tok, text)
		}
		if tok.Text != text[tok.Start:tok.End] && tok.Kind != LexString && tok.Kind != LexComment {
			t.Fatalf("span text mismatch %+v", tok)
		}
		switch tok.Kind {
		case LexWord:
			words++
		case LexString:
			strings++
		case LexComment:
			comments++
		}
	}
	if words != 3 || strings != 1 || comments != 1 {
		t.Fatalf("words=%d strings=%d comments=%d", words, strings, comments)
	}
	if HasCode(" -- only comment\n  ") {
		t.Fatal("comment-only must be no code")
	}
	if !HasCode("select 1") {
		t.Fatal("select must have code")
	}
	if got := LexCode("select  1"); len(got) != 2 || got[0].Text != "select" || got[1].Text != "1" {
		t.Fatalf("code tokens = %+v", got)
	}
}

func TestScanDialectComments(t *testing.T) {
	cases := []struct {
		kind string
		in   string
		want []string // 每种 Kind+Text 的注释数量检查用：注释文本列表
	}{
		{"", "select 1 # x\nfrom t", nil},
		{"mysql", "select 1 # x\nfrom t", []string{"# x"}},
		{"mysql", "select 1 #x\nfrom t", []string{"#x"}},
		{"clickhouse", "select 1 # x\nfrom t", []string{"# x"}},
		{"clickhouse", "select 1 #! x\nfrom t", []string{"#! x"}},
		{"clickhouse", "select 1 #x\nfrom t", nil},
		{"clickhouse", "select 1 // x\nfrom t", []string{"// x"}},
		{"clickhouse", "select 1 /* a /* b */ c */ from t", []string{"/* a /* b */ c */"}},
		{"mysql", "select 1 /* a /* b */ c */ from t", []string{"/* a /* b */"}},
		{"postgres", "select 1 -- x\nfrom t", []string{"-- x"}},
	}
	for _, c := range cases {
		var got []string
		complete := Scan(c.kind, c.in, func(tok LexToken) {
			if tok.Kind == LexComment {
				got = append(got, tok.Text)
			}
		})
		if !complete {
			t.Fatalf("%s %q: unexpected incomplete", c.kind, c.in)
		}
		if len(got) != len(c.want) {
			t.Fatalf("%s %q: comments = %q want %q", c.kind, c.in, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("%s %q: comments = %q want %q", c.kind, c.in, got, c.want)
			}
		}
	}
}

func TestScanDialectStrings(t *testing.T) {
	cases := []struct {
		kind string
		in   string
		want string // 第一个 LexString token 的原文
		ok   bool   // 整体是否完整
	}{
		{"postgres", "select $$ a $x$ b $$", "$$ a $x$ b $$", true},
		{"postgres", "select $tag$ select 1 $tag$", "$tag$ select 1 $tag$", true},
		{"postgres", "select $tag$ select 1", "$tag$ select 1", false},
		{"postgres", "select 'a''b'", "'a''b'", true},
		{"postgres", "select 'a\\'", "'a\\'", true}, // PG 默认不认反斜杠
		{"mysql", "select 'it\\'s'", "'it\\'s'", true},
		{"mysql", "select \"a\\\"b\"", "\"a\\\"b\"", true},
		{"mysql", "select `a``b`", "`a``b`", true},
		{"mysql", "select $$ x $$", "", true}, // MySQL 不认 heredoc：只有两个 $ 标点
		{"clickhouse", "select $h$ a $h$", "$h$ a $h$", true},
		{"sqlite", "select 'a'", "'a'", true},
	}
	for _, c := range cases {
		var first string
		complete := Scan(c.kind, c.in, func(tok LexToken) {
			if tok.Kind == LexString && first == "" {
				first = tok.Text
			}
		})
		if first != c.want || complete != c.ok {
			t.Fatalf("%s %q: first=%q complete=%v want %q/%v", c.kind, c.in, first, complete, c.want, c.ok)
		}
	}
}

func TestScanNumbers(t *testing.T) {
	in := "1e3 0x1f 0b1010 1_000 1.5e-3 .5 2..3"
	want := []string{"1e3", "0x1f", "0b1010", "1_000", "1.5e-3", "5", "2.", "3"}
	var got []string
	Scan("", in, func(tok LexToken) {
		if tok.Kind == LexNumber {
			got = append(got, tok.Text)
		}
	})
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("numbers = %q want %q", got, want)
	}
}

// 通用 Lex 的行为与旧版一致：不认 # 注释、heredoc、反斜杠转义。
func TestLexGenericUnchanged(t *testing.T) {
	var comments []string
	for _, tok := range Lex("select 1 # x\nselect $$ a $$") {
		if tok.Kind == LexComment {
			comments = append(comments, tok.Text)
		}
	}
	if len(comments) != 0 {
		t.Fatalf("generic lexer must not treat # as comment: %q", comments)
	}
}
