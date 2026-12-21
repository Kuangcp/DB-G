package ui

import (
	"fmt"
	"slices"
	"strconv"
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
	size := a.resultFontSize()
	if a.grid.widthsSize != size {
		a.grid.widthsSize = size
		a.grid.widthsFor = nil
		a.grid.keepWidths = false
	}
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
	a.grid.widths = resultWidths(r, resultCharWidth(size))
	return a.grid.widths
}

// resultFontSize 返回结果区的实际字号：单独设置优先，否则跟随界面字号。
func (a *root) resultFontSize() float32 {
	if size := float32(a.settings.FontPrefs.Result.Size); size > 0 {
		return size
	}
	if a.themeFontSize > 0 {
		return a.themeFontSize
	}
	return resultFontFallback
}

// resultCharWidth 估算结果区半角字符的宽度：等宽字体通常约 0.6em，
// 取 0.7em 留出字体/缩放差异的余量，避免 LONG、日期时间这类定宽文本被省略。
func resultCharWidth(fontSize float32) float32 {
	if fontSize <= 0 {
		fontSize = resultFontFallback
	}
	return max(charWidth, fontSize*cellCharEm)
}

// resultWidths 按表头与每一行渲染后的文本量出各列宽度。
// 行优先扫描（同一行的值在内存里相邻），达到上限的列立即跳过不再计数；
// 一列是否封顶与原列优先扫描结果完全一致。
func resultWidths(r *engine.QueryResult, charW float32) []float32 {
	n := len(r.Columns)
	out := make([]float32, n)
	units := make([]int, n)
	capped := make([]bool, n)
	open := 0
	for i, name := range r.Columns {
		u := displayWidth(name)
		units[i] = u
		if columnWidthFor(u, charW) >= maxColumnWidth {
			capped[i] = true
			out[i] = maxColumnWidth
		} else {
			open++
		}
	}
	if open == 0 {
		return out
	}
	for _, row := range r.Rows {
		limit := len(row)
		if limit > n {
			limit = n
		}
		for i := range limit {
			if capped[i] {
				continue
			}
			if u := cellDisplayUnits(row[i], 128); u > units[i] {
				units[i] = u
				if columnWidthFor(u, charW) >= maxColumnWidth {
					capped[i] = true
					open--
				}
			}
		}
		if open == 0 {
			break
		}
	}
	for i := range n {
		if capped[i] {
			out[i] = maxColumnWidth
		} else {
			out[i] = columnWidthFor(units[i], charW)
		}
	}
	return out
}

func columnWidthFor(units int, charW float32) float32 {
	if charW <= 0 {
		charW = charWidth
	}
	w := float32(units)*charW + cellPad
	return min(max(w, minColumnWidth), maxColumnWidth)
}

// cellDisplayUnits 等价于 displayWidth(cutRunes(cellTextDisplay(v), maxRunes))，
// 但不为截断分配中间字符串；字符串列直接扫原串，数字/布尔/时间等常见类型
// 直接算 ASCII 宽度，避免 resultWidths 首屏测量逐格走 fmt.Sprint/time.Format。
func cellDisplayUnits(v any, maxRunes int) int {
	switch t := v.(type) {
	case string:
		return cappedWidth(t, maxRunes)
	case nil:
		return asciiCappedLen(4, maxRunes) // "NULL"
	case bool:
		if t {
			return asciiCappedLen(4, maxRunes) // true
		}
		return asciiCappedLen(5, maxRunes) // false
	case int:
		return intUnits(int64(t), maxRunes)
	case int8:
		return intUnits(int64(t), maxRunes)
	case int16:
		return intUnits(int64(t), maxRunes)
	case int32:
		return intUnits(int64(t), maxRunes)
	case int64:
		return intUnits(t, maxRunes)
	case uint:
		return uintUnits(uint64(t), maxRunes)
	case uint8:
		return uintUnits(uint64(t), maxRunes)
	case uint16:
		return uintUnits(uint64(t), maxRunes)
	case uint32:
		return uintUnits(uint64(t), maxRunes)
	case uint64:
		return uintUnits(t, maxRunes)
	case float32:
		return floatUnits(float64(t), 32, maxRunes)
	case float64:
		return floatUnits(t, 64, maxRunes)
	case time.Time:
		// 表格里 time.Time 默认按日期时间渲染："2006-01-02 15:04:05"，
		// 有毫秒补 4 个字符；常规年份宽度固定，异常年份回退格式化。
		if y := t.Year(); y >= 0 && y <= 9999 {
			if t.Nanosecond()/int(time.Millisecond) != 0 {
				return asciiCappedLen(23, maxRunes)
			}
			return asciiCappedLen(19, maxRunes)
		}
		return cappedWidth(cellTextDisplay(t), maxRunes)
	default:
		return cappedWidth(cellTextDisplay(v), maxRunes)
	}
}

func intUnits(v int64, maxRunes int) int {
	var buf [24]byte
	return asciiCappedLen(len(strconv.AppendInt(buf[:0], v, 10)), maxRunes)
}

func uintUnits(v uint64, maxRunes int) int {
	var buf [24]byte
	return asciiCappedLen(len(strconv.AppendUint(buf[:0], v, 10)), maxRunes)
}

func floatUnits(v float64, bitsize, maxRunes int) int {
	var buf [32]byte
	return asciiCappedLen(len(strconv.AppendFloat(buf[:0], v, 'g', -1, bitsize)), maxRunes)
}

// asciiCappedLen 把纯可打印 ASCII 文本的字符数换算成截断后的显示宽度。
func asciiCappedLen(n, maxRunes int) int {
	if n > maxRunes {
		return maxRunes + runeWidth('…')
	}
	return n
}

func cappedWidth(s string, maxRunes int) int {
	units, i := 0, 0
	for n := 0; n < maxRunes && i < len(s); n++ {
		if b := s[i]; b < utf8.RuneSelf {
			// ASCII 快速路径：可打印字符宽度 1，控制字符宽度 0（跳过 runeWidth 调用）。
			if b >= 0x20 && b != 0x7f {
				units++
			}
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
