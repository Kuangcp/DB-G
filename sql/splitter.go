package sql

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Statement 是流式切分器返回的一条 SQL。
type Statement struct {
	Text  string
	Line  int // 起始行号（1 基）
	Index int // 第几条（1 基）
}

// ErrIncompleteSQL 表示输入在字符串/注释/dollar quote 中结束。
var ErrIncompleteSQL = errors.New("sql: incomplete statement")

// Splitter 按方言流式切分 SQL，内存只保留当前语句。
type Splitter struct {
	kind string
	r    *bufio.Reader

	delim string
	cur   []byte

	line      int
	stmtLine  int
	index     int
	pending   []Statement
	firstWord string
	wordCount int

	quote       byte
	bracket     bool
	altEnd      byte
	lineComment bool
	blockDepth  int
	dollarTag   string
	compound    bool
	compoundDep int
	err         error
}

// NewSplitter 创建一个按 kind 方言切分的流式读取器。kind 为空时按通用 SQL 处理。
func NewSplitter(kind string, r io.Reader) *Splitter {
	return &Splitter{kind: strings.ToLower(strings.TrimSpace(kind)), r: bufio.NewReaderSize(r, 64<<10), delim: ";"}
}

// Next 返回下一条语句；没有更多语句时返回 io.EOF。
func (s *Splitter) Next() (Statement, error) {
	for {
		if len(s.pending) > 0 {
			st := s.pending[0]
			s.pending = s.pending[1:]
			return st, nil
		}
		line, err := s.r.ReadString('\n')
		if err != nil && len(line) == 0 {
			break
		}
		s.line++
		if s.line == 1 {
			line = strings.TrimPrefix(line, "\ufeff")
		}
		if s.top() && len(bytes.TrimSpace(s.cur)) == 0 && s.delimiterLine(line) {
			if err != nil {
				break
			}
			continue
		}
		if s.top() && s.separatorLine(line) {
			if len(bytes.TrimSpace(s.cur)) > 0 {
				s.emit()
			}
			if err != nil {
				break
			}
			continue
		}
		if ferr := s.feed([]byte(line)); ferr != nil {
			return Statement{}, ferr
		}
		if s.err != nil {
			return Statement{}, s.err
		}
		if len(s.pending) > 0 {
			continue
		}
		if err != nil {
			break
		}
	}
	if s.incomplete() {
		return Statement{}, fmt.Errorf("%w at line %d", ErrIncompleteSQL, s.line)
	}
	if len(bytes.TrimSpace(s.cur)) > 0 {
		s.emit()
	}
	if len(s.pending) > 0 {
		st := s.pending[0]
		s.pending = s.pending[1:]
		return st, nil
	}
	return Statement{}, io.EOF
}

func (s *Splitter) top() bool {
	return s.quote == 0 && !s.bracket && s.altEnd == 0 && !s.lineComment && s.blockDepth == 0 && s.dollarTag == ""
}

func (s *Splitter) incomplete() bool {
	return s.quote != 0 || s.bracket || s.altEnd != 0 || s.blockDepth > 0 || s.dollarTag != ""
}

func (s *Splitter) feed(line []byte) error {
	family := familyOfKind(s.kind)
	for i := 0; i < len(line); {
		if s.lineComment {
			s.addBytes(line[i:])
			s.lineComment = false
			break
		}
		if s.blockDepth > 0 {
			if family == "postgres" {
				if i+1 < len(line) && line[i] == '/' && line[i+1] == '*' {
					s.addByte('/')
					s.addByte('*')
					s.blockDepth++
					i += 2
					continue
				}
				if i+1 < len(line) && line[i] == '*' && line[i+1] == '/' {
					s.addByte('*')
					s.addByte('/')
					s.blockDepth--
					i += 2
					continue
				}
			} else if i+1 < len(line) && line[i] == '*' && line[i+1] == '/' {
				s.addByte('*')
				s.addByte('/')
				s.blockDepth--
				i += 2
				continue
			}
			s.addByte(line[i])
			i++
			continue
		}
		if s.dollarTag != "" {
			if j := bytes.Index(line[i:], []byte(s.dollarTag)); j >= 0 {
				s.addBytes(line[i : i+j+len(s.dollarTag)])
				i += j + len(s.dollarTag)
				s.dollarTag = ""
				continue
			}
			s.addBytes(line[i:])
			break
		}
		if s.bracket {
			c := line[i]
			if c == ']' {
				if i+1 < len(line) && line[i+1] == ']' {
					s.addByte(c)
					s.addByte(c)
					i += 2
					continue
				}
				s.addByte(c)
				s.bracket = false
				i++
				continue
			}
			s.addByte(c)
			i++
			continue
		}
		if s.altEnd != 0 {
			c := line[i]
			if c == s.altEnd && i+1 < len(line) && line[i+1] == '\'' {
				s.addByte(c)
				s.addByte('\'')
				s.altEnd = 0
				i += 2
				continue
			}
			s.addByte(c)
			i++
			continue
		}
		if s.quote != 0 {
			c := line[i]
			if family == "mysql" && c == '\\' && s.quote != '`' && i+1 < len(line) {
				s.addByte(c)
				s.addByte(line[i+1])
				i += 2
				continue
			}
			if c == s.quote {
				if i+1 < len(line) && line[i+1] == s.quote {
					s.addByte(c)
					s.addByte(c)
					i += 2
					continue
				}
				s.addByte(c)
				s.quote = 0
				i++
				continue
			}
			s.addByte(c)
			i++
			continue
		}

		if i+1 < len(line) && line[i] == '-' && line[i+1] == '-' {
			s.lineComment = true
			s.addByte('-')
			s.addByte('-')
			i += 2
			continue
		}
		if family == "mysql" && line[i] == '#' {
			s.lineComment = true
			s.addByte('#')
			i++
			continue
		}
		if i+1 < len(line) && line[i] == '/' && line[i+1] == '*' {
			s.blockDepth = 1
			s.addByte('/')
			s.addByte('*')
			i += 2
			continue
		}
		if family == "sqlserver" && line[i] == '[' {
			s.bracket = true
			s.addByte('[')
			i++
			continue
		}
		if family == "oracle" && (line[i] == 'q' || line[i] == 'Q') && i+2 < len(line) && line[i+1] == '\'' {
			open := line[i+2]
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
			s.altEnd = close
			s.addBytes(line[i : i+3])
			i += 3
			continue
		}
		if line[i] == '\'' || line[i] == '"' || line[i] == '`' {
			s.quote = line[i]
			s.addByte(line[i])
			i++
			continue
		}
		if (family == "postgres" || family == "duckdb") && line[i] == '$' {
			if tag, end, ok := dollarTagAt(line, i); ok {
				s.dollarTag = tag
				s.addBytes(line[i:end])
				i = end
				continue
			}
		}
		if s.compoundDep == 0 && bytes.HasPrefix(line[i:], []byte(s.delim)) {
			if family == "oracle" && s.compound {
				s.addBytes(line[i : i+len(s.delim)])
				i += len(s.delim)
				continue
			}
			i += len(s.delim)
			s.emit()
			continue
		}
		if isWordStart(line[i]) {
			start := i
			for i < len(line) && isWordPart(line[i]) {
				i++
			}
			word := string(line[start:i])
			s.addBytes(line[start:i])
			s.trackWord(word)
			continue
		}
		s.addByte(line[i])
		i++
	}
	return nil
}

func (s *Splitter) trackWord(word string) {
	up := strings.ToUpper(word)
	if s.wordCount == 0 {
		s.firstWord = up
	}
	s.wordCount++
	family := familyOfKind(s.kind)
	if family == "oracle" {
		if s.wordCount == 1 && (up == "DECLARE" || up == "BEGIN") {
			s.compound = true
		}
		if s.firstWord == "CREATE" && (up == "PROCEDURE" || up == "FUNCTION" ||
			up == "PACKAGE" || up == "TRIGGER" || up == "TYPE") {
			s.compound = true
		}
		return
	}
	// 只有 SQLite 需要用 BEGIN/CASE 栈兜住触发器体；MySQL 例程体靠
	// DELIMITER，PostgreSQL 的函数体是 dollar quote 字符串。
	if family != "sqlite" {
		return
	}
	if s.firstWord != "CREATE" {
		return
	}
	if up == "TRIGGER" {
		s.compound = true
	}
	if !s.compound {
		return
	}
	switch up {
	case "BEGIN", "CASE":
		s.compoundDep++
	case "END":
		if s.compoundDep > 0 {
			s.compoundDep--
		}
	}
}

func (s *Splitter) separatorLine(line string) bool {
	trim := strings.TrimSpace(line)
	switch familyOfKind(s.kind) {
	case "sqlserver":
		return strings.EqualFold(trim, "GO")
	case "oracle":
		return trim == "/"
	}
	return false
}

func (s *Splitter) delimiterLine(line string) bool {
	trim := strings.TrimSpace(line)
	up := strings.ToUpper(trim)
	if !strings.HasPrefix(up, "DELIMITER") {
		return false
	}
	if len(trim) > len("DELIMITER") && !isSpaceByte(trim[len("DELIMITER")]) {
		return false
	}
	rest := strings.TrimSpace(trim[len("DELIMITER"):])
	if i := strings.IndexAny(rest, " \t\r\n"); i >= 0 {
		rest = rest[:i]
	}
	s.delim = rest
	return s.delim != ""
}

func (s *Splitter) addByte(b byte) {
	if s.stmtLine == 0 && !isSpaceByte(b) {
		s.stmtLine = s.line
	}
	s.cur = append(s.cur, b)
	s.checkSize()
}

func (s *Splitter) addBytes(b []byte) {
	if s.stmtLine == 0 && len(b) > 0 && !isSpaceByte(b[0]) {
		s.stmtLine = s.line
	}
	s.cur = append(s.cur, b...)
	s.checkSize()
}

func (s *Splitter) checkSize() {
	if len(s.cur) > 64<<20 {
		s.err = errors.New("sql: statement exceeds 64 MiB")
	}
}

func (s *Splitter) emit() {
	text := strings.TrimSpace(string(s.cur))
	s.cur = s.cur[:0]
	s.quote = 0
	s.bracket = false
	s.altEnd = 0
	s.lineComment = false
	s.blockDepth = 0
	s.dollarTag = ""
	s.compound = false
	s.compoundDep = 0
	s.firstWord = ""
	s.wordCount = 0
	if text == "" || !hasCodeKind(s.kind, text) {
		s.stmtLine = 0
		return
	}
	s.index++
	s.pending = append(s.pending, Statement{Text: text, Line: s.stmtLine, Index: s.index})
	s.stmtLine = 0
}

func hasCodeKind(kind, text string) bool {
	toks, _ := LexComplete(kind, text)
	for _, tok := range toks {
		if tok.Kind != LexSpace && tok.Kind != LexComment {
			return true
		}
	}
	return false
}

func familyOfKind(kind string) string {
	switch NormalizeKind(kind) {
	case "sqlite", "rqlite":
		return "sqlite"
	case "mysql", "mariadb", "tidb":
		return "mysql"
	case "postgres", "timescaledb", "neon", "supabase":
		return "postgres"
	case "clickhouse":
		return "clickhouse"
	case "duckdb":
		return "duckdb"
	case "sqlserver":
		return "sqlserver"
	case "oracle":
		return "oracle"
	}
	return kind
}

func dollarTagAt(s []byte, i int) (string, int, bool) {
	if i >= len(s) || s[i] != '$' {
		return "", 0, false
	}
	j := i + 1
	for j < len(s) && s[j] != '$' {
		c := s[j]
		if !(c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return "", 0, false
		}
		j++
	}
	if j >= len(s) || s[j] != '$' {
		return "", 0, false
	}
	return string(s[i : j+1]), j + 1, true
}

func isSpaceByte(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\v' || b == '\f'
}

func isWordStart(b byte) bool {
	return b == '_' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= 0x80
}

func isWordPart(b byte) bool {
	return isWordStart(b) || b >= '0' && b <= '9'
}
