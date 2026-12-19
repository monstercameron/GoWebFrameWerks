package h

import (
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// nilWritable reports whether w, a non-nil rx.Writable interface value, holds
// a typed nil pointer. probe reads the writable once.
//
// The function is deliberately not generic. A method called on a generic
// interface inside a generic function is matched by name alone at link time,
// which keeps every method called Peek on every type in the program. Each
// binder therefore passes its own concretely typed probe.
//
// Signals are recognised by type. Other writables are asked through
// IsNil() bool, which the rx store types implement. An unknown pointer type
// (a typed-nil *storage.StoredSignal[T], a user-defined *myWritable) is probed
// inside recover, so a nil dereference is found at binding time rather than
// during mount or event dispatch.
func nilWritable(w any, probe func()) (isNil bool) {
	switch x := w.(type) {
	case *rx.Signal[string]:
		return x == nil
	case *rx.Signal[bool]:
		return x == nil
	case *rx.Signal[int]:
		return x == nil
	case *rx.Signal[float64]:
		return x == nil
	}
	if nc, ok := w.(interface{ IsNil() bool }); ok {
		return nc.IsNil()
	}
	defer func() {
		if recover() != nil {
			isNil = true
		}
	}()
	probe()
	return false
}

// BindValue creates an IME-safe two-way controlled binding for <input> and
// <textarea> elements backed by any rx.Writable[string] (such as *rx.Signal,
// *rx.FieldSignal, *rx.KeyedFieldSignal, or *storage.StoredSignal).
func BindValue(w rx.Writable[string]) Item {
	if w == nil || nilWritable(w, func() { w.Peek() }) {
		return nil
	}
	return view.BindValueItem{
		Read:  func(tok view.TrackToken) string { return w.Get(toTrack(tok)) },
		Write: w.Set,
		Peek:  w.Peek,
	}
}

// BindChecked creates a two-way controlled binding for checkbox/radio <input>
// elements backed by any rx.Writable[bool].
func BindChecked(w rx.Writable[bool]) Item {
	if w == nil || nilWritable(w, func() { w.Peek() }) {
		return nil
	}
	return view.BindCheckedItem{
		Read:  func(tok view.TrackToken) bool { return w.Get(toTrack(tok)) },
		Write: w.Set,
		Peek:  w.Peek,
	}
}

// BindSelect creates a two-way controlled binding for <select> elements
// backed by any rx.Writable[string], syncing .value after <option> children
// mount and whenever options update.
func BindSelect(w rx.Writable[string]) Item {
	if w == nil || nilWritable(w, func() { w.Peek() }) {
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
// Unlike BindValue and BindValue, BindValueFn does not require a *rx.Signal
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
