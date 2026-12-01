package app

import "strings"

// SplitCommands 按物理行切命令式控制台正文：一行一条命令，空行与
// 以 # 开头的注释行跳过。行尾奇数个反斜杠表示续行，续行与下一行合成一条命令。
//
// 与 SQL 不同，分号只是普通参数，不参与切分；引号里的换行也不支持
// （Redis 命令本身是单行的，需要换行的值应使用转义）。
func SplitCommands(text string) []SQLStatement {
	var out []SQLStatement
	start, end := -1, -1
	for i := 0; i <= len(text); {
		if i >= len(text) {
			break
		}
		lineEnd := len(text)
		if nl := strings.IndexByte(text[i:], '\n'); nl >= 0 {
			lineEnd = i + nl
		}
		line := text[i:lineEnd]
		line = strings.TrimSuffix(line, "\r")
		trimmed := strings.TrimSpace(line)
		if start < 0 {
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				i = lineEnd + 1
				continue
			}
			lead := len(line) - len(strings.TrimLeft(line, " \t"))
			start = i + lead
			end = start + len(trimmed)
		} else if trimmed != "" {
			lead := len(line) - len(strings.TrimLeft(line, " \t"))
			end = i + lead + len(trimmed)
		}
		if commandContinues(line) {
			// 把续行反斜杠也留在范围内，交给命令解析器处理。
			end = i + len(strings.TrimRight(line, " \t"))
			i = lineEnd + 1
			continue
		}
		out = append(out, SQLStatement{Start: start, End: end})
		start, end = -1, -1
		i = lineEnd + 1
	}
	if start >= 0 {
		out = append(out, SQLStatement{Start: start, End: end})
	}
	return out
}

// CommandAt 返回光标所在的命令；光标落在空行/注释行上时取前一条
// （没有前一条则取后一条），与 StatementAt 的行为一致。
func CommandAt(text string, offset int) (SQLStatement, bool) {
	cmds := SplitCommands(text)
	if len(cmds) == 0 {
		return SQLStatement{}, false
	}
	if offset < 0 {
		offset = 0
	}
	for _, s := range cmds {
		if offset >= s.Start && offset <= s.End {
			return s, true
		}
	}
	var prev SQLStatement
	found := false
	for _, s := range cmds {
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

// commandContinues 报告一行是否以奇数个反斜杠结尾（续行）。
func commandContinues(line string) bool {
	line = strings.TrimRight(line, " \t")
	n := 0
	for i := len(line) - 1; i >= 0 && line[i] == '\\'; i-- {
		n++
	}
	return n%2 == 1
}
