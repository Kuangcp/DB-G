package mcp

import (
	"encoding/base64"
	"encoding/json"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"db-g/engine"
)

const (
	defaultMaxRows = 100
	maxRowsLimit   = 200
	maxResultBytes = 32 << 10
	maxCellBytes   = 4 << 10
	maxTextBytes   = 16 << 10
)

type ResultColumn struct {
	Name string `json:"name"`
	Type string `json:"type,omitempty"`
}

type QueryOutput struct {
	Columns   []ResultColumn `json:"columns"`
	Rows      [][]any        `json:"rows"`
	RowCount  int            `json:"rowCount"`
	Truncated bool           `json:"truncated"`
	ElapsedMs int64          `json:"elapsedMs"`
}

func buildQueryOutput(res *engine.QueryResult, maxRows int, elapsed time.Duration) QueryOutput {
	if maxRows <= 0 {
		maxRows = defaultMaxRows
	}
	if maxRows > maxRowsLimit {
		maxRows = maxRowsLimit
	}
	out := QueryOutput{ElapsedMs: elapsed.Milliseconds()}
	if res == nil {
		return out
	}
	for i, name := range res.Columns {
		col := ResultColumn{Name: name}
		if i < len(res.ColumnTypes) {
			col.Type = res.ColumnTypes[i]
		}
		out.Columns = append(out.Columns, col)
	}
	bytes := 0
	for rowIndex, raw := range res.Rows {
		if rowIndex >= maxRows {
			out.Truncated = true
			break
		}
		row := make([]any, len(raw))
		for i, v := range raw {
			row[i] = normalizeValue(v)
		}
		encoded, err := json.Marshal(row)
		if err == nil {
			if bytes+len(encoded) > maxResultBytes {
				out.Truncated = true
				break
			}
			bytes += len(encoded)
		}
		out.Rows = append(out.Rows, row)
	}
	out.RowCount = len(out.Rows)
	if res.Truncated || res.HasMore {
		out.Truncated = true
	}
	return out
}

func normalizeValue(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		return truncateString(x, maxCellBytes)
	case []byte:
		if utf8.Valid(x) {
			return truncateString(string(x), maxCellBytes)
		}
		return map[string]string{"$base64": truncateString(base64.StdEncoding.EncodeToString(x), maxCellBytes)}
	case time.Time:
		return x.Format(time.RFC3339Nano)
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return floatString(x)
		}
		return x
	case float32:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return floatString(f)
		}
		return x
	default:
		return x
	}
}

func floatString(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "+Inf"
	default:
		return "-Inf"
	}
}

func truncateString(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

func resultText(res *engine.QueryResult, maxBytes int) (string, bool) {
	if res == nil {
		return "", false
	}
	var b strings.Builder
	for _, row := range res.Rows {
		for i, v := range row {
			if i > 0 {
				b.WriteByte('\t')
			}
			switch x := normalizeValue(v).(type) {
			case nil:
				b.WriteString("NULL")
			case string:
				b.WriteString(x)
			default:
				encoded, err := json.Marshal(x)
				if err != nil {
					b.WriteString("<?>")
				} else {
					b.Write(encoded)
				}
			}
		}
		b.WriteByte('\n')
		if b.Len() > maxBytes {
			return truncateString(b.String(), maxBytes), true
		}
	}
	return b.String(), false
}
