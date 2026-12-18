package h

import (
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// isNilWritable reports whether w is an untyped nil or a typed-nil pointer
// implementing rx.Writable[T] without importing reflect (keeping package h
// free of reflect for Wasm binary size and wasm-deps purity).
//
// It fast-paths untyped nil, all built-in rx writable pointer types, and any
// custom type implementing IsNil() bool or isNil() bool. For arbitrary external
// pointer types (such as a typed-nil *storage.StoredSignal[T] or user-defined
// *myWritable), it probes w.Peek() inside recover() so a nil-pointer
// dereference is detected safely at binding time rather than crashing during
// mount or event dispatch.
func isNilWritable[T any](w rx.Writable[T]) (isNil bool) {
	if w == nil {
		return true
	}
	switch x := w.(type) {
	case *rx.Signal[T]:
		return x == nil
	case *rx.FieldSignal[T]:
		return x == nil
	case *rx.KeyedFieldSignal[T]:
		return x == nil
	case *rx.Store[T]:
		return x == nil
	}
	if nc, ok := w.(interface{ IsNil() bool }); ok {
		return nc.IsNil()
	}
	if nc, ok := w.(interface{ isNil() bool }); ok {
		return nc.isNil()
	}
	defer func() {
		if recover() != nil {
			isNil = true
		}
	}()
	_ = w.Peek()
	return false
}

// BindValueTo creates an IME-safe two-way controlled binding for <input> and
// <textarea> elements backed by any rx.Writable[string] (such as *rx.Signal,
// *rx.FieldSignal, *rx.KeyedFieldSignal, or *storage.StoredSignal).
func BindValueTo(w rx.Writable[string]) Item {
	if isNilWritable(w) {
		return nil
	}
	return view.BindValueItem{
		Read:  func(tok view.TrackToken) string { return w.Get(toTrack(tok)) },
		Write: w.Set,
		Peek:  w.Peek,
	}
}

// BindCheckedTo creates a two-way controlled binding for checkbox/radio <input>
// elements backed by any rx.Writable[bool].
func BindCheckedTo(w rx.Writable[bool]) Item {
	if isNilWritable(w) {
		return nil
	}
	return view.BindCheckedItem{
		Read:  func(tok view.TrackToken) bool { return w.Get(toTrack(tok)) },
		Write: w.Set,
		Peek:  w.Peek,
	}
}

// BindSelectTo creates a two-way controlled binding for <select> elements
// backed by any rx.Writable[string], syncing .value after <option> children
// mount and whenever options update.
func BindSelectTo(w rx.Writable[string]) Item {
	if isNilWritable(w) {
		return nil
	}
	return view.BindSelectItem{
		Read:  func(tok view.TrackToken) string { return w.Get(toTrack(tok)) },
		Write: w.Set,
		Peek:  w.Peek,
	}
}
