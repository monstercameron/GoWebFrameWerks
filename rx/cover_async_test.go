//go:build !js || !wasm

package rx_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type coverTypedStringCodec struct{}

func (coverTypedStringCodec) Encode(v string) ([]byte, error) { return []byte(v), nil }
func (coverTypedStringCodec) Decode(data []byte) (string, error) {
	return string(data), nil
}

func TestCoverResourceThrowErrorAndTypedCodecAndPeek(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		// TypedCodec hydration skips initial fetch.
		rxinternal.SetBootData(root.Runtime(), "typed:1", []byte("hydrated"))
		fetched := false
		resHydrated := rx.NewResource(ctx, func(context.Context) (string, error) {
			fetched = true
			return "network", nil
		}, rx.WithKey[string]("typed:1"), rx.WithTypedCodec[string](coverTypedStringCodec{}))

		if fetched {
			t.Fatal("typed codec boot hydration unexpectedly invoked fetcher")
		}
		if v, ok := resHydrated.Ready(rx.Untracked()); !ok || v != "hydrated" {
			t.Fatalf("Ready() = (%q, %v), want (\"hydrated\", true)", v, ok)
		}
		if v, ok := resHydrated.Peek(); !ok || v != "hydrated" {
			t.Fatalf("Peek() = (%q, %v), want (\"hydrated\", true)", v, ok)
		}

		// WithThrowError escalates error to owner error handler on Get.
		var reported error
		root.SetErrorHandler(func(err error) bool { reported = err; return true })
		wantErr := errors.New("boom fetch")
		resErr := rx.NewResource(ctx, func(context.Context) (string, error) {
			return "", wantErr
		}, rx.WithThrowError[string]())

		if v, ok := resErr.Ready(rx.Untracked()); ok || v != "" {
			t.Fatalf("pending Ready() = (%q, %v), want (\"\", false)", v, ok)
		}
		if v, ok := resErr.Peek(); ok || v != "" {
			t.Fatalf("pending Peek() = (%q, %v), want (\"\", false)", v, ok)
		}
		synctest.Wait()

		_ = resErr.Get(rx.Untracked())
		if !errors.Is(reported, wantErr) {
			t.Fatalf("WithThrowError reported = %v, want %v", reported, wantErr)
		}

		// Cancel discards in-flight result.
		gate := make(chan struct{})
		resCancel := rx.NewResource(ctx, func(rctx context.Context) (string, error) {
			select {
			case <-gate:
				return "late", nil
			case <-rctx.Done():
				return "", rctx.Err()
			}
		})
		resCancel.Cancel()
		close(gate)
		synctest.Wait()
		if v, ok := resCancel.Peek(); ok || v != "" {
			t.Fatalf("cancelled resource Peek() = (%q, %v), want (\"\", false)", v, ok)
		}
		assertNoGoroutineLeaks(t)
	})
}

func TestCoverActionErrorsPanicsAndQueueCancellation(t *testing.T) {
	cases := []struct {
		name string
		mode rx.ActionConcurrency
	}{
		{name: "drop_mode_panic", mode: rx.ActionDrop},
		{name: "queue_mode_panic", mode: rx.ActionQueue},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, root := rx.NewRootContext(context.Background())
				defer root.Dispose()

				var reported error
				root.SetErrorHandler(func(err error) bool { reported = err; return true })
				boom := errors.New("action kaboom")
				act := rx.NewAction(ctx, func(context.Context, int) (int, error) {
					panic(boom)
				}, rx.WithConcurrency(tc.mode))

				act.Submit(1)
				synctest.Wait()

				if !errors.Is(reported, boom) {
					t.Fatalf("reported error = %v, want wrapping %v", reported, boom)
				}
				code, ok := errcode.CodeOf(reported)
				if !ok || code != errcode.ConcPanic {
					t.Fatalf("errcode = (%s, %v), want (%s, true)", code, ok, errcode.ConcPanic)
				}
				if got := act.Err(rx.Untracked()); !errors.Is(got, boom) {
					t.Fatalf("act.Err() = %v, want wrapping %v", got, boom)
				}
				if act.Pending(rx.Untracked()) {
					t.Fatalf("act.Pending() = true after panic, want false")
				}
				assertNoGoroutineLeaks(t)
			})
		})
	}

	t.Run("action_queue_error_and_latest_cancel", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			defer root.Dispose()

			wantErr := errors.New("step failed")
			var orderMu sync.Mutex
			var orderRaw []int
			act := rx.NewAction(ctx, func(_ context.Context, n int) (int, error) {
				orderMu.Lock()
				orderRaw = append(orderRaw, n)
				orderMu.Unlock()
				if n == 2 {
					return 0, wantErr
				}
				return n * 10, nil
			}, rx.WithConcurrency(rx.ActionQueue))

			act.Submit(1)
			act.Submit(2)
			synctest.Wait()

			orderMu.Lock()
			order := append([]int(nil), orderRaw...)
			orderMu.Unlock()
			if len(order) != 2 || order[0] != 1 || order[1] != 2 {
				t.Fatalf("queue order = %v, want [1 2]", order)
			}
			if got := act.Err(rx.Untracked()); !errors.Is(got, wantErr) {
				t.Fatalf("act.Err() = %v, want %v", got, wantErr)
			}
			assertNoGoroutineLeaks(t)
		})
	})
}

func TestCoverTimersDebouncerThrottlerAndMapHelpers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// MapRead and MapGetter including nil guards.
		sig := rx.New(3)
		mapped := rx.MapRead(sig, func(v int) int { return v * 5 })
		if got, want := mapped(rx.Untracked()), 15; got != want {
			t.Fatalf("MapRead = %d, want %d", got, want)
		}
		if got := rx.MapRead[int, int](nil, func(v int) int { return v })(rx.Untracked()); got != 0 {
			t.Fatalf("MapRead(nil) = %d, want 0", got)
		}
		chained := rx.MapGetter(mapped, func(v int) int { return v + 1 })
		if got, want := chained(rx.Untracked()), 16; got != want {
			t.Fatalf("MapGetter = %d, want %d", got, want)
		}
		if got := rx.MapGetter[int, int](nil, func(v int) int { return v })(rx.Untracked()); got != 0 {
			t.Fatalf("MapGetter(nil) = %d, want 0", got)
		}

		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		// Debouncer: Trigger -> Flush -> Cancel -> negative delay -> disposed.
		var nilDeb *rx.Debouncer
		nilDeb.Trigger()
		nilDeb.Cancel()
		if nilDeb.Flush() || nilDeb.Pending() {
			t.Fatal("nil Debouncer reported pending/flushed")
		}

		var debCalls atomic.Int64
		// A negative delay is clamped to zero, so the timer is already due when
		// Trigger returns and may fire before the next statement runs. Assert only
		// the settled outcome (after fake time has advanced), never Pending or
		// Cancel against a zero-delay timer.
		zeroDeb := rx.NewDebouncer(ctx, -5*time.Millisecond, func() { debCalls.Add(1) })
		if zeroDeb.Flush() {
			t.Fatal("Flush on idle Debouncer returned true")
		}
		zeroDeb.Trigger()
		coverSettle()
		if debCalls.Load() != 1 || zeroDeb.Pending() {
			t.Fatalf("clamped-delay Debouncer = (calls=%d, pending=%v), want (1, false)", debCalls.Load(), zeroDeb.Pending())
		}

		// With a positive delay the fake clock cannot advance until the test
		// blocks, so Pending, Flush and Cancel are deterministic.
		deb := rx.NewDebouncer(ctx, 10*time.Millisecond, func() { debCalls.Add(1) })
		deb.Trigger()
		if !deb.Pending() {
			t.Fatal("Debouncer.Pending() = false after Trigger")
		}
		if !deb.Flush() || debCalls.Load() != 2 || deb.Pending() {
			t.Fatalf("Flush() = (calls=%d, pending=%v), want (2, false)", debCalls.Load(), deb.Pending())
		}
		deb.Trigger()
		deb.Cancel()
		time.Sleep(20 * time.Millisecond)
		synctest.Wait()
		if debCalls.Load() != 2 {
			t.Fatalf("cancelled Debouncer fired: calls=%d, want 2", debCalls.Load())
		}

		// Debounce helper with nil fn is safe no-op; real fn coalesces.
		rx.Debounce(ctx, 10*time.Millisecond, nil)()
		var dbHelperCalls atomic.Int64
		trig := rx.Debounce(ctx, 20*time.Millisecond, func() { dbHelperCalls.Add(1) })
		trig()
		trig()
		time.Sleep(25 * time.Millisecond)
		synctest.Wait()
		if dbHelperCalls.Load() != 1 {
			t.Fatalf("Debounce helper calls = %d, want 1", dbHelperCalls.Load())
		}

		// Throttler: leading, trailing, Cancel, interval <= 0, canceled context.
		var nilTh *rx.Throttler
		nilTh.Trigger()
		nilTh.Cancel()

		var thCalls atomic.Int64
		th := rx.NewThrottler(ctx, 50*time.Millisecond, func() { thCalls.Add(1) })
		th.Trigger() // leading -> 1
		th.Trigger() // schedules trailing
		if thCalls.Load() != 1 {
			t.Fatalf("leading throttle calls = %d, want 1", thCalls.Load())
		}
		time.Sleep(60 * time.Millisecond)
		synctest.Wait()
		if thCalls.Load() != 2 {
			t.Fatalf("trailing throttle calls = %d, want 2", thCalls.Load())
		}
		// Let the post-trailing cooldown window expire so next Trigger fires leading.
		time.Sleep(60 * time.Millisecond)
		synctest.Wait()
		th.Trigger() // leading -> 3
		th.Trigger() // trailing queued
		th.Cancel()  // cancels trailing
		time.Sleep(60 * time.Millisecond)
		synctest.Wait()
		if thCalls.Load() != 3 {
			t.Fatalf("cancelled throttle calls = %d, want 3", thCalls.Load())
		}

		// Zero-interval throttler invokes immediately every time.
		var zeroCalls atomic.Int64
		rx.Throttle(ctx, 0, nil)()
		zeroTrig := rx.Throttle(ctx, 0, func() { zeroCalls.Add(1) })
		zeroTrig()
		zeroTrig()
		if zeroCalls.Load() != 2 {
			t.Fatalf("zero-interval throttle calls = %d, want 2", zeroCalls.Load())
		}

		// Disposed owner/context skips Debouncer/Throttler.
		deadCtx, deadOwner := rx.NewRootContext(context.Background())
		deadOwner.Dispose()
		deadDeb := rx.NewDebouncer(deadCtx, time.Millisecond, func() { t.Fatal("dead debouncer ran") })
		deadDeb.Trigger()
		if deadDeb.Flush() {
			t.Fatal("dead debouncer Flush returned true")
		}
		deadTh := rx.NewThrottler(deadCtx, time.Millisecond, func() { t.Fatal("dead throttler ran") })
		deadTh.Trigger()
		assertNoGoroutineLeaks(t)
	})
}

func TestCoverControllersLifecycleAndPanic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())

		// ClockController nil safety and non-positive interval.
		var nilClock *rx.ClockController
		nilClock.Connect(nil)
		nilClock.Disconnect()
		if !nilClock.Now(rx.Untracked()).IsZero() {
			t.Fatalf("nil ClockController.Now = %v, want zero", nilClock.Now(rx.Untracked()))
		}
		clk := rx.UseController(ctx, rx.NewClockController(0))
		if clk.Now(rx.Untracked()).IsZero() {
			t.Fatal("connected ClockController.Now is zero")
		}

		// AsyncTaskController nil safety, Cancel, Disconnect, panic -> ConcPanic.
		var nilTask *rx.AsyncTaskController[string]
		nilTask.Connect(nil)
		nilTask.Cancel()
		nilTask.Disconnect()
		nilTask.Run()
		if nilTask.Value(rx.Untracked()) != "" || nilTask.Loading(rx.Untracked()) || nilTask.Err(rx.Untracked()) != nil {
			t.Fatal("nil AsyncTaskController returned non-zero state")
		}

		var reported error
		root.SetErrorHandler(func(err error) bool { reported = err; return true })
		boom := errors.New("task panic")
		task := rx.UseController(ctx, rx.NewAsyncTaskController(func(tctx context.Context) (string, error) {
			panic(boom)
		}))
		task.Run()
		synctest.Wait()
		if code, ok := errcode.CodeOf(reported); !ok || code != errcode.ConcPanic {
			t.Fatalf("task panic errcode = (%s, %v), want (%s, true)", code, ok, errcode.ConcPanic)
		}
		if task.Loading(rx.Untracked()) || !errors.Is(task.Err(rx.Untracked()), boom) {
			t.Fatalf("after panic: loading=%v err=%v", task.Loading(rx.Untracked()), task.Err(rx.Untracked()))
		}

		// Cancel suppresses in-flight result.
		gate := make(chan struct{})
		slow := rx.UseController(ctx, rx.NewAsyncTaskController(func(tctx context.Context) (string, error) {
			select {
			case <-gate:
				return "stale", nil
			case <-tctx.Done():
				return "", tctx.Err()
			}
		}))
		slow.Run()
		slow.Cancel()
		close(gate)
		synctest.Wait()
		if slow.Value(rx.Untracked()) != "" || slow.Loading(rx.Untracked()) {
			t.Fatalf("cancelled task state = (val=%q, loading=%v), want (\"\", false)", slow.Value(rx.Untracked()), slow.Loading(rx.Untracked()))
		}

		// UseController without Owner cancels via context.
		cctx, cancel := context.WithCancel(context.Background())
		var dc *rx.ClockController = rx.NewClockController(10 * time.Millisecond)
		rx.UseController(cctx, dc)
		cancel()
		synctest.Wait()

		root.Dispose()
		assertNoGoroutineLeaks(t)
	})
}

func TestCoverTransitionSupersessionAndNoOwner(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		// Nil TransitionController safety via WithTransitions(nil).
		if rx.WithTransitions(nil) != nil {
			t.Fatal("WithTransitions(nil) != nil")
		}
		if rx.IsPending(nil).Peek() {
			t.Fatal("IsPending(nil) = true, want false")
		}

		// Nil fn is safe no-op.
		rx.Transition(ctx, nil)
		rx.TransitionCancellable(ctx, nil)

		// Supersession: first transition is replaced before running. A zero-delay
		// flush timer may run between two top-level Transition calls, so both are
		// enqueued from inside a running transition: the controller is flushing,
		// cannot re-arm its timer, and the next flush sees both items queued.
		out := rx.New(0)
		var firstRan, secondRan atomic.Bool
		rx.Transition(ctx, func() {
			rx.TransitionCancellable(ctx, func(stale func() bool) {
				firstRan.Store(true)
				if !stale() {
					out.Set(1)
				}
			})
			rx.TransitionCancellable(ctx, func(stale func() bool) {
				secondRan.Store(true)
				if !stale() {
					out.Set(2)
				}
			})
		})
		coverSettle()
		if firstRan.Load() || !secondRan.Load() || out.Peek() != 2 {
			t.Fatalf("supersession: first=%v second=%v out=%d, want (false, true, 2)", firstRan.Load(), secondRan.Load(), out.Peek())
		}

		// No-owner TransitionCancellable runs on normal ctx, skips canceled ctx.
		var noOwnerRan bool
		rx.TransitionCancellable(context.Background(), func(stale func() bool) {
			noOwnerRan = !stale()
		})
		coverSettle()
		if !noOwnerRan {
			t.Fatal("no-owner TransitionCancellable did not run")
		}

		deadCtx, deadCancel := context.WithCancel(context.Background())
		deadCancel()
		rx.TransitionCancellable(deadCtx, func(func() bool) {
			t.Fatal("cancelled no-owner transition ran")
		})
		synctest.Wait()

		// WithTransitions on already-canceled ctx does not schedule work.
		tCtx := rx.WithTransitions(deadCtx)
		rx.Transition(tCtx, func() { t.Fatal("disposed WithTransitions ran") })
		synctest.Wait()

		// Isolated WithTransitions scope queues plain Transition callbacks in FIFO
		// order inside a single Batch while IsPending flips true -> false. A gate
		// transition keeps the controller flushing, so the queued callbacks cannot
		// be picked up by the zero-delay flush timer before the assertions run.
		isoCtx := rx.WithTransitions(ctx)
		a := rx.New(0)
		b := rx.New(0)
		var order []string
		var seen []int
		rx.WatchSync(isoCtx, func(tr *rx.Track) {
			seen = append(seen, a.Get(tr)+b.Get(tr))
		})
		gate := make(chan struct{})
		rx.Transition(isoCtx, func() { <-gate })
		synctest.Wait()
		rx.Transition(isoCtx, func() {
			order = append(order, "first")
			a.Set(10)
		})
		rx.Transition(isoCtx, func() {
			order = append(order, "second")
			b.Set(20)
		})
		if !rx.IsPending(isoCtx).Peek() {
			t.Fatal("IsPending(isoCtx) = false with queued transitions, want true")
		}
		if rx.IsPending(ctx).Peek() {
			t.Fatal("parent IsPending(ctx) = true for isolated WithTransitions scope, want false")
		}
		close(gate)
		synctest.Wait()
		if len(order) != 2 || order[0] != "first" || order[1] != "second" {
			t.Fatalf("plain Transition order = %v, want [first second]", order)
		}
		if len(seen) != 2 || seen[0] != 0 || seen[1] != 30 {
			t.Fatalf("plain Transition batching observed = %v, want [0 30]", seen)
		}
		if rx.IsPending(isoCtx).Peek() {
			t.Fatal("IsPending(isoCtx) = true after transitions completed, want false")
		}

		// Transition and TransitionCancellable on nil ctx fall back to ownerless execution.
		var nilRan, nilCancelRan atomic.Bool
		rx.Transition(nil, func() { nilRan.Store(true) })
		rx.TransitionCancellable(nil, func(stale func() bool) { nilCancelRan.Store(!stale()) })
		coverSettle()
		if !nilRan.Load() || !nilCancelRan.Load() {
			t.Fatalf("nil-ctx transitions: ran=%v cancelRan=%v, want (true, true)", nilRan.Load(), nilCancelRan.Load())
		}

		// TransitionCancellable in isolated scope supersedes earlier cancellable work
		// while preserving queued plain Transition work.
		iso2 := rx.WithTransitions(ctx)
		var events []string
		gate2 := make(chan struct{})
		rx.Transition(iso2, func() { <-gate2 })
		synctest.Wait()
		rx.Transition(iso2, func() { events = append(events, "plain") })
		rx.TransitionCancellable(iso2, func(stale func() bool) {
			events = append(events, "c1:"+coverBoolLabel(stale()))
		})
		rx.TransitionCancellable(iso2, func(stale func() bool) {
			events = append(events, "c2:"+coverBoolLabel(stale()))
		})
		close(gate2)
		synctest.Wait()
		if len(events) != 2 || events[0] != "plain" || events[1] != "c2:fresh" {
			t.Fatalf("mixed Transition/TransitionCancellable events = %v, want [plain c2:fresh]", events)
		}

		// Disposed owner skips queued plain Transition and clears IsPending.
		// The queued callback sits behind a running gate transition, so it cannot
		// have started when Dispose runs.
		dispCtx, dispOwner := rx.NewRootContext(context.Background())
		gate3 := make(chan struct{})
		rx.Transition(dispCtx, func() { <-gate3 })
		synctest.Wait()
		rx.Transition(dispCtx, func() { t.Error("disposed Transition ran") })
		dispOwner.Dispose()
		close(gate3)
		synctest.Wait()
		if rx.IsPending(dispCtx).Peek() {
			t.Fatal("IsPending(dispCtx) = true after Dispose, want false")
		}
		assertNoGoroutineLeaks(t)
	})
}

// coverSettle lets every timer that is due, including zero-delay ones, fire and
// every resulting goroutine finish. synctest.Wait alone does not promise that a
// zero-delay timer has already run, so fake time is advanced first.
func coverSettle() {
	time.Sleep(time.Millisecond)
	synctest.Wait()
}

func coverBoolLabel(stale bool) string {
	if stale {
		return "stale"
	}
	return "fresh"
}

func TestCoverAutoSaveFlushSaveNowAndContextCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		rootCtx, root := rx.NewRootContext(ctx)
		defer root.Dispose()
		defer cancel()

		val := rx.New("v0")
		var saved []string
		entered := make(chan struct{})
		release := make(chan struct{})
		first := true

		ctrl := rx.AutoSave(rootCtx, val.Get, func(sctx context.Context, v string) error {
			if first {
				first = false
				close(entered)
				select {
				case <-release:
				case <-sctx.Done():
					return sctx.Err()
				}
			}
			saved = append(saved, v)
			return nil
		}, 100*time.Millisecond)

		// Idle Flush is a no-op.
		ctrl.Flush()
		if len(saved) != 0 {
			t.Fatalf("idle Flush saved %v, want empty", saved)
		}

		// Trigger first save in a goroutine, queue a second via SaveNow, then release.
		val.Set("v1")
		doneFirst := make(chan struct{})
		go func() {
			defer close(doneFirst)
			ctrl.SaveNow()
		}()
		<-entered

		val.Set("v2")
		doneFlush := make(chan struct{})
		go func() {
			defer close(doneFlush)
			ctrl.Flush()
		}()
		synctest.Wait()
		close(release)
		<-doneFirst
		<-doneFlush
		synctest.Wait()

		if len(saved) < 2 || saved[len(saved)-1] != "v2" {
			t.Fatalf("saved = %v, want trailing v2 after queued Flush", saved)
		}
		assertNoGoroutineLeaks(t)
	})
}
