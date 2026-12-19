//go:build !js || !wasm

package testkit_test

import (
	"context"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// The client delays a debounced handler until the event stream goes quiet and
// rate-limits a throttled one (app/events_wasm.go:504-545). Both timers are
// driven by the fake clock, so the test advances time to see them fire.
func TestBugfixIssue22DebounceDelaysUntilClockAdvances(t *testing.T) {
	var calls int
	dom := testkit.Mount(t, func(context.Context) h.Node {
		return h.Input(h.TestID("i"), h.OnInput(func(h.Event) { calls++ }, h.Debounce(time.Hour)))
	})
	clock := dom.Env().Clock()

	dom.ByTestID("i").Input("a")
	dom.ByTestID("i").Input("ab")
	if calls != 0 {
		t.Fatalf("debounced handler ran before the delay: calls = %d, want 0", calls)
	}

	clock.Advance(time.Hour - time.Minute)
	if calls != 0 {
		t.Fatalf("debounced handler ran before the delay elapsed: calls = %d, want 0", calls)
	}
	clock.Advance(time.Minute)
	if calls != 1 {
		t.Fatalf("debounced handler after delay: calls = %d, want 1", calls)
	}
	clock.Advance(time.Hour)
	if calls != 1 {
		t.Fatalf("debounced handler fired again without input: calls = %d, want 1", calls)
	}
}

func TestBugfixIssue22ThrottleLeadingAndTrailing(t *testing.T) {
	var calls int
	dom := testkit.Mount(t, func(context.Context) h.Node {
		return h.Button(h.TestID("b"), h.OnClick(func(h.Event) { calls++ }, h.Throttle(time.Second)))
	})
	clock := dom.Env().Clock()
	btn := dom.ByTestID("b")

	btn.Click()
	if calls != 1 {
		t.Fatalf("leading throttled call: calls = %d, want 1", calls)
	}
	btn.Click()
	if calls != 1 {
		t.Fatalf("click inside the interval ran immediately: calls = %d, want 1", calls)
	}
	clock.Advance(time.Second)
	if calls != 2 {
		t.Fatalf("trailing throttled call: calls = %d, want 2", calls)
	}
	clock.Advance(time.Hour)
	if calls != 2 {
		t.Fatalf("no clicks pending, but calls = %d, want 2", calls)
	}
}
