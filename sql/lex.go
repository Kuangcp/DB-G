package sql

import (
	"strings"
	"unicode/utf8"
)

// LexKind 是词法单元类型。
type LexKind int

const (
	LexSpace LexKind = iota
	LexComment
	LexString
	LexWord
	LexNumber
	LexPunct
)

// LexToken 是带字节范围的词法单元；Text 对字符串/注释包含分隔符。
type LexToken struct {
	Kind       LexKind
	Text       string
	Start, End int
}

// lexFlags 是不同方言在词法层的差异；默认（通用 SQL）全关。
type lexFlags struct {
	heredoc       bool // PostgreSQL / ClickHouse 的 $tag$…$tag$
	backslash     bool // 字符串里的 \ 转义（MySQL / ClickHouse）
	hash          bool // # 起行注释（MySQL 任意、ClickHouse 见 hashNeedsGap）
	hashNeedsGap  bool // ClickHouse：只有 "# " 或 "#!" 才是注释
	slashSlash    bool // ClickHouse 的 // 行注释
	nestedComment bool // ClickHouse 的 /* /* */ */ 可嵌套
	brackets      bool // SQL Server 的 [标识符]（]] 转义）
	qQuote        bool // Oracle 的 q'[…]' / q'(…)' 替代引用
}

func lexFlagsFor(kind string) lexFlags {
	switch NormalizeKind(kind) {
	case "postgres":
		return lexFlags{heredoc: true}
	case "mysql":
		return lexFlags{backslash: true, hash: true}
	case "clickhouse":
		return lexFlags{
			heredoc: true, backslash: true, hash: true, hashNeedsGap: true,
			slashSlash: true, nestedComment: true,
		}
	case "duckdb":
		return lexFlags{heredoc: true}
	case "sqlserver":
		return lexFlags{brackets: true}
	case "oracle":
		return lexFlags{qQuote: true}
	}
	return lexFlags{}
}

// Scan 按方言把 s 切成 token 并逐个回调。返回 false 表示存在未闭合的
// 字符串/引号标识符/heredoc/块注释，调用方应放弃改写原文。
func Scan(kind, s string, fn func(LexToken)) bool {
	return scan(lexFlagsFor(kind), s, fn)
}

func scan(f lexFlags, s string, fn func(LexToken)) bool {
	complete := true
	emit := func(kind LexKind, start, end int) {
		fn(LexToken{Kind: kind, Text: s[start:end], Start: start, End: end})
	}
	for i := 0; i < len(s); {
		start := i
		c := s[i]
		if f.brackets && c == '[' {
			end, closed := bracketEnd(s, i)
			if !closed {
				complete = false
			}
			emit(LexString, start, end)
			i = end
			continue
		}
		if f.qQuote && (c == 'q' || c == 'Q') && i+1 < len(s) && s[i+1] == '\'' {
			if end, closed, ok := qQuoteEnd(s, i); ok {
				if !closed {
					complete = false
				}
				emit(LexString, start, end)
				i = end
				continue
			}
		}
		switch {
		case isLexSpace(c):
			for i < len(s) && isLexSpace(s[i]) {
				i++
			}
			emit(LexSpace, start, i)
		case c == '-' && i+1 < len(s) && s[i+1] == '-':
			for i < len(s) && s[i] != '\n' {
				i++
			}
			emit(LexComment, start, i)
		case c == '#' && f.hash && (!f.hashNeedsGap || i+1 >= len(s) || s[i+1] == ' ' ||
			s[i+1] == '\t' || s[i+1] == '!'):
			for i < len(s) && s[i] != '\n' {
				i++
			}
			emit(LexComment, start, i)
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			end, closed := blockCommentEnd(s, i, f.nestedComment)
			if !closed {
				complete = false
			}
			emit(LexComment, start, end)
			i = end
		case c == '/' && f.slashSlash && i+1 < len(s) && s[i+1] == '/':
			for i < len(s) && s[i] != '\n' {
				i++
			}
			emit(LexComment, start, i)
		case c == '\'' || c == '"' || c == '`':
			// 反引号是标识符，只有双写转义；单/双引号在 MySQL/CK 里认 \。
			end, closed := quotedEnd(s, i, c, f.backslash && c != '`')
			if !closed {
				complete = false
			}
			emit(LexString, start, end)
			i = end
		case f.heredoc && c == '$':
			if end, closed, ok := heredocEnd(s, i); ok {
				if !closed {
					complete = false
				}
				emit(LexString, start, end)
				i = end
				continue
			}
			i++
			emit(LexPunct, start, i)
		case IsWordStart(c):
			for i < len(s) && IsWordPart(s[i]) {
				i++
			}
			emit(LexWord, start, i)
		case isDigit(c):
			i = scanNumber(s, i)
			emit(LexNumber, start, i)
		default:
			i++
			emit(LexPunct, start, i)
		}
	}
	return complete
}

// Lex 把 SQL 切成空白/注释/字符串/标识符/数字/标点；字符串与注释整体保留。
// 按通用 SQL 语法词法化（不认方言的 heredoc / # 注释 / 反斜杠转义）。
func Lex(s string) []LexToken {
	var out []LexToken
	scan(lexFlags{}, s, func(tok LexToken) { out = append(out, tok) })
	return out
}

// LexComplete 与 Lex 相同，但按 kind 的方言词法化，并报告输入是否完整
// （未闭合的字符串/heredoc/块注释都算不完整）。
func LexComplete(kind, s string) ([]LexToken, bool) {
	var out []LexToken
	complete := Scan(kind, s, func(tok LexToken) { out = append(out, tok) })
	return out, complete
}

// LexCode 返回用于语法判断的非空白/非注释/非字符串 token。
func LexCode(s string) []LexToken {
	all := Lex(s)
	out := make([]LexToken, 0, len(all))
	for _, tok := range all {
		switch tok.Kind {
		case LexWord, LexNumber, LexPunct:
			out = append(out, tok)
		}
	}
	return out
}

// HasCode 报告片段里是否有非注释、非空白的代码（字符串算代码）。
func HasCode(s string) bool {
	for _, tok := range Lex(s) {
		if tok.Kind != LexSpace && tok.Kind != LexComment {
			return true
		}
	}
	return false
}

// quotedEnd 返回闭合引号之后的位置；closed=false 表示一直到结尾都没闭合。
// backslash 为真时 \x 算转义（MySQL / ClickHouse），双写引号始终算转义。
func quotedEnd(s string, i int, quote byte, backslash bool) (end int, closed bool) {
	i++
	for i < len(s) {
		c := s[i]
		if backslash && c == '\\' && i+1 < len(s) {
			i += 2
			continue
		}
		if c == quote {
			if i+1 < len(s) && s[i+1] == quote {
				i += 2
				continue
			}
			return i + 1, true
		}
		i++
	}
	return len(s), false
}

// heredocEnd 识别 $tag$…$tag$：ok=false 表示当前位置不是 heredoc 开头
// （例如 $1 占位符），closed=false 表示只有开头、没有结束定界符。
func heredocEnd(s string, i int) (end int, closed, ok bool) {
	j := i + 1
	for j < len(s) && s[j] != '$' {
		c := s[j]
		if !(c == '_' || isDigit(c) || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return 0, false, false
		}
		j++
	}
	if j >= len(s) {
		return 0, false, false
	}
	delim := s[i : j+1]
	if k := indexFrom(s, j+1, delim); k >= 0 {
		return k + len(delim), true, true
	}
	return len(s), false, true
}

func indexFrom(s string, from int, sub string) int {
	if from >= len(s) {
		return -1
	}
	if k := strings.Index(s[from:], sub); k >= 0 {
		return from + k
	}
	return -1
}

// blockCommentEnd 返回块注释之后的位置；nested 为真时支持 /* /* */ */。
func blockCommentEnd(s string, i int, nested bool) (end int, closed bool) {
	if !nested {
		end = i + 2
		for end < len(s) && !(s[end] == '*' && end+1 < len(s) && s[end+1] == '/') {
			end++
		}
		if end < len(s) {
			return end + 2, true
		}
		return len(s), false
	}
	depth := 0
	for i < len(s) {
		switch {
		case s[i] == '/' && i+1 < len(s) && s[i+1] == '*':
			depth++
			i += 2
		case s[i] == '*' && i+1 < len(s) && s[i+1] == '/':
			depth--
			i += 2
			if depth == 0 {
				return i, true
			}
		default:
			i++
		}
	}
	return len(s), false
}

// scanNumber 吃掉十六进制/二进制/指数/下划线分隔的数字字面量。
func scanNumber(s string, i int) int {
	if i+1 < len(s) && s[i] == '0' {
		switch s[i+1] {
		case 'x', 'X':
			i += 2
			for i < len(s) && (isHex(s[i]) || s[i] == '_') {
				i++
			}
			return i
		case 'b', 'B':
			i += 2
			for i < len(s) && (s[i] == '0' || s[i] == '1' || s[i] == '_') {
				i++
			}
			return i
		}
	}
	for i < len(s) && (isDigit(s[i]) || s[i] == '_') {
		i++
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && (isDigit(s[i]) || s[i] == '_') {
			i++
		}
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		if j < len(s) && isDigit(s[j]) {
			i = j
			for i < len(s) && (isDigit(s[i]) || s[i] == '_') {
				i++
			}
		}
	}
	return i
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

func isHex(b byte) bool {
	return isDigit(b) || b >= 'a' && b <= 'f' || b >= 'A' && b <= 'F'
}

func isLexSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n' || b == '\v' || b == '\f'
}

func IsWordStart(b byte) bool {
	return b == '_' || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b >= utf8.RuneSelf
}

func IsWordPart(b byte) bool {
	return IsWordStart(b) || (b >= '0' && b <= '9') || b == '$'
}

// bracketEnd 扫描 SQL Server 的 [标识符]；]] 表示一个 ]。
func bracketEnd(s string, i int) (end int, closed bool) {
	i++
	for i < len(s) {
		if s[i] == ']' {
			if i+1 < len(s) && s[i+1] == ']' {
				i += 2
				continue
			}
			return i + 1, true
		}
		i++
	}
	return len(s), false
}

// qQuoteEnd 扫描 Oracle 的 q'<delim>...<close>' 替代引用；ok=false 表示不是 q 引用。
func qQuoteEnd(s string, i int) (end int, closed, ok bool) {
	if i+2 >= len(s) || s[i+1] != '\'' {
		return 0, false, false
	}
	open := s[i+2]
	close := open
	switch open {
	case '[':
		close = ']'
	case '(':
		close = ')'
	case '{':
		close = '}'
	case '<':
		close = '>'
	}
	j := i + 3
	for j+1 < len(s) {
		if s[j] == close && s[j+1] == '\'' {
			return j + 2, true, true
		}
		j++
	}
	return len(s), false, true
}
