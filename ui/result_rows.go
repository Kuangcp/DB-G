package ui

import (
	"fmt"
	"slices"
	"time"
	"unicode/utf8"

	"db-g/app"

	"db-g/engine"
)

// dataCols 返回结果数据列的下标（0..n-1）。
func dataCols(r *engine.QueryResult) []int {
	out := make([]int, len(r.Columns))
	for i := range out {
		out[i] = i
	}
	return out
}

func cellText(v any) string {
	switch t := v.(type) {
	case nil:
		return "NULL"
	case []byte:
		// []byte 既可能是 MySQL 的 TEXT/VARCHAR（应渲染文本），也可能是真正的二进制
		// （BLOB）。合法 UTF-8 且无 NUL 时按文本渲染，否则给字节数摘要。
		if isTextBytes(t) {
			return string(t)
		}
		return fmt.Sprintf("[%d bytes]", len(t))
	case string:
		return t
	case time.Time:
		if text, ok := app.TimeTextFor("", "", t); ok {
			return text
		}
		return fmt.Sprint(t)
	default:
		return fmt.Sprint(t)
	}
}

// isTextBytes 判断字节串是否可以当文本显示：合法 UTF-8，且不含 NUL 等控制字符
// （制表/换行除外，它们由表格单行渲染处理）。
func isTextBytes(b []byte) bool {
	if len(b) == 0 {
		return true
	}
	if !utf8.Valid(b) {
		return false
	}
	for _, r := range string(b) {
		if r == 0 {
			return false
		}
		if r < 0x20 && r != '\t' && r != '\n' && r != '\r' {
			return false
		}
	}
	return true
}

func cutRunes(s string, n int) string {
	i := 0
	for k := 0; k < n; k++ {
		if i >= len(s) {
			return s
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
	}
	if i >= len(s) {
		return s
	}
	return s[:i] + "…"
}

// columnWidths 返回结果各列的宽度（按值自适应，带缓存：同一结果只量一次）。
// 刷新时沿用刷新前的宽度（列名一致才复用），避免刷新后列横向跳动。
func (a *root) columnWidths(r *engine.QueryResult) []float32 {
	if a.grid.widthsFor == r && len(a.grid.widths) == len(r.Columns) {
		return a.grid.widths
	}
	if a.grid.keepWidths && a.grid.widthsFor != nil && slices.Equal(a.grid.widthsCols, r.Columns) {
		a.grid.keepWidths = false
		a.grid.widthsFor = r
		return a.grid.widths
	}
	a.grid.keepWidths = false
	a.grid.widthsFor = r
	a.grid.widthsCols = append(a.grid.widthsCols[:0], r.Columns...)
	a.grid.widths = resultWidths(r)
	return a.grid.widths
}

// resultWidths 按表头与每一行渲染后的文本量出各列宽度。
// 达到上限的列立即停止扫描：再宽也不会改变截断后的列宽。
func resultWidths(r *engine.QueryResult) []float32 {
	out := make([]float32, len(r.Columns))
	for i := range r.Columns {
		units := displayWidth(r.Columns[i])
		if columnWidthFor(units) >= maxColumnWidth {
			out[i] = maxColumnWidth
			continue
		}
		capped := false
		for _, row := range r.Rows {
			if i >= len(row) {
				continue
			}
			if u := cellDisplayUnits(row[i], 128); u > units {
				units = u
				if columnWidthFor(units) >= maxColumnWidth {
					capped = true
					break
				}
			}
		}
		if capped {
			out[i] = maxColumnWidth
			continue
		}
		out[i] = columnWidthFor(units)
	}
	return out
}

func columnWidthFor(units int) float32 {
	w := float32(units*charWidth + cellPad)
	return min(max(w, minColumnWidth), maxColumnWidth)
}

// cellDisplayUnits 等价于 displayWidth(cutRunes(cellTextDisplay(v), maxRunes))，
// 但不为截断分配中间字符串；字符串列直接扫原串。
func cellDisplayUnits(v any, maxRunes int) int {
	if s, ok := v.(string); ok {
		return cappedWidth(s, maxRunes)
	}
	return cappedWidth(cellTextDisplay(v), maxRunes)
}

func cappedWidth(s string, maxRunes int) int {
	units, i := 0, 0
	for n := 0; n < maxRunes && i < len(s); n++ {
		if s[i] < utf8.RuneSelf {
			units += runeWidth(rune(s[i]))
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		units += runeWidth(r)
	}
	if i < len(s) {
		units += runeWidth('…') // cutRunes 截断时追加的省略号
	}
	return units
}

// displayWidth 估算字符串的显示宽度：半角 1 个单位，中日韩/全角 2 个单位。
func displayWidth(s string) int {
	n := 0
	for _, r := range s {
		n += runeWidth(r)
	}
	return n
}

func runeWidth(r rune) int {
	switch {
	case r == 0 || r == '\n' || r == '\r' || r == '\t':
		return 0
	case r < 0x20 || (r >= 0x7f && r < 0xa0):
		return 0
	case r >= 0x1100 && (r <= 0x115f || // Hangul Jamo
		(r >= 0x2e80 && r <= 0xa4cf && r != 0x303f) || // CJK 部首/假名/汉字
		(r >= 0xac00 && r <= 0xd7a3) || // Hangul 音节
		(r >= 0xf900 && r <= 0xfaff) || // CJK 兼容汉字
		(r >= 0xfe30 && r <= 0xfe6f) || // CJK 兼容形式
		(r >= 0xff00 && r <= 0xff60) || // 全角 ASCII
		(r >= 0xffe0 && r <= 0xffe6) ||
		(r >= 0x1f300 && r <= 0x1f9ff) || // emoji
		(r >= 0x20000 && r <= 0x3fffd)): // CJK 扩展
		return 2
	}
	return 1
}
