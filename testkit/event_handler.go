//go:build !js || !wasm

package testkit

import (
	"context"
	"runtime/debug"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// bindEventHandler prepares an h.On* handler for dispatch. The handler is
// bound to the owner it was mounted under, so its panics are routed the way
// the client does (app/events_wasm.go execUserHandler and handleRecoveredPanic):
// reported to the nearest owner error handler, so an h.ErrorBoundary renders
// its fallback. A panic no owner handles is re-raised so the test sees it.
// Debounce and Throttle are applied on the fake clock, mirroring
// app/events_wasm.go:504-545.
//
// A handler whose owner is disposed is skipped, as app/events_wasm.go
// invokeEntry does (`if e.owner != nil && e.owner.Disposed() { return }`).
// Like the client, the check runs when each handler is reached, so a handler
// on an ancestor is skipped when an earlier handler in the same dispatch
// disposed its owner. Prevent and Stop are applied only for a live handler,
// as in invokeEntry, so a skipped handler cannot cancel the default action.
// A debounced or throttled call that fires after the owner is disposed does
// not run either, matching the client's stopTimer on owner cleanup.
func (d *TestDOM) bindEventHandler(ctx context.Context, hnd view.EventHandler) view.EventHandler {
	if hnd.Fn == nil {
		return hnd
	}
	owner, _ := rx.OwnerFromContext(ctx)
	live := func() bool { return owner == nil || !owner.Disposed() }
	fn := hnd.Fn
	run := func(data view.EventData) {
		if !live() {
			return
		}
		defer func() {
			r := recover()
			if r == nil {
				return
			}
			pe := &app.PanicError{Value: r, Stack: debug.Stack()}
			if owner != nil && owner.ReportError(pe) {
				return
			}
			panic(r)
		}()
		fn(data)
	}

	clock := d.env.clock
	switch {
	case hnd.Debounce > 0:
		hnd.Fn = debounceEvent(clock, hnd.Debounce, run)
	case hnd.Throttle > 0:
		hnd.Fn = throttleEvent(clock, hnd.Throttle, run)
	default:
		hnd.Fn = run
	}

	// Prevent and Stop are applied by the wrapper, after the liveness check,
	// instead of by the dispatch loop before the handler is called.
	prevent, stop, inner := hnd.Prevent, hnd.Stop, hnd.Fn
	hnd.Prevent, hnd.Stop = false, false
	hnd.Fn = func(data view.EventData) {
		if !live() {
			return
		}
		// The handler's copy of data must already report DefaultPrevented, so
		// set it here as well as calling PreventFn, which updates the
		// dispatcher's copy only.
		if prevent {
			data.DefaultPrevented = true
			if data.PreventFn != nil {
				data.PreventFn()
			}
		}
		if stop && data.StopFn != nil {
			data.StopFn()
		}
		inner(data)
	}
	return hnd
}

// debounceEvent returns a handler that runs fn once, delay after the most
// recent event, with that event's data (app/events_wasm.go:504-516).
func debounceEvent(clock *FakeClock, delay time.Duration, fn func(view.EventData)) func(view.EventData) {
	var (
		mu     sync.Mutex
		cancel func() bool
	)
	return func(data view.EventData) {
		mu.Lock()
		defer mu.Unlock()
		if cancel != nil {
			cancel()
		}
		cancel = clock.afterFunc(delay, func() { fn(data) })
	}
}

// throttleEvent returns a handler that runs fn at most once per interval: the
// first event runs at once, later events inside the interval keep only the
// latest data and run as one trailing call (app/events_wasm.go:518-545).
func throttleEvent(clock *FakeClock, interval time.Duration, fn func(view.EventData)) func(view.EventData) {
	var (
		mu        sync.Mutex
		ran       bool
		lastRun   time.Time
		throttled bool
		pending   view.EventData
	)
	return func(data view.EventData) {
		mu.Lock()
		now := clock.Now()
		if !throttled && (!ran || now.Sub(lastRun) >= interval) {
			ran, lastRun = true, now
			mu.Unlock()
			fn(data)
			return
		}
		pending = data
		if !throttled {
			throttled = true
			rem := interval - now.Sub(lastRun)
			if rem < 0 {
				rem = interval
			}
			clock.afterFunc(rem, func() {
				mu.Lock()
				throttled = false
				lastRun = clock.Now()
				trailing := pending
				pending = view.EventData{}
				mu.Unlock()
				fn(trailing)
			})
		}
		mu.Unlock()
	}
}
