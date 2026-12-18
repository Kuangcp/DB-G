package engine

import (
	"context"
	"testing"
)

func TestResultBudgetContext(t *testing.T) {
	ctx := context.Background()
	if got := ResultBudget(ctx); got != DefaultResultBudgetMB<<20 {
		t.Fatalf("default budget = %d", got)
	}
	ctx = WithResultBudget(ctx, 12)
	if got := ResultBudget(ctx); got != 12<<20 {
		t.Fatalf("12MB budget = %d", got)
	}
	if got := ResultBudget(WithResultBudget(context.Background(), -3)); got != MinResultBudgetMB<<20 {
		t.Fatalf("clamp min = %d", got)
	}
	if got := ResultBudget(WithResultBudget(context.Background(), 10000)); got != MaxResultBudgetMB<<20 {
		t.Fatalf("clamp max = %d", got)
	}
}

// 预算除了值字节，还要计入每格 any 与每行切片头的固定开销。
func TestResultRowCost(t *testing.T) {
	for _, tc := range []struct {
		cols int
		want int
	}{{0, 24}, {1, 40}, {3, 72}, {50, 24 + 50*16}} {
		if got := ResultRowCost(tc.cols); got != tc.want {
			t.Fatalf("ResultRowCost(%d) = %d, want %d", tc.cols, got, tc.want)
		}
	}
}

// 预算挂在 ctx 上，同一进程里的多次执行互不影响。
func TestResultBudgetIsolation(t *testing.T) {
	a := WithResultBudget(context.Background(), 3)
	b := WithResultBudget(context.Background(), 5)
	if got := ResultBudget(a); got != 3<<20 {
		t.Fatalf("a budget = %d", got)
	}
	if got := ResultBudget(b); got != 5<<20 {
		t.Fatalf("b budget = %d", got)
	}
	if got := ResultBudget(context.Background()); got != DefaultResultBudgetMB<<20 {
		t.Fatalf("default budget was mutated: %d", got)
	}
}
