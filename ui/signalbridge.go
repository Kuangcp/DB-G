package ui

import "github.com/egoist/mygo/ui"

// ptrSignal bridges a plain field to a widget's signal: the effect writes
// widget edits back so handlers that read the field keep working. It is a
// deliberate adapter for the parts of state still kept as plain values
// (tests and persisted structures read them directly).
func ptrSignal[T comparable](p *T) *ui.Signal[T] {
	sig := ui.NewSignal(*p)
	ui.Effect(func() { *p = sig.Get() })
	return sig
}

func ptrSignalAny[T any](p *T) *ui.Signal[T] {
	sig := ui.NewSignalFunc(*p, nil)
	ui.Effect(func() { *p = sig.Get() })
	return sig
}
