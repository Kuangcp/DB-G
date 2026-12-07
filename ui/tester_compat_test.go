package ui

// TODO(mygo 1.0-migration): old Tester call shapes used by the test suite,
// kept compiling until each slice restores its tests against the new API.

import (
	"fmt"
	"strings"
	"time"

	my "github.com/egoist/mygo/ui"
)

func errNoMatch(s string) error { return fmt.Errorf("no element matching %q", s) }

type legacyTester struct {
	*my.Tester
	root *root
	last string
	held my.Modifiers
}

func newTester(view func(), w, h float32) *legacyTester {
	return &legacyTester{Tester: my.NewTester(view, w, h)}
}

// newRootTester mounts a root view and lets tests see changes made directly
// on the console manager between frames.
func newRootTester(a *root, w, h float32) *legacyTester {
	return &legacyTester{Tester: my.NewTester(rootView(a), w, h), root: a}
}

func (t *legacyTester) sync() {
	if t.root == nil {
		return
	}
	fp := tabsFingerprint(t.root)
	if fp != t.last {
		t.last = fp
		t.root.bumpTabs()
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
	b.WriteString(a.tabs.PanelFilter)
	b.WriteByte('/')
	b.WriteString(a.settings.ConsolePrefs.TabPosition)
	b.WriteByte('/')
	b.WriteString(fmt.Sprint(a.settings.ConsolePrefs.TabPanelCollapsed))
	b.WriteByte('/')
	b.WriteString(a.modal.Kind)
	b.WriteString(a.modal.Target)
	b.WriteString(fmt.Sprint(a.modal.ReloadConfirmOpen, a.modal.ReloadConsoleID))
	return b.String()
}

func (t *legacyTester) Frame() {
	t.sync()
	t.Tester.Frame()
}

func (t *legacyTester) Advance(d time.Duration) {
	t.sync()
	t.Tester.Advance(d)
}

func newTesterWith(view func(), w, h float32, o my.TesterOptions) *legacyTester {
	return &legacyTester{Tester: my.NewTesterWith(view, w, h, o)}
}

func (t *legacyTester) ClickAt(x, y float32) { t.Tester.ClickAt(my.Point{X: x, Y: y}) }

func (t *legacyTester) ClickAtWith(mods my.Modifiers, x, y float32) {
	p := my.Point{X: x, Y: y}
	t.Tester.Press(p, mods)
	t.Tester.Release(p)
}

func (t *legacyTester) ClickWith(mods my.Modifiers, s string) error {
	r, ok := t.Find(s)
	if !ok {
		return errNoMatch(s)
	}
	p := my.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
	t.Tester.Press(p, mods)
	t.Tester.Release(p)
	return nil
}

func (t *legacyTester) Move(x, y float32) { t.Tester.MoveTo(my.Point{X: x, Y: y}) }

func (t *legacyTester) HoldModifiers(mods my.Modifiers) {
	t.held = mods
	t.Tester.HoldModifiers(mods)
}

func (t *legacyTester) Press(x, y float32) {
	t.Tester.Press(my.Point{X: x, Y: y}, t.held)
}

func (t *legacyTester) Release(x, y float32) { t.Tester.Release(my.Point{X: x, Y: y}) }

func (t *legacyTester) KeyDown(k my.Key) { t.Tester.KeyPress(0, k) }

func (t *legacyTester) KeyUp(k my.Key) { t.Tester.KeyUp(0, k) }

func (t *legacyTester) TypeKey(mods my.Modifiers, k my.Key, text string) {
	if text != "" {
		t.Tester.Type(text)
		return
	}
	t.Tester.KeyPress(mods, k)
}

func (t *legacyTester) SetSize(w, h float32) { t.Tester.Resize(w, h) }

func (t *legacyTester) Scroll(x, y, dx, dy float32) { t.Tester.Scroll(my.Point{X: x, Y: y}, dx, dy) }

func (t *legacyTester) Wheel(x, y, dx, dy float32) {
	t.Tester.Wheel(my.Point{X: x, Y: y}, dx, dy, false, 0)
}
