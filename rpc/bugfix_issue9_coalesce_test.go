//go:build !js || !wasm

package rpc

import (
	"context"
	"net/http"
	"testing"
	"time"
)

// TestBugfixIssue9IdempotencyCoalescesInFlight covers #9 item 6: a second
// request with the same Idempotency-Key that arrives while the first is still
// running must wait for it (or give up with its own context), not run the
// handler a second time.
func TestBugfixIssue9IdempotencyCoalescesInFlight(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan struct{}, 4)
	calls := 0
	next := func(context.Context, *Call, any) (any, error) {
		calls++
		if calls == 1 {
			entered <- struct{}{}
		}
		if calls == 1 {
			<-release
		}
		return "ok", nil
	}
	mw := IdempotencyMiddleware(NewMemoryIdempotencyStore(), time.Minute)(next)
	call := &Call{Name: "bugfix.issue9.coalesce", Headers: http.Header{"Idempotency-Key": {"key-c"}}}

	firstDone := make(chan struct{})
	var firstVal any
	var firstErr error
	go func() {
		defer close(firstDone)
		firstVal, firstErr = mw(context.Background(), call, nil)
	}()
	<-entered

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	_, _ = mw(cancelled, call, nil)
	if calls != 1 {
		t.Fatalf("handler calls during in-flight duplicate got %d, want 1", calls)
	}

	close(release)
	<-firstDone
	if firstErr != nil || firstVal != "ok" {
		t.Fatalf("first call got (%v, %v), want (ok, nil)", firstVal, firstErr)
	}
	if _, err := mw(context.Background(), call, nil); err != nil || calls != 1 {
		t.Fatalf("replay after completion got err=%v calls=%d, want nil and 1", err, calls)
	}
}
