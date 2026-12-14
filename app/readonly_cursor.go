package app

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
)

// QueryCursor 是 run_query/fetch_more 的续页游标；只包含只读查询与偏移。
type QueryCursor struct {
	Connection string `json:"c,omitempty"`
	SQL        string `json:"q"`
	Offset     int    `json:"o"`
}

// EncodeQueryCursor 把续页游标编码成可回传的短字符串。
func EncodeQueryCursor(c QueryCursor) string {
	data, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(data)
}

// DecodeQueryCursor 解码 fetch_more 的游标。
func DecodeQueryCursor(raw string) (QueryCursor, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return QueryCursor{}, errors.New("cursor is required")
	}
	data, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return QueryCursor{}, errors.New("invalid query cursor")
	}
	var c QueryCursor
	if err := json.Unmarshal(data, &c); err != nil || strings.TrimSpace(c.SQL) == "" || c.Offset < 0 {
		return QueryCursor{}, errors.New("invalid query cursor")
	}
	return c, nil
}
