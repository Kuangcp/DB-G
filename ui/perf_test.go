package ui

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/sql"
)

// perfSizes 是基准的文档规模（行）。
var perfSizes = []int{3_000, 12_000, 100_000}

// perfLimits 是各场景的 p99 上限；由实测 p99 × 1.5 得出（见 docs/spike-results.md）。
type perfLimits struct {
	typing, scroll, firstFrame, completion time.Duration
}

var perfBudget = map[int]perfLimits{
	// 2026-11-28 实测 p99 × 1.5 复核（每个样本来回滚动，测真实滚动帧）：
	// typing 3k 10.9ms / 12k 9.8ms / 100k 10.3ms；completion 8.7–11.5ms；
	// scroll 实测 5.4–5.9ms，取 9ms；steady 实测 1.7–1.9ms，取 3ms。
	// 首帧：3k 实测 ~0.3ms（限 5ms）；12k 在 mygo beta.14 实测 ~9.5ms、
	// 18.3k allocs（beta.13 约 5.1ms，改动来自依赖内的首帧成本），按 ×1.5 限 14ms；
	// 100k 在 1.0 的惰性行布局下实测 ~4.7ms（限沿用宽松的 300ms）。
	3_000:   {typing: 12 * time.Millisecond, scroll: 9 * time.Millisecond, firstFrame: 5 * time.Millisecond, completion: 14 * time.Millisecond},
	12_000:  {typing: 16 * time.Millisecond, scroll: 9 * time.Millisecond, firstFrame: 14 * time.Millisecond, completion: 18 * time.Millisecond},
	100_000: {typing: 15 * time.Millisecond, scroll: 9 * time.Millisecond, firstFrame: 300 * time.Millisecond, completion: 16 * time.Millisecond},
}

// steadyFrameLimit 是「预热之后」的空帧上限：真正决定交互手感的那一档。
// 2026-11-28 实测 p99 1.7–1.9ms，按 ×1.5 取 3ms。
const steadyFrameLimit = 3 * time.Millisecond

// newPerfEditor 返回一个已聚焦、光标在文末的编辑器测试床。
func newPerfEditor(t *testing.T, lines int, completionItems int) (*codeEditor, *testRootTester) {
	t.Helper()
	c := newCodeEditor("")
	c.SetActive("perf", sql.BuildSQL(lines))
	if completionItems > 0 {
		items := make([]myeditor.Completion, completionItems)
		for i := range items {
			items[i] = myeditor.Completion{Label: "keyword_" + string(rune('a'+i%26)), Kind: myeditor.CompletionKeyword}
		}
		c.state.OnCompletion = func(r myeditor.CompletionRequest) {
			c.state.ShowCompletions(r.Offset-len(r.Prefix), items)
		}
	}
	total := len([]rune(c.Text()))
	c.SetSelection(total, total)
	tt := newTester(t, func() { c.View().AutoFocus() }, 1200, 800)
	tt.Frame()
	return c, tt
}

func skipPerf(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("性能基准在 CI 的 -short 模式跳过")
	}
}

func TestEditorTypingPerf(t *testing.T) {
	skipPerf(t)
	for _, size := range perfSizes {
		_, tt := newPerfEditor(t, size, 0)
		res := perfCase(t, "editor", "typing", size, 200, func() {
			tt.TypeKey(0, ui.KeyA, "a")
			tt.Frame()
		})
		if lim, ok := perfBudget[size]; ok {
			checkBudget(t, fmt.Sprintf("size=%d typing p99", size), res.P99, lim.typing)
		}
		checkAllocs(t, fmt.Sprintf("size=%d typing", size), res.Allocs, 2_000)
	}
}

func TestEditorScrollPerf(t *testing.T) {
	skipPerf(t)
	for _, size := range perfSizes {
		_, tt := newPerfEditor(t, size, 0)
		dir := float32(400)
		res := perfCase(t, "editor", "scroll", size, 200, func() {
			tt.Scroll(600, 400, 0, dir)
			dir = -dir // 来回滚动，避免一路滚到底后测到空操作
			tt.Frame()
		})
		if lim, ok := perfBudget[size]; ok {
			checkBudget(t, fmt.Sprintf("size=%d scroll p99", size), res.P99, lim.scroll)
		}
		checkAllocs(t, fmt.Sprintf("size=%d scroll", size), res.Allocs, 600)
	}
}

func TestEditorFirstFramePerf(t *testing.T) {
	skipPerf(t)
	for _, size := range perfSizes {
		doc := sql.BuildSQL(size)
		res := perfCaseSetup(t, "editor", "first-frame", size, 20, func() func() {
			c := newCodeEditor("")
			c.SetActive("perf", doc)
			total := len([]rune(c.Text()))
			c.SetSelection(total, total)
			tt := newTester(t, func() { c.View().AutoFocus() }, 1200, 800)
			return func() { tt.Frame() }
		})
		if size == 100_000 {
			perfNotes(t, "editor", "first-frame", "20 fresh editors; frame only")
		}
		if lim, ok := perfBudget[size]; ok {
			checkBudget(t, fmt.Sprintf("size=%d first-frame", size), res.P90, lim.firstFrame)
		}
		allocLimit := int64(15_000)
		switch size {
		case 3_000:
			allocLimit = 3_000
		case 12_000:
			// mygo beta.14 首帧实测 18.3k allocs（beta.13 约 15k 以内）。
			allocLimit = 24_000
		}
		checkAllocs(t, fmt.Sprintf("size=%d first-frame", size), res.Allocs, allocLimit)
	}
}

func TestEditorTypingWithCompletionsOpenPerf(t *testing.T) {
	perfGate(t)
	for _, size := range perfSizes {
		_, tt := newPerfEditor(t, size, 2_000)
		res := perfCase(t, "editor", "completion-open", size, 200, func() {
			tt.TypeKey(0, ui.KeyA, "a")
			tt.Frame()
		})
		if lim, ok := perfBudget[size]; ok {
			checkBudget(t, fmt.Sprintf("size=%d completion-open p99", size), res.P99, lim.completion)
		}
		checkAllocs(t, fmt.Sprintf("size=%d completion-open", size), res.Allocs, 4_000)
	}
}

// TestEditorSteadyFramePerf 测预热后的空帧：首帧的一次性成本不算进手感预算。
func TestEditorSteadyFramePerf(t *testing.T) {
	skipPerf(t)
	for _, size := range perfSizes {
		_, tt := newPerfEditor(t, size, 0)
		res := perfCase(t, "editor", "steady-frame", size, 200, func() { tt.Frame() })
		checkBudget(t, fmt.Sprintf("size=%d steady-frame p99", size), res.P99, steadyFrameLimit)
		checkAllocs(t, fmt.Sprintf("size=%d steady-frame", size), res.Allocs, 100)
	}
}
