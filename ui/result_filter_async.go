package ui

import (
	"strings"

	"db-g/engine"
)

// 大结果快速过滤的后台阈值（测试可覆盖）。低于阈值的同步计算更快，
// 不给用户引入任何异步延迟；超过后放到后台避免按键阻塞 UI 线程。
var (
	asyncFilterMinRows  = 50_000
	asyncFilterMinCells = 300_000
)

// filterOrderInput 是结果过滤+排序的纯输入：只含不可变行切片与配置快照，
// worker 不接触 root/resultView，也不读取会变化的 result.Rows 字段。
type filterOrderInput struct {
	rows        [][]any
	filters     map[int]string
	quick       string
	sorts       []resultSort
	prevMatched []int
	prevQuick   string
	sameFilters bool
}

type filterOrderResult struct {
	matched  []int
	order    []int
	canceled bool
}

// computeResultOrder 执行过滤（含前缀命中复用）与稳定多列排序。
// cancel 每处理约 2048 行或 256 次比较检查一次；取消时返回 canceled=true。
func computeResultOrder(in filterOrderInput, cancel func() bool) filterOrderResult {
	var matched []int
	switch {
	case in.sameFilters && in.quick == in.prevQuick:
		// 仅排序等变化：过滤命中集合直接复用。
		matched = in.prevMatched
	case in.sameFilters && in.quick != "" && in.prevQuick != "" &&
		strings.HasPrefix(in.quick, in.prevQuick):
		// 快速过滤前缀延长：结果只能是上次命中集合的子集。
		matched = make([]int, 0, len(in.prevMatched))
		for n, ri := range in.prevMatched {
			if cancel != nil && n&2047 == 0 && cancel() {
				return filterOrderResult{canceled: true}
			}
			if matchesFilters(in.rows[ri], in.filters, in.quick) {
				matched = append(matched, ri)
			}
		}
	default:
		matched = make([]int, 0, len(in.rows))
		for i, row := range in.rows {
			if cancel != nil && i&2047 == 0 && cancel() {
				return filterOrderResult{canceled: true}
			}
			if matchesFilters(row, in.filters, in.quick) {
				matched = append(matched, i)
			}
		}
	}
	order := matched
	if len(in.sorts) > 0 && len(order) > 1 {
		if cancel != nil && cancel() {
			return filterOrderResult{canceled: true}
		}
		order = sortResultRows(in.rows, order, in.sorts, cancel)
		if cancel != nil && cancel() {
			return filterOrderResult{canceled: true}
		}
	}
	return filterOrderResult{matched: matched, order: order}
}

// asyncFilterJob 是一次后台过滤请求的不可变快照。
type asyncFilterJob struct {
	seq         uint64
	result      *engine.QueryResult
	rows        [][]any
	filters     map[int]string
	quick       string
	sorts       []resultSort
	prevMatched []int
	prevQuick   string
	sameFilters bool
	viewRev     uint64
}

func shouldAsyncQuickFilter(r *engine.QueryResult, v *resultView, quick string) bool {
	if r == nil || len(r.Rows) == 0 || v == nil {
		return false
	}
	// 清空快速过滤且没有排序：同步恢复全量只需要很便宜的匹配，不必进后台。
	if quick == "" && len(validSorts(v.sorts, len(r.Columns))) == 0 {
		return false
	}
	cells := int64(len(r.Rows)) * int64(len(r.Columns))
	return len(r.Rows) >= asyncFilterMinRows || cells >= int64(asyncFilterMinCells)
}

// handleQuickFilterChange 是快速过滤输入框的统一入口：小结果同步计算，
// 大结果保留旧行展示并放到后台计算新顺序。
func (a *root) handleQuickFilterChange(r *engine.QueryResult) {
	g := a.grid
	if g == nil {
		return
	}
	text := ""
	if g.quickFilterText != nil {
		text = g.quickFilterText.Peek()
	}
	quick := normalizeQuickFilter(text)
	if !shouldAsyncQuickFilter(r, g.view, quick) {
		a.cancelAsyncFilter(g)
		g.view.setQuickFilter(text)
		a.syncGridTable()
		return
	}
	a.startAsyncQuickFilter(g, r, quick)
}

// cancelAsyncFilter 使在跑/排队的后台过滤失效；正在跑的 worker 会在下个
// 检查点自行退出，其完成回调只负责收尾并启动已被取消队列中的新请求。
func (a *root) cancelAsyncFilter(g *gridState) {
	if g == nil {
		return
	}
	g.filterSeq.Add(1)
	g.filterNext = nil
	if g.filterBusy != nil && g.filterBusy.Peek() {
		g.filterBusy.Set(false)
	}
}

func (a *root) startAsyncQuickFilter(g *gridState, r *engine.QueryResult, quick string) {
	seq := g.filterSeq.Add(1)
	v := g.view
	sameFilters := v.matchedResult == r && v.matchedRows == len(r.Rows) &&
		v.matchedFilters != nil && equalFilters(v.filters, v.matchedFilters)
	job := &asyncFilterJob{
		seq:         seq,
		result:      r,
		rows:        r.Rows,
		filters:     cloneFilters(v.filters),
		quick:       quick,
		sorts:       append([]resultSort(nil), validSorts(v.sorts, len(r.Columns))...),
		prevMatched: v.matched,
		prevQuick:   v.matchedQuick,
		sameFilters: sameFilters,
		viewRev:     v.rev,
	}
	if g.filterRunning {
		// 单 worker 合并：只保留最新请求，运行中的旧 worker 会因 seq 变化退出。
		g.filterNext = job
		if g.filterBusy != nil && !g.filterBusy.Peek() {
			g.filterBusy.Set(true)
		}
		return
	}
	a.launchAsyncFilter(g, job)
}

func (a *root) launchAsyncFilter(g *gridState, job *asyncFilterJob) {
	g.filterRunning = true
	if g.filterBusy != nil && !g.filterBusy.Peek() {
		g.filterBusy.Set(true)
	}
	go func() {
		res := computeResultOrder(filterOrderInput{
			rows:        job.rows,
			filters:     job.filters,
			quick:       job.quick,
			sorts:       job.sorts,
			prevMatched: job.prevMatched,
			prevQuick:   job.prevQuick,
			sameFilters: job.sameFilters,
		}, func() bool {
			return g.filterSeq.Load() != job.seq
		})
		a.postUIOnly(func() { a.finishAsyncFilter(g, job, res) })
	}()
}

func (a *root) finishAsyncFilter(g *gridState, job *asyncFilterJob, res filterOrderResult) {
	g.filterRunning = false
	if !res.canceled && job.seq == g.filterSeq.Load() {
		v := g.view
		// viewRev 未变说明过滤/排序条件、翻页或结果重置都没发生过。
		if v.rev == job.viewRev {
			v.installComputedQuick(job.result, job.quick, res.matched, res.order)
			if a.grid == g {
				a.syncGridTable()
			}
		}
	}
	if g.filterNext != nil {
		next := g.filterNext
		g.filterNext = nil
		a.launchAsyncFilter(g, next)
		return
	}
	if g.filterBusy != nil && g.filterBusy.Peek() {
		g.filterBusy.Set(false)
	}
}
