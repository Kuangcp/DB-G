package app

import (
	"fmt"
	"strings"

	"db-g/sql"
)

var readOnlyForbidden = map[string]string{
	"INSERT":   "INSERT",
	"UPDATE":   "UPDATE",
	"DELETE":   "DELETE",
	"MERGE":    "MERGE",
	"REPLACE":  "REPLACE",
	"INTO":     "SELECT ... INTO",
	"OUTFILE":  "INTO OUTFILE",
	"DUMPFILE": "INTO DUMPFILE",
	"CREATE":   "CREATE",
	"ALTER":    "ALTER",
	"DROP":     "DROP",
	"TRUNCATE": "TRUNCATE",
}

// readOnlyDeniedFuncs 是即使作为函数调用也会读写服务器文件的函数。
var readOnlyDeniedFuncs = map[string]string{
	"LOAD_FILE":           "LOAD_FILE()",
	"PG_READ_FILE":        "pg_read_file()",
	"PG_READ_BINARY_FILE": "pg_read_binary_file()",
	"PG_LS_DIR":           "pg_ls_dir()",
	"READFILE":            "readfile()",
	"WRITEFILE":           "writefile()",
}

// ReadOnlyIssue 检查一段 SQL 是否适合在只读会话里执行。空串表示放行。
//
// 这是提前报错的护栏，不是安全边界：真正的写保护由驱动在打开会话时施加
// （engine.Profile.ReadOnly），绕过这里也不能绕过会话只读。
func ReadOnlyIssue(query string) string {
	stmts := SplitStatements(query)
	if len(stmts) != 1 {
		return "read-only mode allows exactly one statement"
	}
	body := strings.TrimSpace(query[stmts[0].Start:stmts[0].End])
	if body == "" {
		return "empty statement"
	}

	tokens := sql.Lex(body)
	words := make([]string, 0, 32)
	call := make([]bool, 0, 32)
	for i, tok := range tokens {
		if tok.Kind != sql.LexWord {
			continue
		}
		words = append(words, strings.ToUpper(tok.Text))
		isCall := false
		for j := i + 1; j < len(tokens); j++ {
			if tokens[j].Kind == sql.LexSpace || tokens[j].Kind == sql.LexComment {
				continue
			}
			isCall = tokens[j].Kind == sql.LexPunct && tokens[j].Text == "("
			break
		}
		call = append(call, isCall)
	}
	if len(words) == 0 {
		return "statement has no SQL keywords"
	}

	switch words[0] {
	case "SELECT", "WITH", "SHOW", "DESCRIBE", "DESC", "EXPLAIN", "VALUES", "TABLE":
	default:
		return fmt.Sprintf("%s statements are not allowed in read-only mode", words[0])
	}

	for i, w := range words {
		if call[i] {
			if what, ok := readOnlyDeniedFuncs[w]; ok {
				return fmt.Sprintf("read-only mode does not allow %s", what)
			}
		}
	}
	showCreate := len(words) > 1 && words[0] == "SHOW" && words[1] == "CREATE"
	for i := 1; i < len(words); i++ {
		if call[i] {
			continue
		}
		if what, ok := readOnlyForbidden[words[i]]; ok {
			// SHOW CREATE TABLE/VIEW is a read-only schema introspection statement.
			if showCreate && words[i] == "CREATE" {
				continue
			}
			return fmt.Sprintf("read-only mode does not allow %s", what)
		}
	}
	for i := 0; i+1 < len(words); i++ {
		switch {
		case words[i] == "FOR" && (words[i+1] == "UPDATE" || words[i+1] == "SHARE" ||
			words[i+1] == "KEY" || words[i+1] == "NO"):
			return "read-only mode does not allow locking reads"
		case words[i] == "LOCK" && words[i+1] == "IN":
			return "read-only mode does not allow locking reads"
		case words[i] == "SETTINGS" && words[i+1] == "READONLY":
			return "read-only mode does not allow overriding readonly"
		}
	}
	return ""
}
