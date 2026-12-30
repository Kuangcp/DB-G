package ui

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"db-g/engine"
)

func TestResultWidthsFollowValues(t *testing.T) {
	r := resultWith([]string{"id", "name", "memo"},
		[]any{int64(1), "短", strings.Repeat("长", 200)},
		[]any{int64(2), "一个比较长的名字", ""},
	)
	w := resultWidths(r, charWidth)
	if len(w) != 3 {
		t.Fatalf("widths len = %d", len(w))
	}
	if w[0] != minColumnWidth {
		t.Fatalf("id column must fall back to the minimum: %v", w[0])
	}
	if w[1] <= minColumnWidth || w[1] >= maxColumnWidth {
		t.Fatalf("name column must fit its widest value: %v", w[1])
	}
	if w[2] != maxColumnWidth {
		t.Fatalf("memo column must be capped at the maximum: %v", w[2])
	}
	if w[1] >= w[2] {
		t.Fatalf("wide value must be wider than a short one: %v vs %v", w[1], w[2])
	}
}

func TestResultWidthsCountHeader(t *testing.T) {
	r := resultWith([]string{"一个很长的列标题名字"}, []any{"1"})
	w := resultWidths(r, charWidth)
	if w[0] <= minColumnWidth {
		t.Fatalf("header must widen the column: %v", w[0])
	}
}

func TestResultWidthsSeeRenderedTextNotByteCounts(t *testing.T) {
	// MySQL 的 TEXT 以 []byte 返回：宽度必须按渲染后的字符算，不是 "[N bytes]"。
	r := resultWith([]string{"t"}, []any{[]byte("abcdef")}, []any{[]byte("x")})
	w := resultWidths(r, charWidth)
	if want := float32(6*charWidth + cellPad); w[0] < want || w[0] > want+1 {
		t.Fatalf("text []byte width = %v, want ~%v", w[0], want)
	}
}

func TestResultWidthsCachedPerResult(t *testing.T) {
	a := newTestRoot()
	r := resultWith([]string{"c"}, []any{"v"})
	first := a.columnWidths(r)
	second := a.columnWidths(r)
	if &first[0] != &second[0] {
		t.Fatal("widths must be cached for the same result")
	}
	other := resultWith([]string{"c"}, []any{"a much longer value here"})
	if w := a.columnWidths(other); w[0] <= first[0] {
		t.Fatalf("new result must be measured again: %v vs %v", w[0], first[0])
	}
}

// 结果区字号变大后，LONG/bigint 的 19 位数字和日期时间必须整列放得下。
func TestResultWidthsFollowResultFont(t *testing.T) {
	a := newTestRoot()
	a.settings.FontPrefs.Result.Size = 15
	r := resultWith([]string{"created_at", "big"},
		[]any{time.Date(2026, 12, 15, 17, 45, 8, 0, time.UTC), int64(9_223_372_036_854_775_807)},
	)
	w := a.columnWidths(r)
	// 19 个半角字符在 15px 等宽字体下约 19×9 DIP；旧的固定 8 DIP/字符
	// 只留 152 DIP 文本宽，日期时间和 bigint 都会被省略成 …。
	need := float32(19*9 + cellPad)
	if w[0] < need || w[1] < need {
		t.Fatalf("datetime/bigint widths = %v, want >= %v", w[:2], need)
	}
}

// 改结果区字号要让缓存的列宽失效，否则表格仍按旧字号截断。
func TestResultWidthsInvalidateOnFontChange(t *testing.T) {
	a := newTestRoot()
	r := resultWith([]string{"v"}, []any{"2026-12-15 17:45:08"})
	a.settings.FontPrefs.Result.Size = 12
	small := a.columnWidths(r)[0]
	a.settings.FontPrefs.Result.Size = 18
	big := a.columnWidths(r)[0]
	if big <= small {
		t.Fatalf("widening the result font must widen columns: %v -> %v", small, big)
	}
}

func TestResultViewCacheInvalidation(t *testing.T) {
	r := resultWith([]string{"v"}, []any{"a"}, []any{"b"})
	v := newResultView()
	v.setQuickFilter("a")
	if got := v.apply(r); !slices.Equal(got, []int{0}) {
		t.Fatalf("initial filter: %v", got)
	}
	// 翻页会原地替换 r.Rows（长度可能不变）；invalidate 后必须重算缓存。
	r.Rows[0][0] = "z"
	r.Rows[1][0] = "a"
	v.invalidate()
	if got := v.apply(r); !slices.Equal(got, []int{1}) {
		t.Fatalf("after in-place row replacement: %v", got)
	}
	// 修改过滤条件自身也要失效缓存。
	v.setQuickFilter("z")
	if got := v.apply(r); len(got) != 1 || got[0] != 0 {
		t.Fatalf("after quick filter change: %v", got)
	}
}

func TestResultViewSortMixedTypes(t *testing.T) {
	r := resultWith([]string{"v"},
		[]any{int64(2)},
		[]any{"10"},
		[]any{nil},
		[]any{int64(1)},
		[]any{[]byte("3")},
		[]any{"2"},
		[]any{time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)},
	)
	reference := func(desc bool) []int {
		out := make([]int, len(r.Rows))
		for i := range out {
			out[i] = i
		}
		sort.SliceStable(out, func(a, b int) bool {
			av, bv := r.Rows[out[a]][0], r.Rows[out[b]][0]
			if av == nil || bv == nil {
				if av == nil && bv == nil {
					return false
				}
				return av != nil
			}
			c := compareCells(av, bv)
			if c == 0 {
				return false
			}
			if desc {
				c = -c
			}
			return c < 0
		})
		return out
	}
	v := newResultView()
	for _, desc := range []bool{false, true} {
		v.sortBy(r, 0, desc)
		got, want := v.apply(r), reference(desc)
		if !slices.Equal(got, want) {
			t.Fatalf("mixed sort desc=%v: got %v want %v", desc, got, want)
		}
		if got[len(got)-1] != 2 {
			t.Fatalf("desc=%v: NULL must stay last: %v", desc, got)
		}
	}
}

func TestGridRowsOnlyChangeForAffectedRows(t *testing.T) {
	a := newTestRoot()
	a.con.SetOutcome(&engine.QueryResult{
		IsQuery: true,
		Columns: []string{"id", "name"},
		Rows:    [][]any{{int64(1), "alice"}, {int64(2), "bob"}},
	}, "")
	tt := newRootTester(t, a, 1200, 800)
	for range 3 {
		tt.Frame()
	}
	a.syncGridTable()
	before := append([]gridRow(nil), a.grid.rowsBuf...)
	made := tt.Stats().Made
	// 无变化的同步不应通知行信号，也不能重挂任何行。
	a.syncGridTable()
	tt.Frame()
	if got := tt.Stats().Made; got != made {
		t.Fatalf("no-op sync rebuilt rows: nodes %d -> %d", made, got)
	}
	// 只改第一行的某格：只有该行的 row 结构变化，第二行保持相等。
	a.editSet().SetCell(0, 1, "alice2")
	a.resultChanged()
	tt.Frame()
	after := append([]gridRow(nil), a.grid.rowsBuf...)
	if after[0] == before[0] {
		t.Fatalf("edited row must get a new revision: %+v", after[0])
	}
	if after[1] != before[1] {
		t.Fatalf("untouched row must keep its row identity: before=%+v after=%+v", before[1], after[1])
	}
	if !tt.HasText("alice2") {
		t.Fatalf("edited cell not rendered: %q", tt.Texts())
	}
	// 整表清空改动会推进 epoch，所有行都应刷新。
	a.editSet().Clear()
	a.resultChanged()
	tt.Frame()
	cleared := a.grid.rowsBuf
	for i := range cleared {
		if cleared[i].Epoch == after[i].Epoch {
			t.Fatalf("row %d epoch did not change on Clear: %+v", i, cleared[i])
		}
	}
}

func TestResultViewQuickFilterPrefixReuse(t *testing.T) {
	r := resultWith([]string{"v"},
		[]any{"abc"}, []any{"xab"}, []any{"Abc"}, []any{"zzz"}, []any{nil}, []any{int64(123)},
	)
	reference := func(quick string) []int {
		w := newResultView()
		w.setQuickFilter(quick)
		return w.apply(r)
	}
	v := newResultView()
	for _, q := range []string{"a", "ab", "abc", "ab", "a", "12", "123", "zz", ""} {
		v.setQuickFilter(q)
		got := v.apply(r)
		want := reference(q)
		if !slices.Equal(got, want) {
			t.Fatalf("quick filter %q: got %v want %v", q, got, want)
		}
	}
	// 排序变化可以复用快速过滤命中集合，且不破坏后续前缀延长。
	v.setQuickFilter("a")
	if got := v.apply(r); len(got) != 3 {
		t.Fatalf("filter a: %v", got)
	}
	v.sortBy(r, 0, true)
	if got := v.apply(r); len(got) != 3 {
		t.Fatalf("filtered+sorted: %v", got)
	}
	v.setQuickFilter("ab")
	wantSorted := []int{1, 0, 2} // 快速过滤沿用当前降序排序
	if got := v.apply(r); !slices.Equal(got, wantSorted) {
		t.Fatalf("prefix after sort: got %v want %v", got, wantSorted)
	}
}

func TestFilterMatchesLegacyLowercaseSemantics(t *testing.T) {
	cases := []struct {
		s, needle string
	}{
		{"hello world", "lo w"},
		{"HELLO", "hello"},
		{"Value-123", "value"},
		{"abc", "zzz"},
		{"", "a"},
		{"Kelvin", "k"}, // Kelvin 符号小写映射到 ASCII k
		{"İstanbul", "i"},
		{"中文Abc", "abc"},
		{"line\nbreak", "e\nb"},
	}
	for _, c := range cases {
		want := strings.Contains(strings.ToLower(c.s), c.needle)
		if got := containsLower(c.s, c.needle); got != want {
			t.Errorf("containsLower(%q, %q) = %v, want %v", c.s, c.needle, got, want)
		}
	}
	// 过滤常见类型与旧 cellString+ToLower 结果一致。
	row := []any{nil, int64(-42), uint(7), true, false, "Alice", []byte("Bob"), 3.5}
	needles := []string{"null", "-4", "7", "true", "false", "ali", "bo", "3.5", "zz"}
	for _, needle := range needles {
		want := false
		for _, cell := range row {
			if strings.Contains(strings.ToLower(cellString(cell)), needle) {
				want = true
				break
			}
		}
		if got := matchesFilters(row, nil, needle); got != want {
			t.Fatalf("quick filter %q = %v, want %v", needle, got, want)
		}
	}
}

func TestResultGridVirtualizesWideColumns(t *testing.T) {
	a := newTestRoot()
	cols := make([]string, 40)
	row := make([]any, 40)
	for i := range cols {
		cols[i] = fmt.Sprintf("column_%02d", i)
		row[i] = fmt.Sprintf("v%02d", i)
	}
	a.con.SetOutcome(&engine.QueryResult{IsQuery: true, Columns: cols, Rows: [][]any{row}}, "")
	tt := newRootTester(t, a, 1200, 800)
	for range 3 {
		tt.Frame()
	}
	if tt.HasText("v39") {
		t.Fatal("far column cell must not be built before horizontal scroll")
	}
	cell, ok := tt.Find("v00")
	if !ok {
		t.Fatalf("first cell missing: %q", tt.Texts())
	}
	tt.Scroll(cell.X+5, cell.Y+2, 5000, 0)
	for range 3 {
		tt.Frame()
	}
	if !tt.HasText("v39") {
		t.Fatalf("far column cell must appear after horizontal scroll: %q", tt.Texts())
	}
}

func TestResultWidthsMatchReference(t *testing.T) {
	ref := func(r *engine.QueryResult) []float32 {
		out := make([]float32, len(r.Columns))
		for i := range r.Columns {
			units := displayWidth(r.Columns[i])
			for _, row := range r.Rows {
				if i >= len(row) {
					continue
				}
				if u := displayWidth(cutRunes(cellTextDisplay(row[i]), 128)); u > units {
					units = u
				}
			}
			w := float32(units*charWidth + cellPad)
			out[i] = min(max(w, minColumnWidth), maxColumnWidth)
		}
		return out
	}
	cases := []*engine.QueryResult{
		resultWith([]string{"id", "name"}, []any{int64(1), "短"}, []any{int64(2), "一个比较长的名字"}),
		resultWith([]string{"memo"}, []any{strings.Repeat("长", 200)}, []any{strings.Repeat("x", 1000)}),
		resultWith([]string{"wideheader" + strings.Repeat("h", 300)}, []any{"x"}),
		resultWith([]string{"b"}, []any{[]byte("abcdef")}, []any{[]byte{0xff, 0xfe}}, []any{nil}),
		resultWith([]string{""}, []any{""}, []any{""}),
		resultWith([]string{"emoji"}, []any{strings.Repeat("😀", 130)}),
		resultWith([]string{"multi"}, []any{"短", ""}, []any{"一个比较长的名字", strings.Repeat("z", 140)}),
		resultWith([]string{"numbers", "u", "f"},
			[]any{int64(-9223372036854775808), uint64(18446744073709551615), 1.5},
			[]any{int64(7), uint64(0), float64(1e20)},
			[]any{int(-12), uint8(255), float32(0.125)}),
		resultWith([]string{"bool", "nil", "ctrl"},
			[]any{true, nil, "a\tb\x00c"},
			[]any{false, nil, "a\x7fb"},
			[]any{true, nil, "a\x01b"}),
		resultWith([]string{"t", "tmillis", "told"},
			[]any{
				time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
				time.Date(2026, 1, 2, 3, 4, 5, 123_000_000, time.UTC),
				time.Date(12345, 1, 2, 3, 4, 5, 0, time.UTC),
			}),
	}
	for ci, r := range cases {
		got, want := resultWidths(r, charWidth), ref(r)
		if !slices.Equal(got, want) {
			t.Fatalf("case %d widths = %v, want %v", ci, got, want)
		}
	}
}
