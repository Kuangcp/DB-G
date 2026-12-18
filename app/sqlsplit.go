package app

import (
	"strings"

	"db-g/engine"
	"db-g/sql"
)

// SQLStatement 是一条语句在原文中的字节范围（不含分隔的 ';' 与首尾空白）。
type SQLStatement struct {
	Start, End int
}

// SplitStatements 按顶层 ';' 切语句（通用 SQL）。
func SplitStatements(text string) []SQLStatement {
	return SplitStatementsFor("", text)
}

// SplitStatementsFor 按数据源方言切语句：跳过字符串（'…'、"…"、`…`、SQL Server [...]、
// Oracle q'[…]'）、注释与 BEGIN…END 复合体；SQL Server 单独一行的 GO 与 Oracle
// 单独一行的 / 也作为语句分隔。
func SplitStatementsFor(kind, text string) []SQLStatement {
	var out []SQLStatement
	start := 0
	depth := 0 // 括号深度
	block := 0 // BEGIN…END 深度（TRIGGER 语句）
	firstWord := ""
	wordCount := 0
	oracleBlock := false
	family := engine.Family(kind)
	tokens, _ := sql.LexComplete(kind, text)
	for _, tok := range tokens {
		switch tok.Kind {
		case sql.LexPunct:
			if family == "oracle" && tok.Text == "/" && standaloneLine(text, tok.Start, tok.End, "/") {
				appendStatement(&out, text, start, tok.Start)
				start = tok.End
				oracleBlock = false
				firstWord, wordCount = "", 0
				continue
			}
			switch tok.Text {
			case "(":
				depth++
			case ")":
				if depth > 0 {
					depth--
				}
			case ";":
				if depth == 0 && block == 0 && !oracleBlock {
					appendStatement(&out, text, start, tok.Start)
					start = tok.End
					firstWord, wordCount = "", 0
				}
			}
		case sql.LexWord:
			up := strings.ToUpper(tok.Text)
			if family == "sqlserver" && up == "GO" && standaloneLine(text, tok.Start, tok.End, "GO") {
				if strings.TrimSpace(text[start:tok.Start]) != "" {
					appendStatement(&out, text, start, tok.Start)
				}
				start = tok.End
				firstWord, wordCount, oracleBlock = "", 0, false
				continue
			}
			if wordCount == 0 {
				firstWord = up
			}
			wordCount++
			if family == "oracle" {
				if wordCount == 1 && (up == "DECLARE" || up == "BEGIN") {
					oracleBlock = true
				}
				if firstWord == "CREATE" && (up == "PROCEDURE" || up == "FUNCTION" ||
					up == "PACKAGE" || up == "TRIGGER" || up == "TYPE") {
					oracleBlock = true
				}
			}
			switch up {
			case "BEGIN":
				if isTriggerPrefix(text[start:tok.Start]) {
					block++
				}
			case "END":
				if block > 0 {
					block--
				}
			}
		}
	}
	appendStatement(&out, text, start, len(text))
	return out
}

func standaloneLine(text string, start, end int, word string) bool {
	lineStart := strings.LastIndexByte(text[:start], '\n') + 1
	lineEnd := strings.IndexByte(text[end:], '\n')
	if lineEnd < 0 {
		lineEnd = len(text)
	} else {
		lineEnd = end + lineEnd
	}
	return strings.EqualFold(strings.TrimSpace(text[lineStart:lineEnd]), word)
}

// StatementAt 返回光标所在语句。
func StatementAt(text string, offset int) (SQLStatement, bool) {
	return StatementAtFor("", text, offset)
}

// StatementAtFor 返回光标所在语句；光标落在空白/分隔符上时取前一条（没有则后一条）。
func StatementAtFor(kind, text string, offset int) (SQLStatement, bool) {
	stmts := SplitStatementsFor(kind, text)
	if len(stmts) == 0 {
		return SQLStatement{}, false
	}
	if offset < 0 {
		offset = 0
	}
	for _, s := range stmts {
		if offset >= s.Start && offset <= s.End {
			return s, true
		}
	}
	var prev SQLStatement
	found := false
	for _, s := range stmts {
		if s.Start > offset {
			if found {
				return prev, true
			}
			return s, true
		}
		prev, found = s, true
	}
	return prev, found
}

// appendStatement 去掉首尾空白与「只有注释」的片段后记录。
func appendStatement(out *[]SQLStatement, text string, start, end int) {
	for start < end && isSQLSpace(text[start]) {
		start++
	}
	for end > start && isSQLSpace(text[end-1]) {
		end--
	}
	if start >= end || !sql.HasCode(text[start:end]) {
		return
	}
	*out = append(*out, SQLStatement{Start: start, End: end})
}

// isTriggerPrefix 判断当前语句开头（到 BEGIN 之前）是否声明了触发器/存储过程，
// 这类语句的 BEGIN…END 体里的 ';' 不能当语句分隔。
func isTriggerPrefix(s string) bool {
	upper := strings.ToUpper(s)
	return strings.Contains(upper, "TRIGGER") || strings.Contains(upper, "PROCEDURE") ||
		strings.Contains(upper, "FUNCTION")
}

func isSQLSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\v' || b == '\f'
}
