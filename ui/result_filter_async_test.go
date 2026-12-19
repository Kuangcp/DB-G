package ui

import (
	"slices"
	"testing"
	"time"

	my "github.com/egoist/mygo/ui"

	"db-g/engine"
	"db-g/locales"
)

func TestComputeResultOrderCancellation(t *testing.T) {
	rows := make([][]any, 10000)
	for i := range rows {
		rows[i] = []any{"row", int64(i)}
	}
	input := filterOrderInput{rows: rows, quick: "needle"}
	calls := 0
	res := computeResultOrder(input, func() bool {
		calls++
		return calls >= 2
	})
	if !res.canceled {
		t.Fatalf("filter should be canceled at checkpoint, calls=%d", calls)
	}

	sortRows := make([][]any, 2000)
	for i := range sortRows {
		sortRows[i] = []any{int64(2000 - i)}
	}
	sortInput := filterOrderInput{rows: sortRows, sorts: []resultSort{{col: 0, desc: true}}}
	calls = 0
	res = computeResultOrder(sortInput, func() bool {
		calls++
		return calls >= 3
	})
	if !res.canceled {
		t.Fatalf("sort should observe cancellation during comparisons, calls=%d", calls)
	}
}

func TestLargeResultQuickFilterRunsInBackground(t *testing.T) {
	oldRows, oldCells := asyncFilterMinRows, asyncFilterMinCells
	asyncFilterMinRows, asyncFilterMinCells = 1, 1
	defer func() {
		asyncFilterMinRows, asyncFilterMinCells = oldRows, oldCells
	}()

	a := newTestRoot()
	a.con.SetOutcome(&engine.QueryResult{
		IsQuery: true,
		Columns: []string{"name"},
		Rows:    [][]any{{"alpha"}, {"beta"}, {"alpine"}, {"gamma"}},
	}, "")
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()

	var field my.AccessInfo
	found := false
	for _, info := range tt.AccessAll() {
		if info.Role == my.RoleTextField && info.Placeholder == locales.ResultQuickFilter() {
			field, found = info, true
			break
		}
	}
	if !found {
		t.Fatalf("quick filter input missing")
	}
	tt.ClickAt(field.Bounds.X+field.Bounds.W/2, field.Bounds.Y+field.Bounds.H/2)
	tt.Frame()
	tt.Type("al")

	// 输入事件同步返回：后台计算未落地前仍显示旧行，并显示忙碌状态。
	if a.grid.view.quick != "" {
		t.Fatalf("quick filter should stay on previous value until worker finishes: %q", a.grid.view.quick)
	}
	if !a.grid.filterBusy.Peek() {
		t.Fatal("background filter should mark grid busy")
	}
	if got := a.grid.data.rows; len(got) != 4 {
		t.Fatalf("old rows must stay visible while filtering: %v", got)
	}

	waitFiltered := func(wantQuick string, wantRows []int) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if !a.grid.filterBusy.Peek() && a.grid.view.quick == wantQuick {
				if got := a.grid.data.rows; !slices.Equal(got, wantRows) {
					t.Fatalf("filtered rows = %v, want %v", got, wantRows)
				}
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("timeout waiting for async filter %q: quick=%q busy=%v rows=%v",
			wantQuick, a.grid.view.quick, a.grid.filterBusy.Peek(), a.grid.data.rows)
	}
	waitFiltered("al", []int{0, 2})

	// 连续两个新请求：旧任务应取消，只保留最新条件。
	a.grid.quickFilterText.Set("be")
	a.handleQuickFilterChange(a.con.Result())
	a.grid.quickFilterText.Set("gam")
	a.handleQuickFilterChange(a.con.Result())
	waitFiltered("gam", []int{3})
}
