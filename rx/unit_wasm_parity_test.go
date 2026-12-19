//go:build js && wasm

package rx

import (
	"context"
	"math"
	"runtime"
	"testing"
)

func TestWasmAtomicUint64Parity(t *testing.T) {
	var a atomicUint64
	if got := a.Load(); got != 0 {
		t.Fatalf("zero Load() = %v, want %v", got, uint64(0))
	}

	cases := []struct {
		name      string
		initial   uint64
		delta     uint64
		wantAdd   uint64
		wantAfter uint64
	}{
		{name: "add from zero", initial: 0, delta: 7, wantAdd: 7, wantAfter: 7},
		{name: "add zero", initial: 42, delta: 0, wantAdd: 42, wantAfter: 42},
		{name: "wrap max plus one", initial: math.MaxUint64, delta: 1, wantAdd: 0, wantAfter: 0},
		{name: "wrap large delta", initial: math.MaxUint64 - 4, delta: 10, wantAdd: 5, wantAfter: 5},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var v atomicUint64
			v.Store(tc.initial)
			if got := v.Load(); got != tc.initial {
				t.Fatalf("Load() after Store = %v, want %v", got, tc.initial)
			}
			if got := v.Add(tc.delta); got != tc.wantAdd {
				t.Fatalf("Add(%d) = %v, want %v", tc.delta, got, tc.wantAdd)
			}
			if got := v.Load(); got != tc.wantAfter {
				t.Fatalf("Load() after Add = %v, want %v", got, tc.wantAfter)
			}
		})
	}
}

func TestWasmAtomicInt64Parity(t *testing.T) {
	var a atomicInt64
	if got := a.Load(); got != 0 {
		t.Fatalf("zero Load() = %v, want %v", got, int64(0))
	}

	cases := []struct {
		name      string
		initial   int64
		delta     int64
		wantAdd   int64
		wantAfter int64
	}{
		{name: "positive add", initial: 10, delta: 5, wantAdd: 15, wantAfter: 15},
		{name: "negative delta", initial: 3, delta: -10, wantAdd: -7, wantAfter: -7},
		{name: "wrap max int64", initial: math.MaxInt64, delta: 1, wantAdd: math.MinInt64, wantAfter: math.MinInt64},
		{name: "wrap min int64", initial: math.MinInt64, delta: -1, wantAdd: math.MaxInt64, wantAfter: math.MaxInt64},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var v atomicInt64
			v.Store(tc.initial)
			if got := v.Add(tc.delta); got != tc.wantAdd {
				t.Fatalf("Add(%d) = %v, want %v", tc.delta, got, tc.wantAdd)
			}
			if got := v.Load(); got != tc.wantAfter {
				t.Fatalf("Load() = %v, want %v", got, tc.wantAfter)
			}
		})
	}
}

func TestWasmAtomicInt32Parity(t *testing.T) {
	var a atomicInt32
	if got := a.Load(); got != 0 {
		t.Fatalf("zero Load() = %v, want %v", got, int32(0))
	}

	cases := []struct {
		name      string
		initial   int32
		delta     int32
		wantAdd   int32
		wantAfter int32
	}{
		{name: "positive add", initial: 1, delta: 99, wantAdd: 100, wantAfter: 100},
		{name: "negative delta", initial: 0, delta: -1, wantAdd: -1, wantAfter: -1},
		{name: "wrap max int32", initial: math.MaxInt32, delta: 1, wantAdd: math.MinInt32, wantAfter: math.MinInt32},
		{name: "wrap min int32", initial: math.MinInt32, delta: -1, wantAdd: math.MaxInt32, wantAfter: math.MaxInt32},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var v atomicInt32
			v.Store(tc.initial)
			if got := v.Add(tc.delta); got != tc.wantAdd {
				t.Fatalf("Add(%d) = %v, want %v", tc.delta, got, tc.wantAdd)
			}
			if got := v.Load(); got != tc.wantAfter {
				t.Fatalf("Load() = %v, want %v", got, tc.wantAfter)
			}
		})
	}
}

func TestWasmAtomicBoolParity(t *testing.T) {
	var b atomicBool
	if got := b.Load(); got {
		t.Fatalf("zero Load() = %v, want %v", got, false)
	}

	if got := b.CompareAndSwap(true, false); got {
		t.Fatalf("CAS(true, false) on false = %v, want %v", got, false)
	}
	if got := b.Load(); got {
		t.Fatalf("Load() after failed CAS = %v, want %v", got, false)
	}
	if got := b.CompareAndSwap(false, true); !got {
		t.Fatalf("CAS(false, true) on false = %v, want %v", got, true)
	}
	if got := b.Load(); !got {
		t.Fatalf("Load() after successful CAS = %v, want %v", got, true)
	}
	if got := b.CompareAndSwap(false, false); got {
		t.Fatalf("CAS(false, false) on true = %v, want %v", got, false)
	}
	if got := b.CompareAndSwap(true, true); !got {
		t.Fatalf("CAS(true, true) on true = %v, want %v", got, true)
	}
	b.Store(false)
	if got := b.Load(); got {
		t.Fatalf("Load() after Store(false) = %v, want %v", got, false)
	}
}

func TestWasmAtomicPointerParity(t *testing.T) {
	var p atomicPointer[string]
	if got := p.Load(); got != nil {
		t.Fatalf("zero Load() = %v, want %v", got, (*string)(nil))
	}

	s1, s2 := "first", "second"
	if old := p.Swap(&s1); old != nil {
		t.Fatalf("Swap(&s1) from nil returned %v, want %v", old, (*string)(nil))
	}
	if got := p.Load(); got != &s1 {
		t.Fatalf("Load() = %v, want %v", got, &s1)
	}
	if old := p.Swap(&s2); old != &s1 {
		t.Fatalf("Swap(&s2) returned %v, want %v", old, &s1)
	}
	p.Store(nil)
	if got := p.Load(); got != nil {
		t.Fatalf("Load() after Store(nil) = %v, want %v", got, (*string)(nil))
	}
}

func TestWasmLockNoOpParity(t *testing.T) {
	var mu mutex
	var rw rwMutex

	val := 0
	for i := 0; i < 10; i++ {
		mu.Lock()
		val++
		mu.Unlock()

		rw.Lock()
		val++
		rw.Unlock()

		rw.RLock()
		_ = val
		rw.RUnlock()
	}
	if val != 20 {
		t.Fatalf("val = %v, want %v", val, 20)
	}
}

func TestWasmReactiveParityAndLifecycle(t *testing.T) {
	t.Run("diamond glitch freedom and batch coalescing", func(t *testing.T) {
		ctx, owner := NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)

		base := New(1)
		left := NewMemo(ctx, func(tr *Track) int { return base.Get(tr) * 2 })
		right := NewMemo(ctx, func(tr *Track) int { return base.Get(tr) + 10 })

		var seen []int
		WatchSync(ctx, func(tr *Track) {
			seen = append(seen, left.Get(tr)+right.Get(tr))
		})

		base.Set(5)
		Batch(ctx, func() {
			base.Set(6)
			base.Set(7)
			Batch(ctx, func() {
				base.Set(10)
			})
		})

		want := []int{13, 25, 40}
		if len(seen) != len(want) {
			t.Fatalf("seen = %v, want %v", seen, want)
		}
		for i := range want {
			if seen[i] != want[i] {
				t.Fatalf("seen[%d] = %v, want %v (full=%v)", i, seen[i], want[i], seen)
			}
		}
	})

	t.Run("owner double dispose and LIFO cleanup", func(t *testing.T) {
		ctx, owner := NewRootContext(context.Background())
		var order []int
		owner.OnCleanup(func() { order = append(order, 1) })
		owner.OnCleanup(func() { order = append(order, 2) })
		owner.OnCleanup(func() { order = append(order, 3) })

		sig := New(0)
		runs := 0
		WatchSync(ctx, func(tr *Track) {
			_ = sig.Get(tr)
			runs++
		})

		owner.Dispose()
		owner.Dispose() // double-dispose must be idempotent

		if !owner.Disposed() {
			t.Fatalf("owner.Disposed() = %v, want %v", false, true)
		}
		wantOrder := []int{3, 2, 1}
		if len(order) != len(wantOrder) {
			t.Fatalf("cleanup order = %v, want %v", order, wantOrder)
		}
		for i := range wantOrder {
			if order[i] != wantOrder[i] {
				t.Fatalf("cleanup order[%d] = %v, want %v", i, order[i], wantOrder[i])
			}
		}

		// Use after dispose must not re-run watcher or register cleanup leaks.
		sig.Set(99)
		if runs != 1 {
			t.Fatalf("watcher runs after dispose = %v, want %v", runs, 1)
		}
	})

	t.Run("re-entrant set and untracked read", func(t *testing.T) {
		ctx, owner := NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)

		src := New(0)
		shadow := New(100)
		runs := 0
		WatchSync(ctx, func(tr *Track) {
			runs++
			v := src.Get(tr)
			_ = shadow.Get(Untracked())
			if v == 1 {
				src.Set(2)
			}
		})

		shadow.Set(200) // must not trigger watcher
		if runs != 1 {
			t.Fatalf("runs after untracked signal update = %v, want %v", runs, 1)
		}

		src.Set(1)
		if got := src.Peek(); got != 2 {
			t.Fatalf("src.Peek() after re-entrant set = %v, want %v", got, 2)
		}
	})

	t.Run("resource cancel mid-flight leaves no leaked goroutine", func(t *testing.T) {
		baseG := runtime.NumGoroutine()
		ctx, owner := NewRootContext(context.Background())
		started := make(chan struct{})
		done := make(chan struct{})
		readyB := make(chan struct{})
		key := New("a")

		res := NewResourceSource(ctx, key.Get, func(fctx context.Context, k string) (string, error) {
			if k == "a" {
				close(started)
				<-fctx.Done()
				close(done)
				return "", fctx.Err()
			}
			return "ok:" + k, nil
		})
		WatchSync(ctx, func(tr *Track) {
			if res.Get(tr) == "ok:b" {
				select {
				case <-readyB:
				default:
					close(readyB)
				}
			}
		})

		<-started
		key.Set("b")
		<-done
		<-readyB
		if got, ok := res.PeekData(); !ok || got != "ok:b" {
			t.Fatalf("res.Peek() = (%q, %v), want (%q, true)", got, ok, "ok:b")
		}
		owner.Dispose()
		if got := runtime.NumGoroutine(); got > baseG+1 {
			t.Fatalf("goroutines after dispose = %v, want <= %v", got, baseG+1)
		}
	})
}
