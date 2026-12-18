package h

import (
	"context"
	"strconv"
	"sync/atomic"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Text binds a reactive string getter directly to a single DOM Text node.
// Shorthand for h.BindText(fn).
func Text(fn func(*rx.Track) string) Node {
	return BindText(fn)
}

// FieldText projects a field from a reactive rx.Read[T] directly into a
// reactive text node without func(t *rx.Track) string boilerplate.
func FieldText[T any](r rx.Read[T], get func(T) string) Node {
	if r == nil || get == nil {
		return None()
	}
	return BindText(rx.MapRead(r, get))
}

// ForEach renders a keyed list using LIS minimal DOM moves without requiring
// an unused index rx.Read[int] parameter in the row renderer.
func ForEach[K comparable, T any](list *rx.KeyedList[K, T], render func(ctx context.Context, item rx.Read[T]) Node) Node {
	if list == nil || render == nil {
		return None()
	}
	return For(list, func(rowCtx context.Context, item rx.Read[T], _ rx.Read[int]) Node {
		return render(rowCtx, item)
	})
}

// Each renders a plain reactive slice without requiring a key function, index
// parameter, or rx.Read wrapper. Generation-scoped keys ensure changed elements
// re-render cleanly when the slice updates.
func Each[T any](items rx.Getter[[]T], render func(ctx context.Context, item T) Node) Node {
	if items == nil || render == nil {
		return None()
	}
	var gen atomic.Uint64
	return &view.ForNode{
		Rows: func(tok view.TrackToken) []view.ForRow {
			cur := items(toTrack(tok))
			prefix := strconv.FormatUint(gen.Add(1), 10) + ":"
			rows := make([]view.ForRow, len(cur))
			for i, item := range cur {
				it := item
				rows[i] = view.ForRow{
					Key: prefix + strconv.Itoa(i),
					Render: func(rowCtx context.Context) Node {
						return render(rowCtx, it)
					},
				}
			}
			return rows
		},
	}
}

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
