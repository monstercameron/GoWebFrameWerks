package rx_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func spinDelay(iters int) {
	var x int
	for i := 0; i < iters; i++ {
		x += i
	}
	_ = x
}

func TestSignalGetConcurrentSetNoLostWakeup(t *testing.T) {
	const iterations = 4000

	for iter := 0; iter < iterations; iter++ {
		ctx, root := rx.NewRootContext(context.Background())
		sig := rx.New(0)
		var observed atomic.Int64

		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(1)
		delay := (iter % 16) * 8
		go func() {
			defer wg.Done()
			<-start
			spinDelay(delay)
			sig.Set(1)
		}()

		close(start)
		rx.WatchSync(ctx, func(tr *rx.Track) {
			observed.Store(int64(sig.Get(tr)))
		})

		wg.Wait()
		root.Runtime().Flush()
		got := observed.Load()
		root.Dispose()
		if got != 1 {
			t.Fatalf("iter %d: lost wakeup on Signal.Get: observed=%d, want 1", iter, got)
		}
	}
}

func TestSignalGetConcurrentSetExistingEdgeNoLostWakeup(t *testing.T) {
	const iterations = 4000

	for iter := 0; iter < iterations; iter++ {
		ctx, root := rx.NewRootContext(context.Background())
		gate := rx.New(0)
		target := rx.New(0)
		var observed atomic.Int64

		rx.WatchSync(ctx, func(tr *rx.Track) {
			if gate.Get(tr) > 0 {
				observed.Store(int64(target.Get(tr)))
			}
		})

		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(1)
		delay := (iter % 16) * 8
		go func() {
			defer wg.Done()
			<-start
			spinDelay(delay)
			target.Set(1)
		}()

		close(start)
		gate.Set(1)

		wg.Wait()
		root.Runtime().Flush()
		got := observed.Load()
		root.Dispose()
		if got != 1 {
			t.Fatalf("iter %d: lost wakeup on dynamic Signal.Get branch: observed=%d, want 1", iter, got)
		}
	}
}

func TestMemoGetConcurrentSetAndPeekNoLostWakeup(t *testing.T) {
	const iterations = 4000

	for iter := 0; iter < iterations; iter++ {
		ctx, root := rx.NewRootContext(context.Background())
		sig := rx.New(0)
		memo := rx.NewMemo(ctx, func(tr *rx.Track) int {
			return sig.Get(tr) * 10
		})
		// Prime memo so it starts clean at 0.
		_ = memo.Peek()

		var observed atomic.Int64
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(1)
		delay := (iter % 16) * 8
		go func() {
			defer wg.Done()
			<-start
			spinDelay(delay)
			sig.Set(1)
			_ = memo.Peek()
		}()

		close(start)
		rx.WatchSync(ctx, func(tr *rx.Track) {
			observed.Store(int64(memo.Get(tr)))
		})

		wg.Wait()
		root.Runtime().Flush()
		got := observed.Load()
		root.Dispose()
		if got != 10 {
			t.Fatalf("iter %d: lost wakeup on same-runtime Memo.Get: observed=%d, want 10", iter, got)
		}
	}
}

func TestMemoGetCrossRuntimeConcurrentSetNoLostWakeup(t *testing.T) {
	const iterations = 4000

	for iter := 0; iter < iterations; iter++ {
		ctxA, rootA := rx.NewRootContext(context.Background())
		ctxB, rootB := rx.NewRootContext(context.Background())
		sig := rx.New(0)
		memoA := rx.NewMemo(ctxA, func(tr *rx.Track) int {
			return sig.Get(tr) * 10
		})
		_ = memoA.Peek()

		var observed atomic.Int64
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(1)
		delay := (iter % 16) * 8
		go func() {
			defer wg.Done()
			<-start
			spinDelay(delay)
			sig.Set(1)
		}()

		close(start)
		rx.WatchSync(ctxB, func(tr *rx.Track) {
			observed.Store(int64(memoA.Get(tr)))
		})

		wg.Wait()
		rootA.Runtime().Flush()
		rootB.Runtime().Flush()
		got := observed.Load()
		rootB.Dispose()
		rootA.Dispose()
		if got != 10 {
			t.Fatalf("iter %d: lost wakeup on cross-runtime Memo.Get: observed=%d, want 10", iter, got)
		}
	}
}

func TestSelectorIsConcurrentSetNoLostWakeup(t *testing.T) {
	const iterations = 4000

	for iter := 0; iter < iterations; iter++ {
		ctxA, rootA := rx.NewRootContext(context.Background())
		ctxB, rootB := rx.NewRootContext(context.Background())
		selected := rx.New(0)
		sel := rx.NewSelector(ctxA, selected.Get)
		var matched atomic.Bool

		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(1)
		delay := (iter % 16) * 8
		go func() {
			defer wg.Done()
			<-start
			spinDelay(delay)
			selected.Set(1)
		}()

		close(start)
		rx.WatchSync(ctxB, func(tr *rx.Track) {
			matched.Store(sel.IsSelected(tr, 1))
		})

		wg.Wait()
		rootA.Runtime().Flush()
		rootB.Runtime().Flush()
		got := matched.Load()
		rootB.Dispose()
		rootA.Dispose()
		if !got {
			t.Fatalf("iter %d: lost wakeup on Selector.Is: matched=%v, want true", iter, got)
		}
	}
}

func TestMemoGetUnprimedCrossRuntimeConcurrentSetNoLostWakeup(t *testing.T) {
	const iterations = 4000

	for iter := 0; iter < iterations; iter++ {
		ctxA, rootA := rx.NewRootContext(context.Background())
		ctxB, rootB := rx.NewRootContext(context.Background())
		sig := rx.New(0)
		memoA := rx.NewMemo(ctxA, func(tr *rx.Track) int {
			return sig.Get(tr) * 10
		})

		var observed atomic.Int64
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(1)
		delay := (iter % 16) * 8
		go func() {
			defer wg.Done()
			<-start
			spinDelay(delay)
			sig.Set(1)
		}()

		close(start)
		rx.WatchSync(ctxB, func(tr *rx.Track) {
			observed.Store(int64(memoA.Get(tr)))
		})

		wg.Wait()
		rootA.Runtime().Flush()
		rootB.Runtime().Flush()
		got := observed.Load()
		rootB.Dispose()
		rootA.Dispose()
		if got != 10 {
			t.Fatalf("iter %d: lost wakeup on unprimed cross-runtime Memo.Get: observed=%d, want 10", iter, got)
		}
	}
}

func TestResourceReadyWatchSyncNoLostWakeup(t *testing.T) {
	const iterations = 2000

	for iter := 0; iter < iterations; iter++ {
		ctx, root := rx.NewRootContext(context.Background())
		gate := make(chan struct{})
		res := rx.NewResource(ctx, func(_ context.Context) (string, error) {
			<-gate
			return "Ada", nil
		})

		resolved := make(chan string, 1)
		var once sync.Once
		delay := (iter % 16) * 8
		go func() {
			spinDelay(delay)
			close(gate)
		}()

		rx.WatchSync(ctx, func(tr *rx.Track) {
			if val, ok := res.Data(tr); ok {
				once.Do(func() {
					resolved <- val
				})
			}
		})

		got := <-resolved
		root.Dispose()
		if got != "Ada" {
			t.Fatalf("iter %d: Resource.Ready got %q, want %q", iter, got, "Ada")
		}
	}
}

func TestStoreFieldGetConcurrentSetNoLostWakeup(t *testing.T) {
	type profile struct {
		Name string
	}
	nameLens := rx.NewLens(
		func(p profile) string { return p.Name },
		func(p *profile, name string) { p.Name = name },
	)

	const iterations = 2000
	for iter := 0; iter < iterations; iter++ {
		ctx, root := rx.NewRootContext(context.Background())
		st := rx.NewStore(profile{Name: "init"})
		nameField := rx.FieldScoped(ctx, st, nameLens)
		var observed atomic.Value
		observed.Store("")

		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(1)
		delay := (iter % 16) * 8
		go func() {
			defer wg.Done()
			<-start
			spinDelay(delay)
			st.Set(profile{Name: "Ada"})
		}()

		close(start)
		rx.WatchSync(ctx, func(tr *rx.Track) {
			observed.Store(nameField.Get(tr))
		})

		wg.Wait()
		root.Runtime().Flush()
		got, _ := observed.Load().(string)
		root.Dispose()
		if got != "Ada" {
			t.Fatalf("iter %d: lost wakeup on FieldSignal.Get: observed=%q, want %q", iter, got, "Ada")
		}
	}
}

func BenchmarkSignalGetUntracked(b *testing.B) {
	s := rx.New(42)
	u := rx.Untracked()
	var sink int
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		sink = s.Get(u)
	}
	_ = sink
}

func BenchmarkSignalGetTrackedSteady(b *testing.B) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	s := rx.New(42)
	var sink int
	rx.WatchSync(ctx, func(tr *rx.Track) {
		// Prime subscription once so steady-state edge lookup is measured.
		sink = s.Get(tr)
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			sink = s.Get(tr)
		}
	})
	_ = sink
}

func BenchmarkMemoGetTrackedSteady(b *testing.B) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	s := rx.New(42)
	m := rx.NewMemo(ctx, func(tr *rx.Track) int {
		return s.Get(tr) * 2
	})
	var sink int
	rx.WatchSync(ctx, func(tr *rx.Track) {
		sink = m.Get(tr)
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			sink = m.Get(tr)
		}
	})
	_ = sink
}

func BenchmarkSelectorIsTrackedSteady(b *testing.B) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	s := rx.New(1)
	sel := rx.NewSelector(ctx, s.Get)
	var sink bool
	rx.WatchSync(ctx, func(tr *rx.Track) {
		sink = sel.IsSelected(tr, 1)
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			sink = sel.IsSelected(tr, 1)
		}
	})
	_ = sink
}
