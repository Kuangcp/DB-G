package engine

import "context"

// 查询结果的大小预算：驱动每读完一行把文本/字节单元格累加，超过后停止读取
// 并置 QueryResult.Truncated。默认 8 MiB，可在设置里调整。
// 预算挂在每次执行的 context 上，不是进程级全局状态。
const (
	DefaultResultBudgetMB = 8
	MinResultBudgetMB     = 1
	MaxResultBudgetMB     = 256
)

// 结果集除值字节以外的堆开销：每格是一个 any 接口值（16 字节），
// 每行还有切片头（24 字节）。预算必须把它们算进去，否则宽表/大量 NULL
// 的查询可以在值字节远低于预算时占用成倍的堆。
const (
	ResultCellBytes = 16
	ResultRowBytes  = 24
)

// ResultRowCost 返回一行 cols 列结果在预算里应计入的固定字节数（不含值本身）。
func ResultRowCost(cols int) int {
	if cols <= 0 {
		return ResultRowBytes
	}
	return ResultRowBytes + cols*ResultCellBytes
}

type resultBudgetKey struct{}

// WithResultBudget 给 ctx 挂本次执行的结果预算（MB）；越界值夹到允许范围。
func WithResultBudget(ctx context.Context, mb int) context.Context {
	if mb < MinResultBudgetMB {
		mb = MinResultBudgetMB
	}
	if mb > MaxResultBudgetMB {
		mb = MaxResultBudgetMB
	}
	return context.WithValue(ctx, resultBudgetKey{}, mb<<20)
}

// ResultBudget 返回本次执行的结果预算（字节）；未指定时用默认值。
// 驱动在读取结果时调用。
func ResultBudget(ctx context.Context) int {
	if b, ok := ctx.Value(resultBudgetKey{}).(int); ok && b > 0 {
		return b
	}
	return DefaultResultBudgetMB << 20
}

// 资源/记录页上限（插件协议 v2）。插件必须遵守，宿主会再次裁剪。
const (
	MaxResourcePage = 500
	MaxRecordPage   = 200
	MaxRecordBody   = 1 << 20
	MaxResourceID   = 512
	MaxCursor       = 4 << 10
)
