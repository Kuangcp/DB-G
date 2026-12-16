package app

import "strings"

// SplitRequests 把多请求控制台正文按空行拆成请求区间（首尾空白去掉）。
// 空行是请求分隔符，因此请求体里的 JSON 不应包含空行。
func SplitRequests(text string) []SQLStatement {
	var out []SQLStatement
	start, end := -1, -1
	for i := 0; i < len(text); {
		lineEnd := len(text)
		if nl := strings.IndexByte(text[i:], '\n'); nl >= 0 {
			lineEnd = i + nl
		}
		line := strings.TrimSuffix(text[i:lineEnd], "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			if start >= 0 {
				out = append(out, SQLStatement{Start: start, End: end})
				start, end = -1, -1
			}
		} else {
			lead := len(line) - len(strings.TrimLeft(line, " \t"))
			if start < 0 {
				start = i + lead
			}
			end = i + lead + len(trimmed)
		}
		i = lineEnd + 1
	}
	if start >= 0 {
		out = append(out, SQLStatement{Start: start, End: end})
	}
	return out
}

// RequestAt 返回光标所在的请求区间；光标落在请求间空行上时取前一条
// （没有前一条则取后一条），与 StatementAt / CommandAt 的行为一致。
func RequestAt(text string, offset int) (SQLStatement, bool) {
	reqs := SplitRequests(text)
	if len(reqs) == 0 {
		return SQLStatement{}, false
	}
	if offset < 0 {
		offset = 0
	}
	for _, s := range reqs {
		if offset >= s.Start && offset <= s.End {
			return s, true
		}
	}
	var prev SQLStatement
	found := false
	for _, s := range reqs {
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
