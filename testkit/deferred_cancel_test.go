//go:build !js || !wasm

package testkit

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
)

// lateCtx reports cancellation through Err but never closes Done, which models
// a caller whose cancellation the invoking goroutine has not yet observed.
type lateCtx struct {
	context.Context
	cancelled atomic.Bool
}

func (c *lateCtx) Done() <-chan struct{} { return nil }

func (c *lateCtx) Err() error {
	if c.cancelled.Load() {
		return context.Canceled
	}
	return nil
}

func TestDeferredCallResolveSkipsCancelledWaiter(t *testing.T) {
	d := newDeferredCall[int, string](nil)

	type result struct {
		val string
		err error
	}
	first := &lateCtx{Context: context.Background()}
	firstCh := make(chan result, 1)
	go func() {
		v, err := d.invoke(first, 1)
		firstCh <- result{v, err}
	}()
	for len(d.Calls()) < 1 {
		// The call is registered under d.mu in invoke before it blocks.
	}
	secondCh := make(chan result, 1)
	go func() {
		v, err := d.invoke(context.Background(), 2)
		secondCh <- result{v, err}
	}()
	for len(d.Calls()) < 2 {
	}

	first.cancelled.Store(true)
	d.Resolve("second")

	if got := <-secondCh; got.err != nil || got.val != "second" {
		t.Errorf("second caller got (%q, %v), want (%q, nil)", got.val, got.err, "second")
	}
	if got := <-firstCh; !errors.Is(got.err, context.Canceled) {
		t.Errorf("first caller error = %v, want %v", got.err, context.Canceled)
	}
}
