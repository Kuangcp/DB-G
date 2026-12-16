package ui

import (
	"strings"
	"sync"

	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/engine"
	"db-g/sql"
)

// completionTokenKind 把补全词类型映射成高亮 token 类型。
func completionTokenKind(k sql.WordKind) myeditor.TokenKind {
	switch k {
	case sql.WordKeyword:
		return myeditor.TokenKeyword
	case sql.WordType:
		return myeditor.TokenType
	case sql.WordFunction:
		return myeditor.TokenFunction
	}
	return myeditor.TokenVariable
}

var (
	sqlLangMu    sync.Mutex
	sqlLangCache = map[string]*myeditor.Language{}
	// commandsLanguage 给命令式控制台做最小高亮：行首命令=关键字、引号=字符串、
	// 数字=数字、# 独占行=注释。完整命令词表只用于补全，不重复维护。
	commandsLanguage = &myeditor.Language{
		Name: "Commands", LineComment: "#", TabSize: 2,
		Tokenizer: myeditor.TokenizerFunc(tokenizeCommandLine),
	}
)

func tokenizeCommandLine(line string, state uint64, tokens []myeditor.Token) ([]myeditor.Token, uint64) {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	if i >= len(line) {
		return tokens, 0
	}
	if line[i] == '#' {
		return append(tokens, myeditor.Token{End: len(line), Kind: myeditor.TokenComment}), 0
	}
	j := i
	for j < len(line) && line[j] != ' ' && line[j] != '\t' {
		j++
	}
	if j > i {
		tokens = append(tokens, myeditor.Token{End: j, Kind: myeditor.TokenKeyword})
	}
	for i = j; i < len(line); {
		switch c := line[i]; {
		case c == ' ' || c == '\t':
			i++
		case c == '\'' || c == '"':
			quote := c
			j = i + 1
			for j < len(line) {
				if line[j] == '\\' {
					j += 2
					continue
				}
				if line[j] == quote {
					j++
					break
				}
				j++
			}
			tokens = append(tokens, myeditor.Token{End: min(j, len(line)), Kind: myeditor.TokenString})
			i = j
		case c >= '0' && c <= '9':
			j = i + 1
			for j < len(line) && line[j] != ' ' && line[j] != '\t' {
				j++
			}
			tokens = append(tokens, myeditor.Token{End: j, Kind: myeditor.TokenNumber})
			i = j
		default:
			j = i + 1
			for j < len(line) && line[j] != ' ' && line[j] != '\t' {
				j++
			}
			i = j
		}
	}
	return tokens, 0
}

// languageForKind 按控制台方言选编辑器语言：SQL 用数据源方言高亮，
// 命令式控制台用 Commands 的最小词法。
func languageForKind(kind string, syntax engine.ConsoleSyntax) *myeditor.Language {
	if syntax == engine.SyntaxCommands || syntax == engine.SyntaxDocument || syntax == engine.SyntaxRequests {
		return commandsLanguage
	}
	return sqlLanguageForKind(kind)
}

// sqlLanguageForKind 返回 SQL 语言：在 mygo 的通用词表之上把方言词重新标成
// 关键字/类型/函数，从而得到对应数据源的高亮。
func sqlLanguageForKind(kind string) *myeditor.Language {
	base := myeditor.LanguageNamed("SQL")
	terms := sql.DialectTermMap(kind)
	if base == nil || len(terms) == 0 {
		return base
	}
	sqlLangMu.Lock()
	defer sqlLangMu.Unlock()
	if cached, ok := sqlLangCache[kind]; ok {
		return cached
	}
	clone := *base
	inner := base.Tokenizer
	if inner == nil {
		sqlLangCache[kind] = &clone
		return &clone
	}
	clone.Tokenizer = myeditor.TokenizerFunc(func(line string, state uint64, tokens []myeditor.Token) ([]myeditor.Token, uint64) {
		start := len(tokens)
		out, st := inner.Tokenize(line, state, tokens)
		if start != 0 {
			return out, st
		}
		prev := 0
		for i := range out {
			word := line[prev:out[i].End]
			prev = out[i].End
			if out[i].Kind != myeditor.TokenVariable {
				continue
			}
			if k, ok := terms[strings.ToLower(word)]; ok {
				out[i].Kind = completionTokenKind(k)
			}
		}
		return out, st
	})
	sqlLangCache[kind] = &clone
	return &clone
}
