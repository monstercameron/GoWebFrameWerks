//go:build !js || !wasm

package testkit_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// app/events_wasm.go invokeEntry returns before preventDefault or
// stopPropagation when the handler's owner is disposed, and dispatchOnSlot
// finds no slot for an element whose owner was disposed mid-dispatch. A
// handler on an ancestor whose owner an earlier handler disposed must
// therefore be skipped, and its h.Prevent must not apply.
func TestBugfixIssue22DisposedAncestorHandlerIsSkipped(t *testing.T) {
	show := rx.New(true)
	var order []string
	dom := testkit.Mount(t, func(context.Context) h.Node {
		return h.Div(
			h.TestID("outer"),
			h.OnClick(func(h.Event) { order = append(order, "outer") }),
			h.If(show.Get, func(context.Context) h.Node {
				return h.Div(
					h.TestID("wrap"),
					h.OnClick(func(h.Event) { order = append(order, "wrap") }, h.Prevent()),
					h.Button(
						h.TestID("btn"),
						h.OnClick(func(h.Event) {
							order = append(order, "btn")
							show.Set(false)
						}),
					),
				)
			}),
		)
	})

	prevented := dom.ByTestID("btn").DispatchEvent("click", view.EventData{})

	if got, want := strings.Join(order, ">"), "btn>outer"; got != want {
		t.Fatalf("handler order = %q, want %q", got, want)
	}
	if prevented {
		t.Fatalf("prevented = %v, want false: a skipped handler must not call preventDefault", prevented)
	}
}

// A debounced call still pending when its owner is disposed never runs: the
// client stops the entry timer on owner cleanup (app/events_wasm.go
// attachHandler's slot cleanup and attachDirect's owner cleanup both call
// stopTimer).
func TestBugfixIssue22DebouncedCallDoesNotRunAfterOwnerDisposed(t *testing.T) {
	show := rx.New(true)
	var calls int
	dom := testkit.Mount(t, func(context.Context) h.Node {
		return h.Div(h.If(show.Get, func(context.Context) h.Node {
			return h.Input(
				h.TestID("i"),
				h.OnInput(func(h.Event) { calls++ }, h.Debounce(time.Hour)),
			)
		}))
	})
	clock := dom.Env().Clock()

	dom.ByTestID("i").Input("a")
	show.Set(false)
	dom.Flush()
	clock.Advance(2 * time.Hour)

	if calls != 0 {
		t.Fatalf("debounced handler ran after its owner was disposed: calls = %d, want 0", calls)
	}
}
