package rx_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestUnitRxAsyncAutoSaveDebounceAndGuards(t *testing.T) {
	t.Run("nil receiver is safe across all methods", func(t *testing.T) {
		var ctrl *rx.AutoSaveController[string]
		ctrl.ResetBaseline("x")
		ctrl.Cancel()
		ctrl.Flush()
		ctrl.SaveNow()
	})

	t.Run("nil ctx nil source nil save and negative delay", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var saved []string
			var mu sync.Mutex
			ctrl := rx.AutoSave(nil, nil, func(_ context.Context, v string) error {
				mu.Lock()
				saved = append(saved, v)
				mu.Unlock()
				return nil
			}, -20*time.Millisecond)

			ctrl.Flush() // clean -> no-op
			mu.Lock()
			if len(saved) != 0 {
				t.Fatalf("Flush on clean saved %v, want empty", saved)
			}
			mu.Unlock()

			ctrl.SaveNow() // saves zero value
			mu.Lock()
			if len(saved) != 1 || saved[0] != "" {
				t.Fatalf("SaveNow saved %v, want [\"\"]", saved)
			}
			mu.Unlock()

			// Nil save func marks dirty/unsaved without panic or save.
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)
			doc := rx.New("a")
			nilSaveCtrl := rx.AutoSave[string](ctx, doc.Get, nil, 10*time.Millisecond)
			doc.Set("b")
			time.Sleep(20 * time.Millisecond)
			synctest.Wait()
			nilSaveCtrl.Flush()
			nilSaveCtrl.SaveNow()
			if got := nilSaveCtrl.Status().Peek(); got != rx.AutoSaveUnsaved {
				t.Fatalf("nil-save status got %v, want %v", got, rx.AutoSaveUnsaved)
			}
			if !nilSaveCtrl.Dirty()(rx.Untracked()) {
				t.Fatal("nil-save Dirty got false, want true")
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("owner-less context does not auto-save but SaveNow works", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			doc := rx.New("v0")
			var mu sync.Mutex
			var saved []string
			ctrl := rx.AutoSave(context.Background(), doc.Get, func(_ context.Context, v string) error {
				mu.Lock()
				saved = append(saved, v)
				mu.Unlock()
				return nil
			}, 10*time.Millisecond)

			doc.Set("v1")
			time.Sleep(50 * time.Millisecond)
			synctest.Wait()
			mu.Lock()
			if len(saved) != 0 {
				t.Fatalf("owner-less auto-saved %v, want empty", saved)
			}
			mu.Unlock()

			ctrl.SaveNow()
			mu.Lock()
			if len(saved) != 1 || saved[0] != "v1" {
				t.Fatalf("owner-less SaveNow saved %v, want [v1]", saved)
			}
			mu.Unlock()
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("fake-time debounce boundary and revert after previous save", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			doc := rx.New("v0")
			var mu sync.Mutex
			var saved []string
			var onSavedCalls atomic.Int32
			ctrl := rx.AutoSave(ctx, doc.Get, func(_ context.Context, v string) error {
				mu.Lock()
				saved = append(saved, v)
				mu.Unlock()
				return nil
			}, 100*time.Millisecond,
				rx.AutoSaveOptions[string]{Equal: func(a, b string) bool { return a == b }},
				rx.AutoSaveOptions[string]{OnSaved: func(_ string, _ time.Time) { onSavedCalls.Add(1) }},
				rx.AutoSaveOptions[string]{OnError: func(_ error) {}},
			)

			doc.Set("v1")
			time.Sleep(99 * time.Millisecond)
			synctest.Wait()
			if got := ctrl.Status().Peek(); got != rx.AutoSaveUnsaved {
				t.Fatalf("at 99ms status got %v, want %v", got, rx.AutoSaveUnsaved)
			}

			// Re-edit resets debounce deadline.
			doc.Set("v2")
			time.Sleep(99 * time.Millisecond)
			synctest.Wait()
			if got := ctrl.Status().Peek(); got != rx.AutoSaveUnsaved {
				t.Fatalf("at 198ms status got %v, want %v", got, rx.AutoSaveUnsaved)
			}

			time.Sleep(1 * time.Millisecond)
			synctest.Wait()
			if got := ctrl.Status().Peek(); got != rx.AutoSaveSaved {
				t.Fatalf("at 199ms status got %v, want %v", got, rx.AutoSaveSaved)
			}
			if got := onSavedCalls.Load(); got != 1 {
				t.Fatalf("OnSaved calls got %d, want 1", got)
			}

			// After a successful save, edit then revert to saved baseline returns to AutoSaveSaved (not Idle).
			doc.Set("v3")
			if got := ctrl.Status().Peek(); got != rx.AutoSaveUnsaved {
				t.Fatalf("status got %v, want %v", got, rx.AutoSaveUnsaved)
			}
			doc.Set("v2")
			if got := ctrl.Status().Peek(); got != rx.AutoSaveSaved {
				t.Fatalf("after revert post-save status got %v, want %v", got, rx.AutoSaveSaved)
			}
			if ctrl.Dirty()(rx.Untracked()) {
				t.Fatal("Dirty after revert got true, want false")
			}
			time.Sleep(200 * time.Millisecond)
			synctest.Wait()
			mu.Lock()
			if len(saved) != 1 || saved[0] != "v2" {
				t.Fatalf("saved got %v, want [v2]", saved)
			}
			mu.Unlock()
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("already disposed owner and wrapping ctx cancellation", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			root.Dispose()
			doc := rx.New("v0")
			var saves atomic.Int32
			dead := rx.AutoSave(ctx, doc.Get, func(_ context.Context, _ string) error {
				saves.Add(1)
				return nil
			}, 10*time.Millisecond)
			doc.Set("v1")
			dead.Flush()
			dead.SaveNow()
			time.Sleep(50 * time.Millisecond)
			synctest.Wait()
			if got := saves.Load(); got != 0 {
				t.Fatalf("dead AutoSave saves got %d, want 0", got)
			}

			// Independent ctx cancellation stops in-flight save while owner remains alive.
			rootCtx, root2 := rx.NewRootContext(context.Background())
			t.Cleanup(root2.Dispose)
			wrapCtx, wrapCancel := context.WithCancel(rootCtx)
			doc2 := rx.New("a")
			started := make(chan struct{})
			cancelled := make(chan struct{})
			ctrl := rx.AutoSave(wrapCtx, doc2.Get, func(saveCtx context.Context, _ string) error {
				close(started)
				<-saveCtx.Done()
				close(cancelled)
				return saveCtx.Err()
			}, 10*time.Millisecond)

			doc2.Set("b")
			time.Sleep(10 * time.Millisecond)
			<-started
			wrapCancel()
			synctest.Wait()

			select {
			case <-cancelled:
			default:
				t.Fatal("in-flight save ctx was not cancelled when wrapCtx cancelled")
			}
			ctrl.Flush()
			ctrl.SaveNow()
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("flush before dispose saves pending; OnCleanup Flush after disposed flag is no-op", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			doc := rx.New("v0")
			var mu sync.Mutex
			var saved []string

			ctrl := rx.AutoSave(ctx, doc.Get, func(_ context.Context, v string) error {
				mu.Lock()
				saved = append(saved, v)
				mu.Unlock()
				return nil
			}, 5*time.Second)

			doc.Set("final-draft")
			ctrl.Flush()
			root.Dispose()
			synctest.Wait()

			mu.Lock()
			got := append([]string(nil), saved...)
			mu.Unlock()
			if len(got) != 1 || got[0] != "final-draft" {
				t.Fatalf("flush-before-dispose saved got %v, want [final-draft]", got)
			}

			// Registering OnCleanup(ctrl.Flush) does not flush because Owner.Dispose
			// marks the owner disposed before executing cleanups.
			ctx2, root2 := rx.NewRootContext(context.Background())
			doc2 := rx.New("v0")
			var saved2 atomic.Int32
			ctrl2 := rx.AutoSave(ctx2, doc2.Get, func(_ context.Context, _ string) error {
				saved2.Add(1)
				return nil
			}, 5*time.Second)
			root2.OnCleanup(ctrl2.Flush)
			doc2.Set("dropped")
			root2.Dispose()
			synctest.Wait()
			if got := saved2.Load(); got != 0 {
				t.Fatalf("OnCleanup Flush after disposed flag saved got %d, want 0", got)
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})
}

func TestUnitRxAsyncAutoSaveResetBaselineWaitDoneAndCoalescing(t *testing.T) {
	t.Run("ResetBaseline while save in flight discards stale outcome", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			doc := rx.New("r1-v0")
			started := make(chan struct{})
			release := make(chan struct{})
			var onSaved atomic.Int32
			var saves atomic.Int32

			ctrl := rx.AutoSave(ctx, doc.Get, func(_ context.Context, _ string) error {
				saves.Add(1)
				close(started)
				<-release
				return nil
			}, 10*time.Millisecond, rx.AutoSaveOptions[string]{
				Equal:   func(a, b string) bool { return a == b },
				OnSaved: func(_ string, _ time.Time) { onSaved.Add(1) },
			})

			doc.Set("r1-v1")
			time.Sleep(10 * time.Millisecond)
			<-started

			ctrl.ResetBaseline("r2-v0")
			close(release)
			synctest.Wait()

			if got := onSaved.Load(); got != 0 {
				t.Fatalf("OnSaved after ResetBaseline got %d, want 0", got)
			}
			if got := ctrl.Status().Peek(); got != rx.AutoSaveIdle {
				t.Fatalf("status after ResetBaseline got %v, want %v", got, rx.AutoSaveIdle)
			}
			if got := saves.Load(); got != 1 {
				t.Fatalf("saves got %d, want 1", got)
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("ResetBaseline while save in flight with queued edit equal to new baseline skips second save", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			doc := rx.New("v0")
			started := make(chan struct{})
			release := make(chan struct{})
			var saves atomic.Int32

			ctrl := rx.AutoSave(ctx, doc.Get, func(_ context.Context, _ string) error {
				if saves.Add(1) == 1 {
					close(started)
					<-release
				}
				return nil
			}, 10*time.Millisecond, rx.AutoSaveOptions[string]{
				Equal: func(a, b string) bool { return a == b },
			})

			doc.Set("v1")
			time.Sleep(10 * time.Millisecond)
			<-started

			ctrl.ResetBaseline("target")
			doc.Set("target")
			close(release)
			synctest.Wait()

			if got := saves.Load(); got != 1 {
				t.Fatalf("saves got %d, want 1", got)
			}
			if got := ctrl.Status().Peek(); got != rx.AutoSaveIdle {
				t.Fatalf("status got %v, want %v", got, rx.AutoSaveIdle)
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("queued edit reverting to just-saved value skips redundant save", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			doc := rx.New("v0")
			started := make(chan struct{})
			release := make(chan struct{})
			var saves atomic.Int32
			var savedVals []string
			var mu sync.Mutex

			ctrl := rx.AutoSave(ctx, doc.Get, func(_ context.Context, v string) error {
				if saves.Add(1) == 1 {
					close(started)
					<-release
				}
				mu.Lock()
				savedVals = append(savedVals, v)
				mu.Unlock()
				return nil
			}, 10*time.Millisecond, rx.AutoSaveOptions[string]{
				Equal: func(a, b string) bool { return a == b },
			})

			doc.Set("v1")
			time.Sleep(10 * time.Millisecond)
			<-started

			// Edit away then revert back to v1 before save #1 finishes.
			doc.Set("v2")
			doc.Set("v1")
			close(release)
			synctest.Wait()

			if got := saves.Load(); got != 1 {
				t.Fatalf("saves got %d, want 1", got)
			}
			mu.Lock()
			if len(savedVals) != 1 || savedVals[0] != "v1" {
				t.Fatalf("savedVals got %v, want [v1]", savedVals)
			}
			mu.Unlock()
			if got := ctrl.Status().Peek(); got != rx.AutoSaveSaved || ctrl.Dirty()(rx.Untracked()) {
				t.Fatalf("final got (status=%v, dirty=%v), want (saved, false)",
					ctrl.Status().Peek(), ctrl.Dirty()(rx.Untracked()))
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("Flush and SaveNow wait for in-flight save via waitDone", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			doc := rx.New("v0")
			started := make(chan struct{})
			release := make(chan struct{})
			var mu sync.Mutex
			var saved []string

			ctrl := rx.AutoSave(ctx, doc.Get, func(_ context.Context, v string) error {
				if v == "v1" {
					close(started)
					<-release
				}
				mu.Lock()
				saved = append(saved, v)
				mu.Unlock()
				return nil
			}, 10*time.Millisecond)

			doc.Set("v1")
			time.Sleep(10 * time.Millisecond)
			<-started

			flushDone := make(chan struct{})
			go func() {
				defer close(flushDone)
				ctrl.Flush()
			}()
			synctest.Wait()

			select {
			case <-flushDone:
				t.Fatal("Flush returned before in-flight save completed")
			default:
			}

			saveNowDone := make(chan struct{})
			go func() {
				defer close(saveNowDone)
				doc.Set("v2")
				ctrl.SaveNow()
			}()
			synctest.Wait()

			select {
			case <-saveNowDone:
				t.Fatal("SaveNow returned before in-flight save completed")
			default:
			}

			close(release)
			synctest.Wait()

			select {
			case <-flushDone:
			default:
				t.Fatal("Flush did not unblock after save completed")
			}
			select {
			case <-saveNowDone:
			default:
				t.Fatal("SaveNow did not unblock after save completed")
			}

			mu.Lock()
			got := append([]string(nil), saved...)
			mu.Unlock()
			if len(got) != 2 || got[0] != "v1" || got[1] != "v2" {
				t.Fatalf("saved got %v, want [v1 v2]", got)
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("waitDone unblocks when wrapping context cancels", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			rootCtx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)
			wrapCtx, wrapCancel := context.WithCancel(rootCtx)

			doc := rx.New("v0")
			started := make(chan struct{})
			release := make(chan struct{})

			ctrl := rx.AutoSave(wrapCtx, doc.Get, func(_ context.Context, _ string) error {
				close(started)
				<-release
				return nil
			}, 10*time.Millisecond)

			doc.Set("v1")
			time.Sleep(10 * time.Millisecond)
			<-started

			flushDone := make(chan struct{})
			go func() {
				defer close(flushDone)
				ctrl.Flush()
			}()
			synctest.Wait()

			wrapCancel()
			synctest.Wait()

			select {
			case <-flushDone:
			default:
				t.Fatal("waitDone did not unblock on ctx cancellation")
			}
			close(release)
			synctest.Wait()
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("Flush inside OnError retries failed save", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			doc := rx.New("v0")
			boom := errors.New("transient")
			var attempts atomic.Int32
			var ctrl *rx.AutoSaveController[string]
			ctrl = rx.AutoSave(ctx, doc.Get, func(_ context.Context, _ string) error {
				if attempts.Add(1) == 1 {
					return boom
				}
				return nil
			}, 10*time.Millisecond, rx.AutoSaveOptions[string]{
				OnError: func(_ error) {
					ctrl.Flush()
				},
			})

			doc.Set("v1")
			ctrl.Flush()

			if got := attempts.Load(); got != 2 {
				t.Fatalf("attempts got %d, want 2", got)
			}
			if got := ctrl.Status().Peek(); got != rx.AutoSaveSaved {
				t.Fatalf("status got %v, want %v", got, rx.AutoSaveSaved)
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("error with queued trailing edit reports error then saves trailing value", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			doc := rx.New("v0")
			boom := errors.New("save 1 failed")
			started := make(chan struct{})
			release := make(chan struct{})
			var mu sync.Mutex
			var saved []string
			var onErrCount atomic.Int32

			ctrl := rx.AutoSave(ctx, doc.Get, func(_ context.Context, v string) error {
				if v == "v1" {
					close(started)
					<-release
					return boom
				}
				mu.Lock()
				saved = append(saved, v)
				mu.Unlock()
				return nil
			}, 10*time.Millisecond, rx.AutoSaveOptions[string]{
				OnError: func(err error) {
					if errors.Is(err, boom) {
						onErrCount.Add(1)
					}
				},
			})

			doc.Set("v1")
			time.Sleep(10 * time.Millisecond)
			<-started
			doc.Set("v2")
			close(release)
			synctest.Wait()

			if got := onErrCount.Load(); got != 1 {
				t.Fatalf("OnError count got %d, want 1", got)
			}
			mu.Lock()
			gotSaved := append([]string(nil), saved...)
			mu.Unlock()
			if len(gotSaved) != 1 || gotSaved[0] != "v2" {
				t.Fatalf("saved got %v, want [v2]", gotSaved)
			}
			if got := ctrl.Status().Peek(); got != rx.AutoSaveSaved {
				t.Fatalf("status got %v, want %v", got, rx.AutoSaveSaved)
			}
			if ctrl.Err().Peek() != nil {
				t.Fatalf("Err after trailing save got %v, want nil", ctrl.Err().Peek())
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("consecutive uncomparable errors succeed because each save clears Err", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			doc := rx.New("v0")
			var n atomic.Int32
			ctrl := rx.AutoSave(ctx, doc.Get, func(_ context.Context, _ string) error {
				if n.Add(1) == 1 {
					return unitRxAsyncUncomparableErr{tags: []string{"a"}}
				}
				return unitRxAsyncUncomparableErr{tags: []string{"b"}}
			}, 10*time.Millisecond)
			doc.Set("v1")
			ctrl.Flush()
			ctrl.Flush()
			if err := ctrl.Err().Peek(); err == nil || err.Error() != "b" {
				t.Fatalf("Err got %v, want %q", err, "b")
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})
}
