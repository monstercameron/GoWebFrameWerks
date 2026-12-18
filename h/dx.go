package h

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TextOf binds a reactive rx.Read[string] (such as *rx.Signal[string],
// *rx.Memo[string], or a KeyedList row field reader) directly as a text node
// without writing a manual func(t *rx.Track) string closure.
func TextOf(src rx.Read[string]) Node {
	if src == nil {
		return None()
	}
	return BindText(src.Get)
}

// IntOf binds a reactive rx.Read[int] directly as a text node without
// allocating a manual strconv.Itoa getter closure.
func IntOf(src rx.Read[int]) Node {
	if src == nil {
		return None()
	}
	return BindInt(src.Get)
}

// TextMap derives a reactive text node from any rx.Read[T] via fn (for example
// h.TextMap(taskItem, func(tk Task) string { return tk.Title })).
func TextMap[T any](src rx.Read[T], fn func(T) string) Node {
	if src == nil || fn == nil {
		return None()
	}
	return BindText(rx.MapRead(src, fn))
}

// Show conditionally mounts then(ctx) whenever cond(t) is true. Shorthand
// companion to h.If(cond, then).
func Show(cond rx.Getter[bool], then func(context.Context) Node) Node {
	return If(cond, then)
}

// ShowSignal conditionally mounts then(ctx) whenever src.Get(t) is true
// (for example h.ShowSignal(dialog.Open(), func(ctx context.Context) h.Node { ... })).
func ShowSignal(src rx.Read[bool], then func(context.Context) Node) Node {
	if src == nil {
		return None()
	}
	return If(src.Get, then)
}

// Zero-argument event shorthand helpers.
//
// Event naming convention in package h:
//   - Unprefixed shorthands (Click, DblClick, RightClick, Submit) accept func()
//     for the common case where the DOM event object is not needed.
//   - On*-prefixed handlers (OnClick(func(Event), ...), OnSubmit(func(Event), ...),
//     etc.) receive the snapshotted Event and accept optional EventOptions.

// Click attaches a zero-argument click event listener shorthand.
// Use h.OnClick(func(Event), ...) when you need the Event or EventOptions
// (such as h.Stop() or h.Debounce(...)).
// It returns nil if fn is nil.
func Click(fn func()) Item {
	if fn == nil {
		return nil
	}
	return buildEventHandler("click", func(Event) { fn() }, false, nil)
}

// DblClick attaches a zero-argument dblclick event listener shorthand.
// Use h.OnDblClick(func(Event), ...) when you need the Event.
// It returns nil if fn is nil.
func DblClick(fn func(), opts ...EventOption) Item {
	if fn == nil {
		return nil
	}
	return buildEventHandler("dblclick", func(Event) { fn() }, false, opts)
}

// RightClick attaches a zero-argument contextmenu event listener shorthand
// that calls preventDefault() automatically to suppress the native browser
// context menu unless AllowDefault() is passed.
// Use h.OnRightClick(func(Event), ...) when you need the Event.
// It returns nil if fn is nil.
func RightClick(fn func(), opts ...EventOption) Item {
	if fn == nil {
		return nil
	}
	return buildEventHandler("contextmenu", func(Event) { fn() }, true, opts)
}

// Submit attaches a zero-argument form submit event listener shorthand that
// calls preventDefault() automatically.
// Use h.OnSubmit(func(Event), ...) when you need the Event or EventOptions
// (such as h.AllowDefault() or h.Stop()).
// It returns nil if fn is nil.
func Submit(fn func()) Item {
	if fn == nil {
		return nil
	}
	return buildEventHandler("submit", func(Event) { fn() }, true, nil)
}
