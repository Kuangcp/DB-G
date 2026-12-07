package ui

// TODO(mygo 1.0-migration): compile-only shims for C1. Each helper below is
// deleted when its slice lands on the 1.0 model. They are deliberately
// behaviour-light: they exist to let the package build while the state model
// is migrated file by file.

import (
	s "github.com/egoist/mygo/style"
	my "github.com/egoist/mygo/ui"
)

// legacyListState stands in for the pre-1.0 list state until the result
// grid and viewer tables move to ui.Table.
type legacyListState struct {
	scrollTo   func(int, s.Alignment)
	Cells      my.ColumnRange
	HeaderMenu func(*my.Menu, int)
	CellMenu   func(*my.Menu, int, int)
	Selection  *legacySelection[int]
	Selected   *int
	CellsStyle my.CellsStyle
	CellSelect bool
	Sort       *my.SortOrder
}

func (l *legacyListState) ScrollTo(row int, align s.Alignment) {
	if l.scrollTo != nil {
		l.scrollTo(row, align)
	}
}
func (*legacyListState) SelectedColumns() []string  { return nil }
func (*legacyListState) CellSelected(int, int) bool { return false }
func (*legacyListState) Emphasized() bool           { return false }

// legacyTable/legacyList keep the pre-1.0 state-and-count signature
// compiling. They mount a single sample cell/row until the slice moves to
// ui.Table / ui.For.
func legacyTable(state *legacyListState, cols []my.TableColumn, rows int, cell func(row, col int)) my.Element {
	_ = state
	return my.Column().Children(func() {
		if rows > 0 && len(cols) > 0 {
			cell(0, 0)
		}
	})
}

func legacyList(state *legacyListState, rows int, row func(int)) my.Element {
	_ = state
	return my.Column().Children(func() {
		if rows > 0 {
			row(0)
		}
	})
}

// legacySelection stands in for ui.Selection until the grid moves to
// ui.Signal[K] / ui.Set[K].
type legacySelection[T comparable] struct{ keys map[T]bool }

func (s *legacySelection[T]) All() map[T]bool { return s.keys }

func (s *legacySelection[T]) Clear() { s.keys = nil }

func (s *legacySelection[T]) Add(k T) {
	if s.keys == nil {
		s.keys = map[T]bool{}
	}
	s.keys[k] = true
}

func (s *legacySelection[T]) Set(k T, on bool) {
	if on {
		s.Add(k)
		return
	}
	delete(s.keys, k)
}

func (s *legacySelection[T]) Has(k T) bool { return s.keys[k] }

func (s *legacySelection[T]) Len() int { return len(s.keys) }

func (s *legacySelection[T]) Toggle(k T) { s.Set(k, !s.Has(k)) }

// legacyModalResult keeps the old Modal return value's one used method.
type legacyModalResult struct{ open *bool }

func (m legacyModalResult) Dismissed() bool { return m.open == nil || !*m.open }

func (m legacyModalResult) Style(...s.Attr) legacyModalResult { return m }

func (m legacyModalResult) Shortcut(...any) bool { return false }

// legacyModal maps the old pointer modal to ui.Dialog while the caller's
// state still lives in a plain bool.
func legacyDialogBase(open *bool, fn func(backdrop, panel my.Element)) my.Element {
	sig := ptrSignal(open)
	my.Dialog(sig, func(panel my.Element) { fn(panel, panel) })
	return my.Box()
}

func legacyModal(open *bool, fn func()) legacyModalResult {
	my.Dialog(ptrSignal(open), func(my.Element) { fn() })
	return legacyModalResult{open: open}
}

// ptrSignal bridges a plain field to a signal for C1. The effect writes
// widget edits back so handlers that read the field keep working; state
// written from handlers does not reach the widget until the slice migrates.
func ptrSignal[T comparable](p *T) *my.Signal[T] {
	sig := my.NewSignal(*p)
	my.Effect(func() { *p = sig.Get() })
	return sig
}

func ptrSignalAny[T any](p *T) *my.Signal[T] {
	sig := my.NewSignalFunc(*p, nil)
	my.Effect(func() { *p = sig.Get() })
	return sig
}

// The old poll methods become real handlers as each slice migrates. Until
// then they compile to "not changed".
func legacyChanged(any) bool                             { return false }
func legacyClicked(any) bool                             { return false }
func legacyHovered(any) bool                             { return false }
func legacyDragging(any) bool                            { return false }
func legacyChosen(any) bool                              { return false }
func legacySubmitted(any) bool                           { return false }
func legacyDismissed(any) bool                           { return false }
func legacyDoubleClicked(any) bool                       { return false }
func legacyPointerPosition(any) (float32, float32, bool) { return 0, 0, false }
func legacyHighlighted(any) bool                         { return false }
func legacyClickModifiers(any) my.Modifiers              { return 0 }

// TODO(mygo 1.0-migration): more compile-only poll results.
func legacyPressed(any) bool                     { return false }
func legacyDragged(any) (float32, float32, bool) { return 0, 0, false }
func legacyRowDoubleClicked(any) bool            { return false }
func legacyChosenText(any) (string, bool)        { return "", false }

func legacyShortcut(any, any, any) bool { return false }
