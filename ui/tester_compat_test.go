package ui

// kept compiling until each slice restores its tests against the new API.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	my "github.com/egoist/mygo/ui"
)

func errNoMatch(s string) error { return fmt.Errorf("no element matching %q", s) }

// gate1 挂上 mygo 1.0 的运行时门禁：视图体里读信号（untracked）、在 body/effect
// 里写信号（owned）、Store 被绕过 Update 改写、以及首次运行没读到信号的
// Watch/Effect（static），都是 retained 模型下的错误。门禁在测试结束时检查，
// 覆盖该 Tester 创建后的全部帧。
func gate1(tb testing.TB, tt *testRootTester) {
	tb.Helper()
	tb.Cleanup(func() {
		if locs := tt.Untracked(); len(locs) > 0 {
			tb.Errorf("untracked signal reads: %v", locs)
		}
		if locs := tt.OwnedWrites(); len(locs) > 0 {
			tb.Errorf("signal writes in owned scopes: %v", locs)
		}
		if locs := tt.StoreWrites(); len(locs) > 0 {
			tb.Errorf("store writes outside Update: %v", locs)
		}
		if locs := tt.StaticEffects(); len(locs) > 0 {
			tb.Errorf("watch/effect that depends on no signal: %v", locs)
		}
	})
}

type testRootTester struct {
	*my.Tester
	root        *root
	last        string
	held        my.Modifiers
	lastClickAt time.Time
	lastClick   my.Point
}

func newTester(t *testing.T, view func(), w, h float32) *testRootTester {
	tt := &testRootTester{Tester: my.NewTester(view, w, h)}
	gate1(t, tt)
	return tt
}

// newRootTester mounts a root view and lets tests see changes made directly
// on the console manager between frames.
func newRootTesterTheme(t *testing.T, a *root, w, h float32) (*testRootTester, *my.Theme) {
	var th *my.Theme
	tt := &testRootTester{Tester: my.NewTester(func() {
		th = my.Untrack(func() *my.Theme { return my.Current().Theme() })
		rootView(a)()
	}, w, h), root: a}
	gate1(t, tt)
	return tt, th
}

func newRootTester(t *testing.T, a *root, w, h float32) *testRootTester {
	tt := &testRootTester{Tester: my.NewTester(rootView(a), w, h), root: a}
	gate1(t, tt)
	return tt
}

func (t *testRootTester) sync() {
	if t.root == nil {
		return
	}
	t.root.syncActiveBuffer()
	fp := tabsFingerprint(t.root)
	if fp != t.last {
		t.last = fp
		t.root.tabsChanged()
		t.root.resultChanged()
		t.root.bumpEditor()
	}
}

func tabsFingerprint(a *root) string {
	var b strings.Builder
	if m := a.consoleMgr(); m != nil {
		if ws, ok := m.ActiveWorkspace(); ok {
			b.WriteString(ws.ID)
			b.WriteString(ws.Name)
		}
		for _, r := range m.Open() {
			b.WriteString(r.ID)
			b.WriteString(r.Name)
			b.WriteByte(';')
		}
	}
	b.WriteString(a.tabs.ActiveConsole)
	b.WriteByte('/')
	b.WriteString(a.tabs.ActiveTemp)
	b.WriteByte('/')
	for _, id := range a.tabs.TempOrder {
		b.WriteString(id)
		b.WriteByte(';')
	}
	b.WriteString(a.tabs.PanelFilter.Get())
	b.WriteByte('/')
	b.WriteString(fmt.Sprint(a.settings.FontPrefs.Result.Size, a.settings.FontPrefs.Result.Family))
	b.WriteString(a.settings.ConsolePrefs.TabPosition)
	b.WriteByte('/')
	b.WriteString(fmt.Sprint(a.settings.ConsolePrefs.TabPanelCollapsed))
	b.WriteByte('/')
	b.WriteString(a.modal.Kind)
	b.WriteString(a.modal.Target)
	b.WriteString(fmt.Sprint(a.modal.ReloadConfirmOpen, a.modal.ReloadConsoleID))
	b.WriteString(fmt.Sprint(a.exportState.Open, a.exportState.Busy, a.exportState.CloseConfirm, a.exportState.Rows.Load(), a.exportState.Status, a.exportState.Path))
	// ModalW/ModalH 是拖拽尺寸，生产里直接更新弹窗面板样式；不代表标签结构变化，
	// 放进指纹会让测试每步触发 tabsChanged，从而重建弹窗并打断指针捕获。
	b.WriteString(fmt.Sprint(a.cellView.Open, a.cellView.Wrap, a.cellView.FindOpen, a.cellView.Text, a.cellView.JSONOK,
		a.cellView.FindQuery.Get(), len(a.cellView.FindHits), len(a.cellView.JSON.rows), a.cellView.FindCur))
	rt := a.currentRuntime()
	if rt != nil {
		b.WriteString(fmt.Sprint(rt.Running(), rt.Err(), rt.Canceling(), rt.LastResult()))
		if r := rt.Result(); r != nil {
			b.WriteString(fmt.Sprint(len(r.Rows), r.Affected, r.Truncated))
		}
		if ps := a.tabs.PageStates[a.currentRuntimeID()]; ps != nil {
			b.WriteString(fmt.Sprint(ps.Page, ps.Total, ps.TotalKnown, ps.HasMore, ps.Loading, ps.CountLoading))
		}
	}
	return b.String()
}

func (t *testRootTester) Frame() {
	t.sync()
	if t.root != nil {
		t.root.drainPostQueue()
	}
	t.Tester.Frame()
	if t.root != nil {
		t.root.drainPostQueue()
	}
}

func (t *testRootTester) Advance(d time.Duration) {
	t.sync()
	if t.root != nil {
		t.root.drainPostQueue()
	}
	t.Tester.Advance(d)
	if t.root != nil {
		t.root.drainPostQueue()
	}
}

// drainUI 等后台完成回调在 UI 线程执行完：headless 下回调排队，Frame 负责排空。
func drainUI(t *testing.T, a *root, tt *testRootTester) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	stable := 0
	for time.Now().Before(deadline) {
		tt.Frame()
		if a.uiPending.Load() == 0 {
			stable++
			if stable >= 5 {
				return
			}
		} else {
			stable = 0
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("UI callbacks did not drain")
}

func (t *testRootTester) ClickAt(x, y float32) {
	t.clickAt(0, x, y)
}

func (t *testRootTester) clickAt(mods my.Modifiers, x, y float32) {
	p := my.Point{X: x, Y: y}
	now := time.Now()
	if !t.lastClickAt.IsZero() && now.Sub(t.lastClickAt) < 500*time.Millisecond &&
		abs32(t.lastClick.X-x) < 2 && abs32(t.lastClick.Y-y) < 2 {
		t.lastClickAt = time.Time{}
		t.Tester.Press(p, mods)
		t.Tester.ClickCount(p, 2)
		return
	}
	t.lastClickAt, t.lastClick = now, p
	t.Tester.Press(p, mods)
	t.Tester.Release(p)
}

func (t *testRootTester) ClickAtWith(mods my.Modifiers, x, y float32) {
	t.clickAt(mods, x, y)
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func (t *testRootTester) ClickWith(mods my.Modifiers, s string) error {
	r, ok := t.Find(s)
	if !ok {
		return errNoMatch(s)
	}
	p := my.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
	t.Tester.Press(p, mods)
	t.Tester.Release(p)
	return nil
}

func (t *testRootTester) Move(x, y float32) { t.Tester.MoveTo(my.Point{X: x, Y: y}) }

func (t *testRootTester) HoldModifiers(mods my.Modifiers) {
	t.held = mods
	t.Tester.HoldModifiers(mods)
}

func (t *testRootTester) Press(x, y float32) {
	t.Tester.Press(my.Point{X: x, Y: y}, t.held)
}

func (t *testRootTester) Release(x, y float32) { t.Tester.Release(my.Point{X: x, Y: y}) }

func (t *testRootTester) KeyDown(k my.Key) { t.Tester.KeyPress(0, k) }

func (t *testRootTester) KeyUp(k my.Key) { t.Tester.KeyUp(0, k) }

func (t *testRootTester) TypeKey(mods my.Modifiers, k my.Key, text string) {
	if text != "" {
		t.Tester.Type(text)
		return
	}
	t.Tester.KeyPress(mods, k)
}

func (t *testRootTester) SetSize(w, h float32) { t.Tester.Resize(w, h) }

func (t *testRootTester) Scroll(x, y, dx, dy float32) { t.Tester.Scroll(my.Point{X: x, Y: y}, dx, dy) }

func (t *testRootTester) Wheel(x, y, dx, dy float32) {
	t.Tester.Wheel(my.Point{X: x, Y: y}, dx, dy, false, 0)
}
