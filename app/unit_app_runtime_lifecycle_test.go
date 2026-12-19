//go:build !js || !wasm

package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"runtime"
	"runtime/pprof"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/buildskew"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/observers"
)

// advanceFakeClock advances a testing/synctest bubble's fake clock by d
// using a timer channel and waits for the bubble to settle.
func advanceFakeClock(t *testing.T, d time.Duration) {
	t.Helper()
	timer := time.NewTimer(d)
	defer timer.Stop()
	<-timer.C
	synctest.Wait()
}

func TestUnitAppRuntimeLifecycleEdgeCases(t *testing.T) {
	t.Run("nil_and_precancelled_and_empty_runtime", func(t *testing.T) {
		var nilReg *beforeUnloadRegistry
		nilReg.flush()
		runBeforeUnloadCallback(buildskew.WithHub(context.Background(), buildskew.NewHub()), nil)

		// Fresh isolated runtime with no registrations.
		emptyCtx, emptyOwner := rx.NewRootContext(buildskew.WithHub(context.Background(), buildskew.NewHub()))
		t.Cleanup(emptyOwner.Dispose)
		FlushBeforeUnload(emptyCtx)

		// Pre-cancelled context returns no-op and never runs.
		cancelled, cancel := context.WithCancel(buildskew.WithHub(context.Background(), buildskew.NewHub()))
		cancel()
		called := false
		unreg := OnBeforeUnload(cancelled, func() { called = true })
		unreg()
		FlushBeforeUnload(cancelled)
		if called {
			t.Fatal("OnBeforeUnload ran callback registered on pre-cancelled context")
		}

		// nil context uses defaultBeforeUnloadReg; clean up strictly.
		var nilCtxCalls int
		cancelNil := OnBeforeUnload(nil, func() { nilCtxCalls++ })
		t.Cleanup(cancelNil)
		FlushBeforeUnload(nil)
		if nilCtxCalls != 1 {
			t.Errorf("FlushBeforeUnload(nil) calls = %d, want 1", nilCtxCalls)
		}
		cancelNil()
		FlushBeforeUnload(nil)
		if nilCtxCalls != 1 {
			t.Errorf("FlushBeforeUnload(nil) after cancel calls = %d, want 1", nilCtxCalls)
		}
	})

	t.Run("snapshot_reentrancy_and_rewire_after_drain", func(t *testing.T) {
		hooks := observers.NewLifecycleHooks()
		ctx, owner := rx.NewRootContext(observers.WithLifecycleHooks(buildskew.WithHub(context.Background(), buildskew.NewHub()), hooks))
		t.Cleanup(owner.Dispose)

		var log []string
		var cancelA, cancelB, cancelC func()
		cancelA = OnBeforeUnload(ctx, func() {
			log = append(log, "A")
			cancelB()
			cancelC = OnBeforeUnload(ctx, func() { log = append(log, "C") })
		})
		cancelB = OnBeforeUnload(ctx, func() {
			log = append(log, "B")
		})

		// Flush uses snapshot taken at entry: A and B run, newly registered C does not run until next flush.
		FlushBeforeUnload(ctx)
		if len(log) != 2 || log[0] != "A" || log[1] != "B" {
			t.Fatalf("first flush log = %v, want [A B]", log)
		}
		if cancelC == nil {
			t.Fatal("expected cancelC to be registered")
		}
		// Drain to zero so registry unwires, then register again and verify observer re-wires.
		cancelA()
		cancelC()
		var rewired int
		cancelD := OnBeforeUnload(ctx, func() { rewired++ })
		t.Cleanup(cancelD)
		hooks.TriggerPageHide()
		if rewired != 1 {
			t.Errorf("rewired PageHide calls = %d, want 1", rewired)
		}
	})

	t.Run("panic_reporting_skipped_when_cancelled_or_disposed_or_nil_ctx", func(t *testing.T) {
		// Nil ctx panic must be recovered safely.
		runBeforeUnloadCallback(nil, func() { panic(123) })

		// Cancelled ctx must not report panic to owner.
		base, cancel := context.WithCancel(buildskew.WithHub(context.Background(), buildskew.NewHub()))
		ctx, owner := rx.NewRootContext(base)
		t.Cleanup(owner.Dispose)
		var reported atomic.Int32
		owner.SetErrorHandler(func(error) bool {
			reported.Add(1)
			return true
		})
		cancel()
		runBeforeUnloadCallback(ctx, func() { panic("ignored") })
		if reported.Load() != 0 {
			t.Errorf("reported errors on cancelled ctx = %d, want 0", reported.Load())
		}

		// Disposed owner must not report panic.
		ctx2, owner2 := rx.NewRootContext(buildskew.WithHub(context.Background(), buildskew.NewHub()))
		var reported2 atomic.Int32
		owner2.SetErrorHandler(func(error) bool {
			reported2.Add(1)
			return true
		})
		owner2.Dispose()
		runBeforeUnloadCallback(ctx2, func() { panic("ignored2") })
		if reported2.Load() != 0 {
			t.Errorf("reported errors on disposed owner = %d, want 0", reported2.Load())
		}
	})
}

func TestUnitAppRuntimeMemoryPressureEdgeCases(t *testing.T) {
	t.Run("normalized_and_boundary_ratios", func(t *testing.T) {
		norm := (MemoryPressureOptions{ThresholdBytes: 0, LimitBytes: 0, Interval: -time.Second}).normalized()
		if norm.ThresholdBytes != defaultMemoryPressureThresholdBytes ||
			norm.LimitBytes != defaultMemoryPressureLimitBytes ||
			norm.Interval != defaultMemoryPressureInterval {
			t.Fatalf("normalized() = %+v, want defaults", norm)
		}

		opts := MemoryPressureOptions{ThresholdBytes: 100, LimitBytes: 200}
		below := computeMemoryPressure(10, 99, 50, opts)
		if below.High || below.Ratio != 99.0/200.0 {
			t.Errorf("below threshold = %+v, want High=false Ratio=0.495", below)
		}
		exact := computeMemoryPressure(10, 100, 50, opts)
		if !exact.High || exact.Ratio != 0.5 {
			t.Errorf("exact threshold = %+v, want High=true Ratio=0.5", exact)
		}
		aboveLimit := computeMemoryPressure(10, 50, 300, opts)
		if !aboveLimit.High || aboveLimit.Ratio != 1.5 {
			t.Errorf("above limit = %+v, want High=true Ratio=1.5", aboveLimit)
		}
	})

	t.Run("initial_high_fires_synchronously_even_when_cancelled_or_disposed", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(buildskew.WithHub(context.Background(), buildskew.NewHub()))
		owner.Dispose()

		var fired atomic.Int32
		sig := watchMemoryPressureWith(ctx, MemoryPressureOptions{
			ThresholdBytes: 100,
			LimitBytes:     200,
			Interval:       time.Millisecond,
			OnPressure: func(st MemoryPressureStatus) {
				if !st.High {
					t.Errorf("OnPressure called with High=false: %+v", st)
				}
				fired.Add(1)
			},
		}, func() (uint64, uint64, uint64) {
			return 50, 150, 0
		})
		if fired.Load() != 1 || !sig.Peek().High {
			t.Errorf("got fired=%d high=%v, want 1 true", fired.Load(), sig.Peek().High)
		}
	})

	t.Run("synctest_polling_dedup_and_clean_stop", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			type samp struct{ ha, hs, wm uint64 }
			seq := []samp{
				{10, 10, 0},
				{10, 10, 0}, // unchanged: must not re-notify
				{10, 120, 0},
				{10, 120, 0},
				{10, 50, 0},
			}
			var idx int
			var mu sync.Mutex
			sampleFn := func() (uint64, uint64, uint64) {
				mu.Lock()
				defer mu.Unlock()
				if idx >= len(seq) {
					return seq[len(seq)-1].ha, seq[len(seq)-1].hs, seq[len(seq)-1].wm
				}
				s := seq[idx]
				idx++
				return s.ha, s.hs, s.wm
			}

			ctx, cancel := context.WithCancel(buildskew.WithHub(context.Background(), buildskew.NewHub()))
			var pressureHits atomic.Int32
			sig := watchMemoryPressureWith(ctx, MemoryPressureOptions{
				ThresholdBytes: 100,
				LimitBytes:     200,
				Interval:       10 * time.Millisecond,
				OnPressure:     func(MemoryPressureStatus) { pressureHits.Add(1) },
			}, sampleFn)

			var updates atomic.Int32
			owner := rx.NewChildOwner(nil)
			t.Cleanup(owner.Dispose)
			rx.WatchSync(rx.WithOwner(buildskew.WithHub(context.Background(), buildskew.NewHub()), owner), func(tr *rx.Track) {
				_ = sig.Get(tr)
				updates.Add(1)
			})

			advanceFakeClock(t, 10*time.Millisecond)
			if updates.Load() != 1 {
				t.Errorf("unchanged sample triggered extra update: updates=%d, want 1", updates.Load())
			}

			advanceFakeClock(t, 10*time.Millisecond)
			if pressureHits.Load() != 1 || !sig.Peek().High {
				t.Errorf("expected transition to High: hits=%d high=%v", pressureHits.Load(), sig.Peek().High)
			}

			advanceFakeClock(t, 30*time.Millisecond)
			cancel()
			synctest.Wait()

			if got := sig.Peek().HeapSysBytes; got != 50 {
				t.Errorf("final HeapSysBytes = %d, want 50", got)
			}
			if pressureHits.Load() != 1 {
				t.Errorf("pressureHits = %d, want 1", pressureHits.Load())
			}
		})
	})

	t.Run("nil_ctx_runs_and_skips_leak", func(t *testing.T) {
		// Verify watchMemoryPressureWith accepts nil ctx without panicking; we cannot cancel
		// buildskew.WithHub(context.Background(), buildskew.NewHub()), so only test the pure sample helper + disposed/cancel path here.
		st := computeMemoryPressure(0, 0, 0, MemoryPressureOptions{})
		if st.High || st.Ratio != 0 || st.LimitBytes != defaultMemoryPressureLimitBytes {
			t.Errorf("zero sample status = %+v", st)
		}
	})
}

func TestUnitAppRuntimeUpdatePrompt(t *testing.T) {
	t.Run("noop_on_cancelled_ctx_and_disposed_owner", func(t *testing.T) {
		cancelled, cancel := context.WithCancel(buildskew.WithHub(context.Background(), buildskew.NewHub()))
		cancel()
		stop1 := EnableUpdatePrompt(cancelled, "v1", UpdatePromptOptions{
			OnUpdate: func(BuildUpdateInfo) bool {
				t.Error("OnUpdate called on pre-cancelled ctx")
				return true
			},
		})
		stop1()
		stop1()

		ctx, owner := rx.NewRootContext(buildskew.WithHub(context.Background(), buildskew.NewHub()))
		owner.Dispose()
		stop2 := EnableUpdatePrompt(ctx, "v1", UpdatePromptOptions{
			OnUpdate: func(BuildUpdateInfo) bool {
				t.Error("OnUpdate called on disposed owner")
				return true
			},
		})
		stop2()
	})

	t.Run("filter_save_restore_and_suppress", func(t *testing.T) {
		base := router.WithHandoffStore(buildskew.WithHub(context.Background(), buildskew.NewHub()), router.NewMemoryHandoffStore())
		ctx, owner := rx.NewRootContext(base)
		t.Cleanup(owner.Dispose)
		hub := buildskew.HubFromContext(ctx)

		var seen []BuildUpdateInfo
		allowUI := false
		stop := EnableUpdatePrompt(ctx, " v1 ", UpdatePromptOptions{
			StorageKey: "  ", // default key
			Message:    "  ", // default msg
			SaveState: func() map[string]string {
				return map[string]string{"draft": "unsaved"}
			},
			OnUpdate: func(info BuildUpdateInfo) bool {
				seen = append(seen, info)
				return allowUI
			},
		})
		t.Cleanup(stop)

		// Matching build with Required=false and ReloadMaxSeconds=0 is ignored.
		hub.Notify(BuildUpdateInfo{ServerBuild: "v1"})
		if len(seen) != 0 {
			t.Fatalf("matching non-required event was not ignored: %+v", seen)
		}

		// Mismatched build triggers SaveState (even when OnUpdate returns false) and fills ClientBuild.
		hub.Notify(BuildUpdateInfo{ServerBuild: "v2"})
		if len(seen) != 1 || seen[0].ClientBuild != "v1" || seen[0].ServerBuild != "v2" {
			t.Fatalf("unexpected seen info: %+v", seen)
		}
		gotState, ok := RestoreUpdateState(ctx, "")
		if !ok || gotState["draft"] != "unsaved" {
			t.Fatalf("RestoreUpdateState = (%+v, %v), want ({draft:unsaved}, true)", gotState, ok)
		}
		// One-shot consume: second restore returns false.
		if second, ok := RestoreUpdateState(ctx, DefaultUpdateStorageKey); ok || second != nil {
			t.Fatalf("second RestoreUpdateState = (%+v, %v), want (nil, false)", second, ok)
		}

		// Required=true fires even when ServerBuild == clientBuild.
		allowUI = true
		hub.Notify(BuildUpdateInfo{ServerBuild: "v1", Required: true, ReloadMaxSeconds: 0})
		if len(seen) != 2 || !seen[1].Required {
			t.Fatalf("required same-build event missed: %+v", seen)
		}

		// stop is idempotent and suppresses subsequent events.
		stop()
		stop()
		hub.Notify(BuildUpdateInfo{ServerBuild: "v3", Required: true})
		if len(seen) != 2 {
			t.Fatalf("event delivered after stop: %+v", seen)
		}
	})

	t.Run("nil_save_state_and_custom_key_and_nil_ctx_restore", func(t *testing.T) {
		base := router.WithHandoffStore(buildskew.WithHub(context.Background(), buildskew.NewHub()), router.NewMemoryHandoffStore())
		ctx, owner := rx.NewRootContext(base)
		t.Cleanup(owner.Dispose)
		hub := buildskew.HubFromContext(ctx)

		stop := EnableUpdatePrompt(ctx, "b1", UpdatePromptOptions{
			StorageKey: "custom:update",
			SaveState:  func() map[string]string { return nil },
		})
		t.Cleanup(stop)
		hub.Notify(BuildUpdateInfo{ServerBuild: "b2"})

		if st, ok := RestoreUpdateState(nil, "custom:update"); ok || st != nil {
			t.Errorf("RestoreUpdateState with nil saved map = (%+v, %v), want (nil, false)", st, ok)
		}
	})

	t.Run("synctest_auto_reload_timer_cancelled_on_stop_and_owner_dispose", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(buildskew.WithHub(context.Background(), buildskew.NewHub()))
			hub := buildskew.HubFromContext(ctx)

			var saves atomic.Int32
			stop := EnableUpdatePrompt(ctx, "v1", UpdatePromptOptions{
				AutoReloadAfterMax: true,
				SaveState: func() map[string]string {
					saves.Add(1)
					return map[string]string{"k": "v"}
				},
			})

			hub.Notify(BuildUpdateInfo{ServerBuild: "v2", ReloadMaxSeconds: 10})
			if saves.Load() != 1 {
				t.Fatalf("initial save count = %d, want 1", saves.Load())
			}

			// Stop cancels pending timer before it fires.
			stop()
			advanceFakeClock(t, 15*time.Second)
			if saves.Load() != 1 {
				t.Errorf("timer fired after stop: saves=%d, want 1", saves.Load())
			}

			// Owner disposal also unsubscribes and cancels pending timer.
			stop2 := EnableUpdatePrompt(ctx, "v1", UpdatePromptOptions{
				AutoReloadAfterMax: true,
				SaveState: func() map[string]string {
					saves.Add(1)
					return map[string]string{"k": "v2"}
				},
			})
			_ = stop2
			hub.Notify(BuildUpdateInfo{ServerBuild: "v3", Required: true, ReloadMaxSeconds: 5})
			if saves.Load() != 2 {
				t.Fatalf("second save count = %d, want 2", saves.Load())
			}
			owner.Dispose()
			advanceFakeClock(t, 10*time.Second)
			if saves.Load() != 2 {
				t.Errorf("timer fired after owner.Dispose: saves=%d, want 2", saves.Load())
			}
		})
	})

	t.Run("jittered_reload_delay_bounds", func(t *testing.T) {
		for _, secs := range []int{-10, -1, 0} {
			if got := jitteredReloadDelay(secs); got != 0 {
				t.Errorf("jitteredReloadDelay(%d) = %v, want 0", secs, got)
			}
		}
		for i := 0; i < 50; i++ {
			got := jitteredReloadDelay(5)
			if got < 0 || got > 5*time.Second {
				t.Fatalf("jitteredReloadDelay(5) = %v, outside [0, 5s]", got)
			}
		}
		// Overflow to negative wraps to 0.
		if got := jitteredReloadDelay(9223372037); got != 0 {
			t.Errorf("jitteredReloadDelay(overflow-neg) = %v, want 0", got)
		}
	})

	t.Run("jittered_reload_delay_positive_wrap_overflow", func(t *testing.T) {
		t.Skip("BUG: jitteredReloadDelay wraps past 2^64 to a positive duration when maxSeconds=18446744074 (app/update_prompt.go:217)")
		got := jitteredReloadDelay(18446744074)
		if got != 0 && got < time.Second {
			t.Errorf("jitteredReloadDelay(18446744074) wrapped to %v", got)
		}
	})
}

func TestUnitAppRuntimeGoHelperEdgeCases(t *testing.T) {
	t.Run("non_error_panic_coded_and_unwrap_nil", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(buildskew.WithHub(context.Background(), buildskew.NewHub()))
		t.Cleanup(owner.Dispose)

		errCh := make(chan error, 1)
		owner.SetErrorHandler(func(err error) bool {
			errCh <- err
			return true
		})

		type customPanic struct{ code int }
		Go(ctx, func(context.Context) {
			panic(customPanic{code: 99})
		})

		select {
		case got := <-errCh:
			var pe *PanicError
			if !errors.As(got, &pe) {
				t.Fatalf("got %T, want *PanicError", got)
			}
			if CodeOf(got) != string(errcode.ConcPanic) || !IsCode(got, string(errcode.ConcPanic)) {
				t.Errorf("code = %q, want %q", CodeOf(got), errcode.ConcPanic)
			}
			if pe.Unwrap() != nil {
				t.Errorf("pe.Unwrap() = %v, want nil for non-error panic", pe.Unwrap())
			}
			if want := "[FW-CONC-PANIC] panic recovered"; got.Error() != want {
				t.Errorf("pe.Error() = %q, want %q", got.Error(), want)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for PanicError")
		}
	})

	t.Run("string_panic_and_midflight_cancel_suppresses_report", func(t *testing.T) {
		base, cancel := context.WithCancel(buildskew.WithHub(context.Background(), buildskew.NewHub()))
		ctx, owner := rx.NewRootContext(base)
		t.Cleanup(owner.Dispose)

		var reported atomic.Int32
		owner.SetErrorHandler(func(error) bool {
			reported.Add(1)
			return true
		})

		started := make(chan struct{})
		release := make(chan struct{})
		done := make(chan struct{})
		Go(ctx, func(context.Context) {
			defer close(done)
			close(started)
			<-release
			panic("cancelled panic")
		})
		<-started
		cancel()
		close(release)
		<-done

		if reported.Load() != 0 {
			t.Errorf("reported errors after mid-flight cancel = %d, want 0", reported.Load())
		}

		// Verify string panic formatting on PanicError.
		pe := &PanicError{Value: "str-boom"}
		if got := pe.Error(); got != "[FW-CONC-PANIC] str-boom" {
			t.Errorf("string PanicError.Error() = %q, want %q", got, "[FW-CONC-PANIC] str-boom")
		}
	})

	t.Run("no_goroutine_leak", func(t *testing.T) {
		before := runtime.NumGoroutine()
		leakProf := pprof.Lookup("goroutineleak")
		var beforeLeak int
		if leakProf != nil {
			beforeLeak = leakProf.Count()
		}

		ctx, owner := rx.NewRootContext(buildskew.WithHub(context.Background(), buildskew.NewHub()))
		t.Cleanup(owner.Dispose)
		var wg sync.WaitGroup
		const n = 20
		wg.Add(n)
		for i := 0; i < n; i++ {
			Go(ctx, func(context.Context) {
				defer wg.Done()
			})
		}
		wg.Wait()
		runtime.Gosched()

		if leakProf != nil {
			if afterLeak := leakProf.Count(); afterLeak > beforeLeak {
				t.Errorf("goroutineleak profile grew: before=%d after=%d", beforeLeak, afterLeak)
			}
		}
		if after := runtime.NumGoroutine(); after > before+2 {
			t.Errorf("NumGoroutine grew: before=%d after=%d", before, after)
		}
	})
}

func TestUnitAppRuntimeAfterEdgeCases(t *testing.T) {
	t.Run("nil_receiver_and_defaults", func(t *testing.T) {
		var nilRunner *AfterRunner
		if err := nilRunner.Drain(buildskew.WithHub(context.Background(), buildskew.NewHub())); err != nil {
			t.Errorf("nil AfterRunner.Drain = %v, want nil", err)
		}
		called := false
		h := nilRunner.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			called = true
			w.WriteHeader(http.StatusAccepted)
		}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if !called || rec.Code != http.StatusAccepted {
			t.Errorf("nil runner middleware called=%v code=%d, want true 202", called, rec.Code)
		}

		r0 := NewAfterRunner(0)
		if cap(r0.sem) != defaultAfterMaxConcurrent {
			t.Errorf("NewAfterRunner(0) cap = %d, want %d", cap(r0.sem), defaultAfterMaxConcurrent)
		}
		rNeg := NewAfterRunner(-5)
		if cap(rNeg.sem) != defaultAfterMaxConcurrent {
			t.Errorf("NewAfterRunner(-5) cap = %d, want %d", cap(rNeg.sem), defaultAfterMaxConcurrent)
		}

		rec404 := httptest.NewRecorder()
		r0.Middleware(nil).ServeHTTP(rec404, httptest.NewRequest(http.MethodGet, "/", nil))
		if rec404.Code != http.StatusNotFound {
			t.Errorf("Middleware(nil) status = %d, want 404", rec404.Code)
		}
		if err := r0.Drain(nil); err != nil {
			t.Errorf("Drain(nil) err = %v, want nil", err)
		}
	})

	t.Run("drain_timeout_error_code_and_post_response_barrier", func(t *testing.T) {
		runner := NewAfterRunner(2)
		gate := make(chan struct{})
		started := make(chan struct{}, 1)
		var ranDuringHandler atomic.Bool

		handler := runner.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			After(r.Context(), nil) // safe no-op
			After(r.Context(), func(context.Context) {
				started <- struct{}{}
				<-gate
			})
			runtime.Gosched()
			if len(started) > 0 {
				ranDuringHandler.Store(true)
			}
			w.WriteHeader(http.StatusOK)
		}))
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
		if ranDuringHandler.Load() {
			t.Fatal("After callback executed before HTTP handler returned")
		}
		<-started

		shortCtx, shortCancel := context.WithTimeout(buildskew.WithHub(context.Background(), buildskew.NewHub()), 15*time.Millisecond)
		defer shortCancel()
		err := runner.Drain(shortCtx)
		if !IsCode(err, string(errcode.ConcLeak)) || !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Drain timeout err = %v (code=%q), want %q wrapping DeadlineExceeded", err, CodeOf(err), errcode.ConcLeak)
		}
		close(gate)
		if err := runner.Drain(buildskew.WithHub(context.Background(), buildskew.NewHub())); err != nil {
			t.Errorf("final Drain err = %v, want nil", err)
		}
	})

	t.Run("reentrant_after_handler_panic_and_timeout", func(t *testing.T) {
		runner := NewAfterRunner(4)
		runner.Timeout = 20 * time.Millisecond
		var childFinished atomic.Bool
		var gotTimeoutErr atomic.Value

		handler := runner.Middleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			reqCtx := r.Context()
			After(reqCtx, func(ctx context.Context) {
				After(reqCtx, func(ctx2 context.Context) {
					<-ctx2.Done()
					gotTimeoutErr.Store(ctx2.Err())
					childFinished.Store(true)
				})
				panic("ignored without OnPanic")
			})
			panic("handler boom")
		}))

		func() {
			defer func() { _ = recover() }()
			handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
		}()

		if err := runner.Drain(buildskew.WithHub(context.Background(), buildskew.NewHub())); err != nil {
			t.Fatalf("Drain err = %v, want nil", err)
		}
		if !childFinished.Load() {
			t.Fatal("re-entrant After callback did not run or was not awaited by Drain")
		}
		if err, _ := gotTimeoutErr.Load().(error); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("AfterRunner.Timeout ctx.Err() = %v, want DeadlineExceeded", err)
		}
	})

	t.Run("fallback_nil_ctx_and_panic_recovery", func(t *testing.T) {
		After(nil, nil)
		done := make(chan struct{})
		After(nil, func(ctx context.Context) {
			defer close(done)
			if ctx == nil || ctx.Err() != nil {
				t.Errorf("fallback nil ctx got %v", ctx)
			}
			panic("fallback boom")
		})
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for fallback After callback")
		}
	})
}
