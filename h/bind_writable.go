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

// BindValueFn creates an IME-safe two-way controlled text binding for <input>
// and <textarea> elements from an explicit reactive getter and setter callback.
//
// Unlike BindValue and BindValueTo, BindValueFn does not require a *rx.Signal
// or rx.Writable and can bind directly to derived state, store actions, or
// KeyedList row fields. Returns nil if both get and set are nil.
func BindValueFn(get rx.Getter[string], set func(string)) Item {
	if get == nil && set == nil {
		return nil
	}
	var read func(view.TrackToken) string
	var peek func() string
	if get != nil {
		read = func(tok view.TrackToken) string { return get(toTrack(tok)) }
		peek = func() string { return get(rx.Untracked()) }
	}
	return view.BindValueItem{
		Read:  read,
		Write: set,
		Peek:  peek,
	}
}

// BindCheckedFn creates a two-way controlled checkbox/radio binding for
// <input> elements from an explicit reactive getter and setter callback,
// mutating the DOM .checked property directly.
//
// This allows binding KeyedList row checkboxes or store actions cleanly:
//
//	h.BindCheckedFn(func(t *rx.Track) bool { return row.Get(t).Done }, func(v bool) { toggle(id, v) })
//
// Returns nil if both get and set are nil.
func BindCheckedFn(get rx.Getter[bool], set func(bool)) Item {
	if get == nil && set == nil {
		return nil
	}
	var read func(view.TrackToken) bool
	var peek func() bool
	if get != nil {
		read = func(tok view.TrackToken) bool { return get(toTrack(tok)) }
		peek = func() bool { return get(rx.Untracked()) }
	}
	return view.BindCheckedItem{
		Read:  read,
		Write: set,
		Peek:  peek,
	}
}
