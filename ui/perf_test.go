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
	// 2026-11-28 实测 p99 × 1.5 复核：3k typing 7.8ms / completion 8.7ms；
	// 12k typing 10.3ms / completion 11.5ms；100k typing 9.5ms / completion 10.2ms。
	// 首帧：3k/12k 实测 ~0.84ms（限 5ms）；100k 是「开盘预热 3 帧 ≈ 228–255ms」的一次性成本，
	// 依据用户拍板接受（见 docs/spike-results.md 的 A1 一节）。
	3_000:   {typing: 12 * time.Millisecond, scroll: 2 * time.Millisecond, firstFrame: 5 * time.Millisecond, completion: 14 * time.Millisecond},
	12_000:  {typing: 16 * time.Millisecond, scroll: 2 * time.Millisecond, firstFrame: 5 * time.Millisecond, completion: 18 * time.Millisecond},
	100_000: {typing: 15 * time.Millisecond, scroll: 2 * time.Millisecond, firstFrame: 300 * time.Millisecond, completion: 16 * time.Millisecond},
}

// steadyFrameLimit 是「预热之后」的空帧上限：真正决定交互手感的那一档。
// 2026-11-28 实测 p99 1.7–1.9ms，按 ×1.5 取 3ms。
const steadyFrameLimit = 3 * time.Millisecond

// newPerfEditor 返回一个已聚焦、光标在文末的编辑器测试床。
func newPerfEditor(t *testing.T, lines int, completionItems int) (*codeEditor, *ui.Tester) {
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
	tt := ui.NewTester(func(ctx *ui.Context) { c.View(ctx).AutoFocus() }, 1200, 800)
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
		c, tt := newPerfEditor(t, size, 0)
		_ = c
		res := perfCase(t, "editor", "typing", size, 20, func() {
			tt.TypeKey(0, ui.KeyA, "a")
			tt.Frame()
		})
		if lim, ok := perfBudget[size]; ok {
			checkBudget(t, fmt.Sprintf("size=%d typing p99", size), res.P99, lim.typing)
		}
	}
}

func TestEditorScrollPerf(t *testing.T) {
	skipPerf(t)
	for _, size := range perfSizes {
		_, tt := newPerfEditor(t, size, 0)
		res := perfCase(t, "editor", "scroll", size, 20, func() {
			tt.Scroll(600, 400, 0, 400)
			tt.Frame()
		})
		if lim, ok := perfBudget[size]; ok {
			checkBudget(t, fmt.Sprintf("size=%d scroll p99", size), res.P99, lim.scroll)
		}
	}
}

func TestEditorFirstFramePerf(t *testing.T) {
	skipPerf(t)
	for _, size := range perfSizes {
		c := newCodeEditor("")
		c.SetActive("perf", sql.BuildSQL(size))
		total := len([]rune(c.Text()))
		c.SetSelection(total, total)
		tt := ui.NewTester(func(ctx *ui.Context) { c.View(ctx).AutoFocus() }, 1200, 800)
		res := perfCase(t, "editor", "first-frame", size, 1, func() { tt.Frame() })
		if size == 100_000 {
			perfNotes(t, "editor", "first-frame", "one-shot")
		}
		if lim, ok := perfBudget[size]; ok {
			checkBudget(t, fmt.Sprintf("size=%d first-frame", size), res.Max, lim.firstFrame)
		}
	}
}

func TestEditorTypingWithCompletionsOpen(t *testing.T) {
	skipPerf(t)
	for _, size := range perfSizes {
		_, tt := newPerfEditor(t, size, 2_000)
		res := perfCase(t, "editor", "completion-open", size, 20, func() {
			tt.TypeKey(0, ui.KeyA, "a")
			tt.Frame()
		})
		if lim, ok := perfBudget[size]; ok {
			checkBudget(t, fmt.Sprintf("size=%d completion-open p99", size), res.P99, lim.completion)
		}
	}
}

// TestEditorSteadyFramePerf 测预热后的空帧：首帧的一次性成本不算进手感预算。
func TestEditorSteadyFramePerf(t *testing.T) {
	skipPerf(t)
	for _, size := range perfSizes {
		_, tt := newPerfEditor(t, size, 0)
		for range 5 { // 预热：消化一次性的行索引/高亮状态
			tt.Frame()
		}
		res := perfCase(t, "editor", "steady-frame", size, 20, func() { tt.Frame() })
		checkBudget(t, fmt.Sprintf("size=%d steady-frame p99", size), res.P99, steadyFrameLimit)
	}
}
