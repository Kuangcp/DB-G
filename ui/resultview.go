package ui

import (
	"fmt"
	"sort"
	"strings"

	my "github.com/egoist/mygo/ui"

	"db-g/engine"
)

// resultSort 是一级客户端排序：col 是结果列下标，desc 为降序。
type resultSort struct {
	col  int
	desc bool
}

// resultView 是结果区的纯视图状态：多列排序、每列过滤与全局快速过滤（不重跑 SQL）。
type resultView struct {
	sorts   []resultSort
	filters map[int]string
	quick   string
	order   []int
	key     string
}

func newResultView() *resultView {
	return &resultView{filters: map[int]string{}}
}

// sortBy 把排序设为单列 col；col < 0 清空排序。
func (v *resultView) sortBy(r *engine.QueryResult, col int, desc bool) {
	if r == nil || col < 0 || col >= len(r.Columns) {
		v.sorts = nil
	} else {
		v.sorts = []resultSort{{col: col, desc: desc}}
	}
	v.key = ""
}

// setSortOrders 按表头点击产生的列名排序更新视图；未知列忽略。
func (v *resultView) setSortOrders(r *engine.QueryResult, orders []my.SortOrder) {
	if r == nil {
		v.sorts = nil
		v.key = ""
		return
	}
	sorts := make([]resultSort, 0, len(orders))
	for _, o := range orders {
		for i, name := range r.Columns {
			if name == o.Column {
				sorts = append(sorts, resultSort{col: i, desc: o.Descending})
				break
			}
		}
	}
	v.sorts = sorts
	v.key = ""
}

// sortOrders 返回当前排序对应的表头排序信号值。
func (v *resultView) sortOrders(r *engine.QueryResult) []my.SortOrder {
	if r == nil || len(v.sorts) == 0 {
		return nil
	}
	out := make([]my.SortOrder, 0, len(v.sorts))
	for _, s := range v.sorts {
		if s.col < 0 || s.col >= len(r.Columns) {
			continue
		}
		out = append(out, my.SortOrder{Column: r.Columns[s.col], Descending: s.desc})
	}
	return out
}

func (v *resultView) setQuickFilter(text string) {
	v.quick = strings.ToLower(strings.TrimSpace(text))
	v.key = ""
}

func (v *resultView) setFilter(col int, text string) {
	text = strings.ToLower(strings.TrimSpace(text))
	if text == "" {
		delete(v.filters, col)
	} else {
		v.filters[col] = text
	}
	v.key = ""
}

func (v *resultView) clearFilter(col int) {
	delete(v.filters, col)
	v.key = ""
}

func (v *resultView) clear() {
	v.sorts, v.quick, v.key = nil, "", ""
	v.filters = map[int]string{}
}

// apply 返回要显示的结果行下标：先过滤，再按排序列排序（NULL 最后）。
func (v *resultView) apply(r *engine.QueryResult) []int {
	if r == nil {
		v.order = nil
		return nil
	}
	key := fmt.Sprintf("%p|%d|%v|%q|%v", r, len(r.Rows), v.sorts, v.quick, v.filters)
	if key == v.key && len(v.order) == countVisible(r, v.filters, v.quick) {
		return v.order
	}
	out := make([]int, 0, len(r.Rows))
	for i, row := range r.Rows {
		if matchesFilters(row, v.filters, v.quick) {
			out = append(out, i)
		}
	}
	if len(v.sorts) > 0 && len(out) > 1 {
		sorts := v.sorts
		sort.SliceStable(out, func(a, b int) bool {
			ra, rb := r.Rows[out[a]], r.Rows[out[b]]
			for _, s := range sorts {
				if s.col < 0 || s.col >= len(r.Columns) {
					continue
				}
				av, bv := cellAt(ra, s.col), cellAt(rb, s.col)
				// NULL 无论升降序都排在最后（与常见数据库客户端一致）。
				if av == nil || bv == nil {
					if av == nil && bv == nil {
						continue
					}
					return av != nil
				}
				c := compareCells(av, bv)
				if c == 0 {
					continue
				}
				if s.desc {
					c = -c
				}
				return c < 0
			}
			return false
		})
	}
	v.order, v.key = out, key
	return out
}

func countVisible(r *engine.QueryResult, filters map[int]string, quick string) int {
	n := 0
	for _, row := range r.Rows {
		if matchesFilters(row, filters, quick) {
			n++
		}
	}
	return n
}

// matchesFilters 同时应用每列过滤与跨所有列的快速过滤。
func matchesFilters(row []any, filters map[int]string, quick string) bool {
	for col, want := range filters {
		got := strings.ToLower(cellString(cellAt(row, col)))
		if !strings.Contains(got, want) {
			return false
		}
	}
	if quick != "" {
		hit := false
		for _, cell := range row {
			if strings.Contains(strings.ToLower(cellString(cell)), quick) {
				hit = true
				break
			}
		}
		if !hit {
			return false
		}
	}
	return true
}

func cellAt(row []any, col int) any {
	if col < 0 || col >= len(row) {
		return nil
	}
	return row[col]
}

// compareCells 比较两个单元格：NULL 最后；数字按值；其它按文本。
func compareCells(a, b any) int {
	aNil, bNil := a == nil, b == nil
	switch {
	case aNil && bNil:
		return 0
	case aNil:
		return 1
	case bNil:
		return -1
	}
	if af, aok := asFloat(a); aok {
		if bf, bok := asFloat(b); bok {
			switch {
			case af < bf:
				return -1
			case af > bf:
				return 1
			default:
				return 0
			}
		}
	}
	return strings.Compare(cellString(a), cellString(b))
}

func asFloat(v any) (float64, bool) {
	switch t := v.(type) {
	case int:
		return float64(t), true
	case int8:
		return float64(t), true
	case int16:
		return float64(t), true
	case int32:
		return float64(t), true
	case int64:
		return float64(t), true
	case uint:
		return float64(t), true
	case uint8:
		return float64(t), true
	case uint16:
		return float64(t), true
	case uint32:
		return float64(t), true
	case uint64:
		return float64(t), true
	case float32:
		return float64(t), true
	case float64:
		return t, true
	}
	return 0, false
}
