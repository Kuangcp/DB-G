package ui

import (
	"fmt"
	"testing"
	"time"

	"db-g/engine"
)

// newPerfResultGrid 构建 rows×cols 的结果网格并预热 5 帧。
func newPerfResultGrid(t *testing.T, rows, cols int) *testRootTester {
	t.Helper()
	labels := make([]any, cols)
	for j := range labels {
		labels[j] = fmt.Sprintf("col_%02d_value", j)
	}
	r := &engine.QueryResult{
		IsQuery: true,
		Columns: make([]string, cols),
		Rows:    make([][]any, rows),
	}
	for j := range r.Columns {
		r.Columns[j] = fmt.Sprintf("col_%02d", j)
	}
	for i := range r.Rows {
		row := make([]any, cols)
		copy(row, labels)
		r.Rows[i] = row
	}

	a := newRoot("")
	a.con.SetOutcome(r, "")
	tt := newRootTester(t, a, 1600, 900)
	for range 5 {
		tt.Frame()
	}
	return tt
}

func TestResultGridFrameBudget(t *testing.T) {
	skipPerf(t)
	const (
		rows = 100_000
		cols = 50
	)
	tt := newPerfResultGrid(t, rows, cols)
	res := perfCase(t, "result-grid", "steady-frame", rows, 100, func() { tt.Frame() })
	checkBudget(t, "result-grid steady-frame p50", res.P50, 16*time.Millisecond)
	checkAllocs(t, "result-grid steady-frame", res.Allocs, 100)
}

func TestResultGridScrollPerf(t *testing.T) {
	skipPerf(t)
	tt := newPerfResultGrid(t, 100_000, 50)
	dir := float32(300)
	res := perfCase(t, "result-grid", "scroll", 100_000, 100, func() {
		tt.Scroll(800, 500, 0, dir)
		dir = -dir // 来回滚动，避免滚到底后测到空操作
		tt.Frame()
	})
	checkBudget(t, "result-grid scroll p99", res.P99, 16*time.Millisecond)
	checkAllocs(t, "result-grid scroll", res.Allocs, 150)
}
