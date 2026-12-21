package h

import (
	"context"
	"strconv"
	"sync/atomic"

	"github.com/monstercameron/GoWebFrameWerks/internal/devcomp"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// ForEach renders a keyed list using LIS minimal DOM moves without requiring
// an unused index rx.Read[int] parameter in the row renderer.
func ForEach[K comparable, T any](list *rx.KeyedList[K, T], render func(ctx context.Context, item rx.Read[T]) Node) Node {
	if list == nil || render == nil {
		return None()
	}
	return forKeyed(list, func(rowCtx context.Context, item rx.Read[T], _ rx.Read[int]) Node {
		return render(rowCtx, item)
	}, devcomp.New("for-row", render))
}

// ForValues renders a plain reactive slice without requiring a key function, index
// parameter, or rx.Read wrapper. Generation-scoped keys ensure changed elements
// re-render cleanly when the slice updates.
func ForValues[T any](items rx.Getter[[]T], render func(ctx context.Context, item T) Node) Node {
	if items == nil || render == nil {
		return None()
	}
	fi := devcomp.New("for-row", render)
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
						if devhook.Enabled {
							id := devcomp.Enter(rowCtx, fi, "", false)
							return devcomp.Exit(id, render(rowCtx, it))
						}
						return render(rowCtx, it)
					},
				}
			}
			return rows
		},
	}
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
// Use h.OnDblClick(func(Event), opts...) when you need the Event or an
// EventOption.
// It returns nil if fn is nil.
func DblClick(fn func()) Item {
	if fn == nil {
		return nil
	}
	return buildEventHandler("dblclick", func(Event) { fn() }, false, nil)
}

// RightClick attaches a zero-argument contextmenu event listener shorthand
// that calls preventDefault() automatically to suppress the native browser
// context menu.
// Use h.OnRightClick(func(Event), opts...) when you need the Event or an
// EventOption such as AllowDefault().
// It returns nil if fn is nil.
func RightClick(fn func()) Item {
	if fn == nil {
		return nil
	}
	return buildEventHandler("contextmenu", func(Event) { fn() }, true, nil)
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
