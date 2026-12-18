package ui

import (
	"slices"
	"testing"
)

func TestModalRegistryDrawsInOrder(t *testing.T) {
	var reg modalRegistry
	var got []int
	reg.add(func() { got = append(got, 1) })
	reg.add(func() { got = append(got, 2) })
	reg.add(nil)
	reg.draw()
	if want := []int{1, 2}; !slices.Equal(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
}

// 注册进 registry 的弹窗在弹窗层重建时按顺序重画，不需要再改 view 的手写列表。
// 1.0 的弹窗各自由打开信号驱动，视图体只构建一次，所以是「弹窗层重建时重画」
// 而不是每帧轮询。
func TestViewDrawsRegisteredModals(t *testing.T) {
	a := newConsoleRoot(t)
	calls := 0
	a.modals.add(func() { calls++ })
	tt := newRootTester(t, a, 1200, 800)
	tt.Frame()
	first := calls
	if first == 0 {
		t.Fatal("registered modal was not drawn")
	}
	a.tabsChanged() // 重建弹窗层
	tt.Frame()
	if calls <= first {
		t.Fatalf("registered modal must keep drawing on overlay rebuild: before=%d after=%d", first, calls)
	}
}
