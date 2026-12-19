//go:build !js || !wasm

package rx_test

import (
	"context"
	"errors"
	"runtime/pprof"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func assertUnitNoLeaks(t *testing.T) {
	t.Helper()
	if p := pprof.Lookup("goroutineleak"); p != nil {
		if n := p.Count(); n != 0 {
			t.Fatalf("got %d leaked goroutines, want 0", n)
		}
	}
}

func TestUnitClockControllerSynctestAndLeaks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		clock := rx.UseController(ctx, rx.NewClockController(50*time.Millisecond))

		var updates atomic.Int32
		rx.WatchSync(ctx, func(tr *rx.Track) {
			_ = clock.Now(tr)
			updates.Add(1)
		})
		if got := updates.Load(); got != 1 {
			t.Fatalf("got initial updates=%d, want 1", got)
		}

		// Advance synctest's fake clock using a timer.
		advance := func(d time.Duration) {
			timer := time.NewTimer(d)
			<-timer.C
			timer.Stop()
			synctest.Wait()
		}

		// Reconnecting replaces the previous ticker rather than doubling ticks.
		clock.Connect(ctx)
		before := updates.Load()
		advance(50 * time.Millisecond)
		if got := updates.Load() - before; got != 1 {
			t.Fatalf("got tick delta=%d after double Connect, want 1", got)
		}

		advance(100 * time.Millisecond)
		if got := updates.Load() - before; got != 3 {
			t.Fatalf("got tick delta=%d after 150ms, want 3", got)
		}

		owner.Dispose()
		afterDispose := updates.Load()
		advance(200 * time.Millisecond)
		if got := updates.Load(); got != afterDispose {
			t.Fatalf("got updates=%d after Dispose, want %d", got, afterDispose)
		}
	})
	assertUnitNoLeaks(t)
}

func TestUnitAsyncTaskControllerSynctestAndLeaks(t *testing.T) {
	t.Run("Cancel mid-flight suppresses stale result and error", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			task := rx.UseController(ctx, rx.NewAsyncTaskController(func(tctx context.Context) (string, error) {
				<-tctx.Done()
				return "stale", errors.New("stale err")
			}))

			task.Run()
			synctest.Wait()
			if !task.Loading(rx.Untracked()) {
				t.Fatal("got Loading=false while in flight, want true")
			}

			task.Cancel()
			synctest.Wait()
			if task.Loading(rx.Untracked()) {
				t.Fatal("got Loading=true after Cancel, want false")
			}
			if got := task.Value(rx.Untracked()); got != "" {
				t.Fatalf("got Value=%q after Cancel, want empty", got)
			}
			if err := task.Err(rx.Untracked()); err != nil {
				t.Fatalf("got Err=%v after Cancel, want nil", err)
			}
		})
		assertUnitNoLeaks(t)
	})

	t.Run("panic non-error and error set ConcPanic and report to owner", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			sentinel := errors.New("boom sentinel")
			var reported []error

			ctx, owner := rx.NewRootContext(context.Background())
			owner.SetErrorHandler(func(err error) bool {
				reported = append(reported, err)
				return true
			})
			defer owner.Dispose()

			var mode atomic.Int32
			task := rx.UseController(ctx, rx.NewAsyncTaskController(func(context.Context) (int, error) {
				if mode.Load() == 0 {
					panic("string panic")
				}
				panic(sentinel)
			}))

			task.Run()
			synctest.Wait()
			if task.Loading(rx.Untracked()) {
				t.Fatal("got Loading=true after panic, want false")
			}
			err1 := task.Err(rx.Untracked())
			if code, ok := errcode.CodeOf(err1); !ok || code != errcode.ConcPanic {
				t.Fatalf("got code=(%q, %v) err=%v, want %q", code, ok, err1, errcode.ConcPanic)
			}

			mode.Store(1)
			task.Run()
			synctest.Wait()
			err2 := task.Err(rx.Untracked())
			if code, ok := errcode.CodeOf(err2); !ok || code != errcode.ConcPanic {
				t.Fatalf("got code=(%q, %v) err=%v, want %q", code, ok, err2, errcode.ConcPanic)
			}
			if !errors.Is(err2, sentinel) {
				t.Fatalf("got err=%v, want errors.Is(sentinel)=true", err2)
			}
			if len(reported) != 2 {
				t.Fatalf("got %d owner error reports, want 2", len(reported))
			}
		})
		assertUnitNoLeaks(t)
	})

	t.Run("panic in superseded run is suppressed", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var reported atomic.Int32
			ctx, owner := rx.NewRootContext(context.Background())
			owner.SetErrorHandler(func(error) bool {
				reported.Add(1)
				return true
			})
			defer owner.Dispose()

			var attempt atomic.Int32
			task := rx.UseController(ctx, rx.NewAsyncTaskController(func(tctx context.Context) (string, error) {
				if attempt.Add(1) == 1 {
					<-tctx.Done()
					panic("stale panic")
				}
				return "fresh", nil
			}))

			task.Run()
			synctest.Wait()
			task.Run()
			synctest.Wait()

			if got := task.Value(rx.Untracked()); got != "fresh" {
				t.Fatalf("got Value=%q, want %q", got, "fresh")
			}
			if err := task.Err(rx.Untracked()); err != nil {
				t.Fatalf("got Err=%v, want nil", err)
			}
			if got := reported.Load(); got != 0 {
				t.Fatalf("got reported=%d, want 0", got)
			}
		})
		assertUnitNoLeaks(t)
	})

	t.Run("error retains previous value and equal values and errors still notify", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			sameErr := errors.New("repeat err")
			var fail atomic.Bool
			task := rx.UseController(ctx, rx.NewAsyncTaskController(func(context.Context) (string, error) {
				if fail.Load() {
					return "ignored", sameErr
				}
				return "same-val", nil
			}))

			valRuns, errRuns := 0, 0
			rx.WatchSync(ctx, func(tr *rx.Track) { _ = task.Value(tr); valRuns++ })
			rx.WatchSync(ctx, func(tr *rx.Track) { _ = task.Err(tr); errRuns++ })

			task.Run()
			synctest.Wait()
			task.Run()
			synctest.Wait()
			if valRuns != 3 || task.Value(rx.Untracked()) != "same-val" {
				t.Fatalf("got valRuns=%d val=%q, want (3, \"same-val\")", valRuns, task.Value(rx.Untracked()))
			}

			fail.Store(true)
			task.Run()
			synctest.Wait()
			if task.Value(rx.Untracked()) != "same-val" {
				t.Fatalf("error overwrote Value: got %q, want %q", task.Value(rx.Untracked()), "same-val")
			}
			if !errors.Is(task.Err(rx.Untracked()), sameErr) {
				t.Fatalf("got Err=%v, want sameErr", task.Err(rx.Untracked()))
			}
			beforeErrRuns := errRuns
			task.Run()
			synctest.Wait()
			// Run clears Err to nil then sets sameErr again -> +2 notifications.
			if got := errRuns - beforeErrRuns; got < 1 {
				t.Fatalf("got errRuns delta=%d for repeated error, want >= 1", got)
			}
		})
		assertUnitNoLeaks(t)
	})

	t.Run("Disconnect then reconnect and ownerless Run work cleanly", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			task := rx.NewAsyncTaskController(func(context.Context) (int, error) {
				return 7, nil
			})
			// Ownerless Run exercises batchWithRuntime(nil, ...).
			task.Run()
			synctest.Wait()
			if got := task.Value(rx.Untracked()); got != 7 {
				t.Fatalf("got %d, want 7", got)
			}

			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()
			task.Connect(ctx)
			task.Disconnect()
			task.Connect(ctx)
			task.Run()
			synctest.Wait()
			if got := task.Value(rx.Untracked()); got != 7 {
				t.Fatalf("got %d after reconnect, want 7", got)
			}
		})
		assertUnitNoLeaks(t)
	})
}

func TestUnitStoreFieldScopedCtxCancelSynctest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := rx.NewStore(noteRecord{Title: "init"})
		var gets atomic.Int32
		lens := rx.NewLens(
			func(n noteRecord) string { gets.Add(1); return n.Title },
			func(n *noteRecord, v string) { n.Title = v },
		)

		ctx, cancel := context.WithCancel(context.Background())
		f := rx.FieldEqualScoped(ctx, store, lens, func(a, b string) bool { return a == b })
		cancel()
		synctest.Wait()

		before := gets.Load()
		store.Set(noteRecord{Title: "after"})
		if got := gets.Load(); got != before {
			t.Fatalf("got lens gets=%d after cancel, want %d", got, before)
		}
		if got := f.Peek(); got != "init" {
			t.Fatalf("got Peek=%q, want %q", got, "init")
		}
	})
	assertUnitNoLeaks(t)
}

func TestUnitStoreDevtoolsCtxCancelSynctest(t *testing.T) {
	if !devhook.Enabled {
		t.Skip("fwdev only")
	}
	t.Cleanup(devhook.ResetStoreTimelines)
	devhook.ResetStoreTimelines()

	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		_ = rx.NewStore(1).SetDebugName(ctx, "sync-store")
		if got := len(devhook.StoreTimelines()); got != 1 {
			t.Fatalf("got %d timelines, want 1", got)
		}
		cancel()
		synctest.Wait()
		if got := len(devhook.StoreTimelines()); got != 0 {
			t.Fatalf("got %d timelines after cancel, want 0", got)
		}
	})
	assertUnitNoLeaks(t)
}
