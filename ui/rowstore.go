package ui

import (
	"github.com/egoist/mygo/ui"
)

// rowStore 是固定形状表格的数据源：Store 持有行，ReconcileByIndex 按位置
// 合并新快照，只有值变化的行会替换；Memo 给 Table/List 提供切片视图。
type rowStore[T any] struct {
	st   *ui.Store[[]T]
	memo *ui.Memo[[]T]
}

func newRowStore[T any]() *rowStore[T] {
	st := ui.NewStore([]T(nil))
	return &rowStore[T]{st: st, memo: st.SelectFunc(func(p *[]T) []T { return *p }, nil)}
}

// update 用新快照合并当前行；行数不变时保留原有元素身份。
func (r *rowStore[T]) update(rows []T) {
	if r == nil {
		return
	}
	r.st.Update(func(dst *[]T) { ui.ReconcileByIndex(dst, rows) })
}

// Items 是给 Table/List 用的响应式切片。
func (r *rowStore[T]) Items() *ui.Memo[[]T] {
	if r == nil {
		return nil
	}
	return r.memo
}

// Peek 读取当前行，供构建期计算高度/选中项。
func (r *rowStore[T]) Peek() []T {
	if r == nil {
		return nil
	}
	return r.st.Peek()
}

// indexedRow 给没有天然唯一键的列表一个稳定的行号键；Row 变化时该行重建。
type indexedRow[T any] struct {
	Index int
	Row   T
}

func indexedRows[T any](src []T) []indexedRow[T] {
	out := make([]indexedRow[T], len(src))
	for i := range src {
		out[i] = indexedRow[T]{Index: i, Row: src[i]}
	}
	return out
}
