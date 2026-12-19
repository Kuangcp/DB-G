package ui

import (
	"sort"
	"strconv"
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
type resultViewKey struct {
	result *engine.QueryResult
	rows   int
	rev    uint64
}

type resultView struct {
	sorts   []resultSort
	filters map[int]string
	quick   string
	order   []int
	key     resultViewKey
	rev     uint64 // 排序/过滤条件修订号；命中缓存只比较它，不再全表重扫

	// 上一轮过滤的命中集合（按行号升序、未排序）：快速过滤输入追加字符时
	// 只需在前一次命中集合里继续过滤，不必每次按键都扫全表。
	matched        []int
	matchedResult  *engine.QueryResult
	matchedRows    int
	matchedQuick   string
	matchedFilters map[int]string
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
	v.touch()
}

// setSortOrders 按表头点击产生的列名排序更新视图；未知列忽略。
func (v *resultView) setSortOrders(r *engine.QueryResult, orders []my.SortOrder) {
	if r == nil {
		v.sorts = nil
		v.touch()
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
	v.touch()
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

func normalizeQuickFilter(text string) string {
	return strings.ToLower(strings.TrimSpace(text))
}

func (v *resultView) setQuickFilter(text string) {
	v.quick = normalizeQuickFilter(text)
	v.touch() // 过滤命中集合可继续用于前缀延长，不能清掉
}

func (v *resultView) setFilter(col int, text string) {
	text = strings.ToLower(strings.TrimSpace(text))
	if text == "" {
		delete(v.filters, col)
	} else {
		v.filters[col] = text
	}
	v.invalidate()
}

func (v *resultView) clearFilter(col int) {
	delete(v.filters, col)
	v.invalidate()
}

func (v *resultView) clear() {
	v.sorts, v.quick = nil, ""
	v.filters = map[int]string{}
	v.invalidate()
}

// touch 只递增条件修订号，让 apply 重新计算顺序，但保留可复用的过滤命中集合。
func (v *resultView) touch() { v.rev++ }

// invalidate 丢弃 apply 的全部缓存（含过滤命中集合）；
// 过滤条件或结果行被替换（翻页）时必须调用。
func (v *resultView) invalidate() {
	v.rev++
	v.matched = nil
	v.matchedResult = nil
	v.matchedRows = 0
	v.matchedQuick = ""
	v.matchedFilters = nil
}

func cloneFilters(filters map[int]string) map[int]string {
	out := make(map[int]string, len(filters))
	for k, val := range filters {
		out[k] = val
	}
	return out
}

func equalFilters(a, b map[int]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, val := range a {
		if b[k] != val {
			return false
		}
	}
	return true
}

// apply 返回要显示的结果行下标：先过滤，再按排序列排序（NULL 最后）。
func (v *resultView) apply(r *engine.QueryResult) []int {
	if r == nil {
		v.order = nil
		return nil
	}
	key := resultViewKey{result: r, rows: len(r.Rows), rev: v.rev}
	if key == v.key {
		return v.order
	}
	sameFilters := v.matchedResult == r && v.matchedRows == len(r.Rows) &&
		v.matchedFilters != nil && equalFilters(v.filters, v.matchedFilters)
	res := computeResultOrder(filterOrderInput{
		rows:        r.Rows,
		filters:     v.filters,
		quick:       v.quick,
		sorts:       validSorts(v.sorts, len(r.Columns)),
		prevMatched: v.matched,
		prevQuick:   v.matchedQuick,
		sameFilters: sameFilters,
	}, nil)
	v.installOrder(r, res.matched, res.order)
	v.key = key
	return v.order
}

// installOrder 记录过滤命中集合与最终显示顺序；调用方负责推进 v.rev
// （同步 apply 用当前 rev，异步安装先更新 quick 再装结果）。
func (v *resultView) installOrder(r *engine.QueryResult, matched, order []int) {
	v.matched = matched
	v.matchedResult = r
	v.matchedRows = len(r.Rows)
	v.matchedQuick = v.quick
	v.matchedFilters = cloneFilters(v.filters)
	v.order = order
	v.key = resultViewKey{result: r, rows: len(r.Rows), rev: v.rev}
}

// installComputedQuick 安装后台算好的快速过滤结果：先切到新过滤词并推进
// 修订号，再把预计算顺序写入缓存，使随后 syncGridTable 的 apply 命中缓存。
func (v *resultView) installComputedQuick(r *engine.QueryResult, quick string, matched, order []int) {
	v.quick = quick
	v.touch()
	v.installOrder(r, matched, order)
}

func validSorts(sorts []resultSort, cols int) []resultSort {
	valid := sorts[:0:0]
	for _, s := range sorts {
		if s.col >= 0 && s.col < cols {
			valid = append(valid, s)
		}
	}
	return valid
}

// sortCell 是排序前按列预计算的值，避免 O(N log N) 次比较里反复
// cellString/asFloat（尤其 []byte、time.Time 每次都会重新格式化）。
// kind: 0 NULL, 1 number, 2 text；数字也存好文本，与文本混排时直接用。
type sortCell struct {
	kind uint8
	num  float64
	text string
}

func makeSortCell(v any) sortCell {
	if v == nil {
		return sortCell{}
	}
	if f, ok := asFloat(v); ok {
		return sortCell{kind: 1, num: f, text: cellString(v)}
	}
	if s, ok := v.(string); ok {
		return sortCell{kind: 2, text: s}
	}
	return sortCell{kind: 2, text: cellString(v)}
}

func compareSortCells(a, b sortCell) int {
	if a.kind == 1 && b.kind == 1 {
		switch {
		case a.num < b.num:
			return -1
		case a.num > b.num:
			return 1
		default:
			return 0
		}
	}
	return strings.Compare(a.text, b.text)
}

// sortColumnPlan 按列决定排序方式：数字/字符串列直接比较（没有额外分配）；
// []byte、time.Time 等每次 cellString 都要格式化的列在第一次真正比较到它时
// 预计算一次 key，把 O(N log N) 次格式化降为 O(N)。惰性准备也让主键已唯一
// 时的次级列完全不做工作。
type sortColumnPlan struct {
	by    resultSort
	state uint8 // 0 未检查，1 直接比较，2 已预计算
	keys  []sortCell
}

func (p *sortColumnPlan) prepare(rows [][]any, out []int) {
	if p.state != 0 {
		return
	}
	for _, ri := range out {
		if !cheapSortValue(cellAt(rows[ri], p.by.col)) {
			p.keys = make([]sortCell, len(out))
			for i, ri := range out {
				p.keys[i] = makeSortCell(cellAt(rows[ri], p.by.col))
			}
			p.state = 2
			return
		}
	}
	p.state = 1
}

func cheapSortValue(v any) bool {
	if v == nil {
		return true
	}
	if _, ok := v.(string); ok {
		return true
	}
	_, ok := asFloat(v)
	return ok
}

// sortResultRows 返回稳定多列排序后的新切片（不修改 out），NULL 无论升降序都排最后。
// cancel 非 nil 时每批比较检查一次取消，过期的后台任务会尽快退化返回。
func sortResultRows(rows [][]any, out []int, sorts []resultSort, cancel func() bool) []int {
	plans := make([]sortColumnPlan, len(sorts))
	for i, s := range sorts {
		plans[i].by = s
	}
	idx := make([]int, len(out))
	for i := range idx {
		idx[i] = i
	}
	calls := 0
	canceled := false
	sort.SliceStable(idx, func(a, b int) bool {
		if cancel != nil {
			calls++
			if calls&255 == 0 && cancel() {
				canceled = true
			}
			if canceled {
				return false
			}
		}
		ai, bi := idx[a], idx[b]
		for pi := range plans {
			p := &plans[pi]
			p.prepare(rows, out)
			if p.state == 2 {
				av, bv := p.keys[ai], p.keys[bi]
				if av.kind == 0 || bv.kind == 0 {
					if av.kind == 0 && bv.kind == 0 {
						continue
					}
					return av.kind != 0
				}
				c := compareSortCells(av, bv)
				if c == 0 {
					continue
				}
				if p.by.desc {
					c = -c
				}
				return c < 0
			}
			av, bv := cellAt(rows[out[ai]], p.by.col), cellAt(rows[out[bi]], p.by.col)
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
			if p.by.desc {
				c = -c
			}
			return c < 0
		}
		return false
	})
	if canceled || (cancel != nil && cancel()) {
		return nil
	}
	sorted := make([]int, len(out))
	for i, at := range idx {
		sorted[i] = out[at]
	}
	return sorted
}

// matchesFilters 同时应用每列过滤与跨所有列的快速过滤。
func matchesFilters(row []any, filters map[int]string, quick string) bool {
	for col, want := range filters {
		if !cellMatches(cellAt(row, col), want) {
			return false
		}
	}
	if quick != "" {
		hit := false
		for _, cell := range row {
			if cellMatches(cell, quick) {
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

// cellMatches 判断单元格文本的小写形式是否包含已小写的 needle。
// 常见扁平类型走零分配路径；其余类型回退到 cellString，保证与复制文本一致。
func cellMatches(v any, lowerNeedle string) bool {
	switch t := v.(type) {
	case nil:
		return strings.Contains("null", lowerNeedle)
	case string:
		return containsLower(t, lowerNeedle)
	case bool:
		if t {
			return strings.Contains("true", lowerNeedle)
		}
		return strings.Contains("false", lowerNeedle)
	case int:
		return intContains(int64(t), lowerNeedle)
	case int8:
		return intContains(int64(t), lowerNeedle)
	case int16:
		return intContains(int64(t), lowerNeedle)
	case int32:
		return intContains(int64(t), lowerNeedle)
	case int64:
		return intContains(t, lowerNeedle)
	case uint:
		return uintContains(uint64(t), lowerNeedle)
	case uint8:
		return uintContains(uint64(t), lowerNeedle)
	case uint16:
		return uintContains(uint64(t), lowerNeedle)
	case uint32:
		return uintContains(uint64(t), lowerNeedle)
	case uint64:
		return uintContains(t, lowerNeedle)
	default:
		return containsLower(cellString(v), lowerNeedle)
	}
}

func intContains(v int64, needle string) bool {
	var buf [24]byte
	return bytesContainsString(strconv.AppendInt(buf[:0], v, 10), needle)
}

func uintContains(v uint64, needle string) bool {
	var buf [24]byte
	return bytesContainsString(strconv.AppendUint(buf[:0], v, 10), needle)
}

func bytesContainsString(b []byte, needle string) bool {
	n := len(needle)
	if n == 0 {
		return true
	}
	if n > len(b) {
		return false
	}
	for i := range len(b) - n + 1 {
		if b[i] != needle[0] {
			continue
		}
		j := 1
		for ; j < n; j++ {
			if b[i+j] != needle[j] {
				break
			}
		}
		if j == n {
			return true
		}
	}
	return false
}

// containsLower 判断 s 的小写形式是否包含已小写的 needle。
// 纯 ASCII 文本做无分配的折叠查找；含非 ASCII 字节时回退 ToLower，
// 保持 Kelvin 符号/土耳其 İ 等 Unicode 大小写映射语义与旧实现一致。
func containsLower(s, lowerNeedle string) bool {
	if lowerNeedle == "" {
		return true
	}
	if strings.Contains(s, lowerNeedle) {
		return true
	}
	if isASCIIString(lowerNeedle) {
		if hit, ok := containsASCIIFold(s, lowerNeedle); ok {
			return hit
		}
	}
	return strings.Contains(strings.ToLower(s), lowerNeedle)
}

func isASCIIString(s string) bool {
	for i := range len(s) {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// containsASCIIFold 在纯 ASCII 的 s 上做大小写不敏感包含查找；
// ok=false 表示 s 含非 ASCII 字节，需要交给 ToLower 处理。
func containsASCIIFold(s, lowerNeedle string) (hit, ok bool) {
	n := len(lowerNeedle)
	for i := range len(s) {
		c := s[i]
		if c >= 0x80 {
			return false, false
		}
		if i+n > len(s) {
			continue
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerNeedle[0] {
			continue
		}
		matched := true
		for j := 1; j < n; j++ {
			sc := s[i+j]
			if sc >= 0x80 {
				return false, false
			}
			if sc >= 'A' && sc <= 'Z' {
				sc += 'a' - 'A'
			}
			if sc != lowerNeedle[j] {
				matched = false
				break
			}
		}
		if matched {
			return true, true
		}
	}
	return false, true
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
