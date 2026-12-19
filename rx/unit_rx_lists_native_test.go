//go:build !js || !wasm

package rx_test

import (
	"context"
	"runtime"
	"runtime/pprof"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func assertNoGoroutineLeak(t *testing.T, base int) {
	t.Helper()
	if prof := pprof.Lookup("goroutineleak"); prof != nil && prof.Count() > 0 {
		t.Fatalf("goroutineleak profile reported %d leaked goroutines", prof.Count())
	}
	deadline := time.Now().Add(time.Second)
	for runtime.NumGoroutine() > base+2 && time.Now().Before(deadline) {
		runtime.Gosched()
	}
	if cur := runtime.NumGoroutine(); cur > base+2 {
		t.Fatalf("goroutine count got %d, want <= %d (base=%d)", cur, base+2, base)
	}
}

func TestKeyedListConcurrentMutationsAndReconcile(t *testing.T) {
	t.Parallel()

	ctx, root := rx.NewRootContext(context.Background())
	t.Cleanup(root.Dispose)

	initial := make([]rxListRow, 32)
	for i := range initial {
		initial[i] = rxListRow{Key: "k" + strconv.Itoa(i), Val: i}
	}
	l := rx.NewKeyedList(initial, rxListRowKey)

	var wg sync.WaitGroup
	for g := range 6 {
		wg.Add(1)
		go func(gid int) {
			defer wg.Done()
			for i := range 150 {
				k := "k" + strconv.Itoa((gid*7+i)%32)
				switch (gid + i) % 8 {
				case 0:
					l.UpdateKey(k, func(r *rxListRow) { r.Val++ })
				case 1:
					if cur, ok := l.PeekAt(i % 32); ok {
						func() {
							defer func() {
								if r := recover(); r != nil {
									if err, ok := r.(error); !ok {
										panic(r)
									} else if code, ok := errcode.CodeOf(err); !ok || code != errcode.RXDupKey {
										panic(r)
									}
								}
							}()
							l.Set(i%32, rxListRow{Key: cur.Key, Val: i})
						}()
					}
				case 2:
					l.MoveKey(k, (gid+i)%32)
				case 3:
					l.Swap(i%32, (i+5)%32)
				case 4:
					_ = l.PeekAll()
				case 5:
					_, _ = l.PeekAt(i % 40)
				case 6:
					_ = l.RowsSnapshot(rx.Untracked())
				case 7:
					_ = l.IndexOf(rx.Untracked(), k)
				}
			}
		}(g)
	}
	wg.Wait()

	// Final deterministic Reconcile must restore exact canonical order and values.
	rx.Reconcile(ctx, l, initial)
	wantKeys := make([]string, len(initial))
	for i, r := range initial {
		wantKeys[i] = r.Key
	}
	assertKeyedListInvariants(t, l, rxListRowKey, wantKeys)
}

func TestThrottlerConcurrentTriggerCancelAndDisposeNoLeak(t *testing.T) {
	base := runtime.NumGoroutine()
	ctx, root := rx.NewRootContext(context.Background())

	var fires atomic.Int64
	th := rx.NewThrottler(ctx, 5*time.Millisecond, func() {
		fires.Add(1)
	})

	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(gid int) {
			defer wg.Done()
			for i := range 100 {
				if (gid+i)%5 == 0 {
					th.Cancel()
				} else {
					th.Trigger()
				}
			}
		}(g)
	}
	wg.Wait()
	root.Dispose()
	th.Trigger()

	assertNoGoroutineLeak(t, base)
	if fires.Load() < 0 {
		t.Fatalf("impossible negative fire count: %d", fires.Load())
	}
}
