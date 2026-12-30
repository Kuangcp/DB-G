package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
)

func splitResourceID(id string) (string, string, error) {
	kind, name, ok := strings.Cut(id, ":")
	if !ok || name == "" || (kind != "index" && kind != "alias") {
		return "", "", errors.New("invalid resource id")
	}
	return kind, name, nil
}

func escapePath(s string) string {
	parts := strings.Split(s, ",")
	for i, part := range parts {
		part = url.PathEscape(part)
		part = strings.ReplaceAll(part, "%2A", "*")
		parts[i] = part
	}
	return strings.Join(parts, ",")
}

func isHTTPStatus(err error, status int) bool {
	var he *esHTTPError
	return errors.As(err, &he) && he.Status == status
}

func rawString(raw []byte) string {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return strings.Trim(string(raw), `"`)
}

func rawInt64(raw []byte) int64 {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return 0
	}
	var n int64
	if err := json.Unmarshal(raw, &n); err == nil {
		return n
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		n, _ = strconv.ParseInt(s, 10, 64)
		return n
	}
	return 0
}
