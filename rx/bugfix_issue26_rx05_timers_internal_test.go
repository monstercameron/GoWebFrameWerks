package rx

import (
	"context"
	"testing"
	"time"
)

// rx05Timeout bounds how long a test waits for a callback before it reports a deadlock.
// It is a select deadline, not a sleep, so a passing test finishes as soon as the callback runs.
const rx05Timeout = 5 * time.Second

// TestBugfixIssue26RX05DebouncerStaleFireDoesNotRun covers a timer that became due before
// Cancel and reached the debouncer only after Cancel: the fire carries the generation it was
// armed with, so Cancel must make that fire a no-op.
func TestBugfixIssue26RX05DebouncerStaleFireDoesNotRun(t *testing.T) {
	t.Parallel()
	ctx, root := NewRootContext(context.Background())
	t.Cleanup(root.Dispose)

	var calls int
	d := NewDebouncer(ctx, time.Hour, func() { calls++ })
	d.Trigger()
	d.mu.Lock()
	armed := d.gen
	d.mu.Unlock()

	d.Cancel()
	d.fire(armed)

	if calls != 0 {
		t.Fatalf("callback calls after Cancel = %d, want 0", calls)
	}
	if d.Pending() {
		t.Fatal("Pending() = true after Cancel, want false")
	}
}

// TestBugfixIssue26RX05ThrottlerStaleCooldownEndDoesNotRun is the Throttler counterpart: a
// trailing-edge cooldown end armed before Cancel must not invoke fn after Cancel.
func TestBugfixIssue26RX05ThrottlerStaleCooldownEndDoesNotRun(t *testing.T) {
	t.Parallel()
	ctx, root := NewRootContext(context.Background())
	t.Cleanup(root.Dispose)

	var calls int
	th := NewThrottler(ctx, time.Hour, func() { calls++ })
	th.Trigger() // leading edge: fn runs once
	th.Trigger() // inside the cooldown: schedules a trailing call
	th.mu.Lock()
	armed := th.gen
	th.mu.Unlock()

	th.Cancel()
	th.onCooldownEnd(armed)

	if calls != 1 {
		t.Fatalf("callback calls = %d, want 1 (leading edge only)", calls)
	}
}

// TestBugfixIssue26RX05DebouncerCallbackCancelsOwnDebouncer checks that a callback may call
// Cancel on the debouncer that invoked it. Cancel must return rather than wait for the
// running callback, which would deadlock.
func TestBugfixIssue26RX05DebouncerCallbackCancelsOwnDebouncer(t *testing.T) {
	t.Parallel()
	ctx, root := NewRootContext(context.Background())
	t.Cleanup(root.Dispose)

	done := make(chan struct{})
	var d *Debouncer
	d = NewDebouncer(ctx, 0, func() {
		d.Cancel()
		close(done)
	})
	d.Trigger()

	select {
	case <-done:
	case <-time.After(rx05Timeout):
		t.Fatal("callback calling Cancel on its own Debouncer did not return")
	}
}

// TestBugfixIssue26RX05DebouncerCallbackRearmsOwnDebouncer checks that a callback may call
// Trigger on its own Debouncer and that the re-armed call runs.
func TestBugfixIssue26RX05DebouncerCallbackRearmsOwnDebouncer(t *testing.T) {
	t.Parallel()
	ctx, root := NewRootContext(context.Background())
	t.Cleanup(root.Dispose)

	second := make(chan struct{})
	calls := 0
	var d *Debouncer
	d = NewDebouncer(ctx, 0, func() {
		calls++
		if calls == 1 {
			d.Trigger()
			return
		}
		close(second)
	})
	d.Trigger()

	select {
	case <-second:
	case <-time.After(rx05Timeout):
		t.Fatalf("re-armed callback did not run; calls so far = %d", calls)
	}
}
