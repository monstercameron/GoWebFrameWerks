package rx_test

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestHistoryBasicPushUndoRedo(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	h := rx.NewHistory(ctx, "v0")

	if got := h.Get(); got != "v0" {
		t.Fatalf("initial Get() = %q, want %q", got, "v0")
	}
	if got := h.Peek(); got != "v0" {
		t.Fatalf("initial Peek() = %q, want %q", got, "v0")
	}
	if got := h.Current()(rx.Untracked()); got != "v0" {
		t.Fatalf("initial Current() = %q, want %q", got, "v0")
	}
	if h.CanUndo()(rx.Untracked()) || h.UndoLen() != 0 {
		t.Fatalf("initial CanUndo=%v UndoLen=%d, want false, 0", h.CanUndo()(rx.Untracked()), h.UndoLen())
	}
	if h.CanRedo()(rx.Untracked()) || h.RedoLen() != 0 {
		t.Fatalf("initial CanRedo=%v RedoLen=%d, want false, 0", h.CanRedo()(rx.Untracked()), h.RedoLen())
	}
	if h.Undo() {
		t.Fatalf("Undo() on empty stack = true, want false")
	}
	if h.Redo() {
		t.Fatalf("Redo() on empty stack = true, want false")
	}

	h.Push("v1")
	h.Push("v2")
	if got := h.Get(); got != "v2" {
		t.Fatalf("after pushes Get() = %q, want %q", got, "v2")
	}
	if h.UndoLen() != 2 || h.RedoLen() != 0 {
		t.Fatalf("UndoLen=%d RedoLen=%d, want 2, 0", h.UndoLen(), h.RedoLen())
	}
	if !h.CanUndo()(rx.Untracked()) || h.CanRedo()(rx.Untracked()) {
		t.Fatalf("CanUndo=%v CanRedo=%v, want true, false", h.CanUndo()(rx.Untracked()), h.CanRedo()(rx.Untracked()))
	}

	if !h.Undo() {
		t.Fatalf("first Undo() = false, want true")
	}
	if got := h.Get(); got != "v1" {
		t.Fatalf("after first Undo Get() = %q, want %q", got, "v1")
	}
	if h.UndoLen() != 1 || h.RedoLen() != 1 {
		t.Fatalf("UndoLen=%d RedoLen=%d, want 1, 1", h.UndoLen(), h.RedoLen())
	}
	if !h.CanUndo()(rx.Untracked()) || !h.CanRedo()(rx.Untracked()) {
		t.Fatalf("CanUndo=%v CanRedo=%v, want true, true", h.CanUndo()(rx.Untracked()), h.CanRedo()(rx.Untracked()))
	}

	if !h.Undo() {
		t.Fatalf("second Undo() = false, want true")
	}
	if got := h.Get(); got != "v0" {
		t.Fatalf("after second Undo Get() = %q, want %q", got, "v0")
	}
	if h.UndoLen() != 0 || h.RedoLen() != 2 {
		t.Fatalf("UndoLen=%d RedoLen=%d, want 0, 2", h.UndoLen(), h.RedoLen())
	}
	if h.CanUndo()(rx.Untracked()) || !h.CanRedo()(rx.Untracked()) {
		t.Fatalf("CanUndo=%v CanRedo=%v, want false, true", h.CanUndo()(rx.Untracked()), h.CanRedo()(rx.Untracked()))
	}
	if h.Undo() {
		t.Fatalf("third Undo() = true, want false")
	}

	if !h.Redo() {
		t.Fatalf("first Redo() = false, want true")
	}
	if got := h.Get(); got != "v1" {
		t.Fatalf("after first Redo Get() = %q, want %q", got, "v1")
	}
	if !h.Redo() {
		t.Fatalf("second Redo() = false, want true")
	}
	if got := h.Get(); got != "v2" {
		t.Fatalf("after second Redo Get() = %q, want %q", got, "v2")
	}
	if h.Redo() {
		t.Fatalf("third Redo() = true, want false")
	}
	if h.UndoLen() != 2 || h.RedoLen() != 0 {
		t.Fatalf("final UndoLen=%d RedoLen=%d, want 2, 0", h.UndoLen(), h.RedoLen())
	}
}

func TestHistoryBranchTruncation(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	h := rx.NewHistory(ctx, 1)
	h.Push(2)
	h.Push(3)
	h.Push(4)

	if !h.Undo() || !h.Undo() {
		t.Fatalf("expected two undos to succeed")
	}
	if got := h.Get(); got != 2 {
		t.Fatalf("Get() = %d, want 2", got)
	}
	if h.RedoLen() != 2 {
		t.Fatalf("RedoLen() = %d, want 2", h.RedoLen())
	}

	// Pushing a new branch must truncate the redo stack.
	h.Push(20)
	if got := h.Get(); got != 20 {
		t.Fatalf("Get() = %d, want 20", got)
	}
	if h.RedoLen() != 0 || h.CanRedo()(rx.Untracked()) {
		t.Fatalf("redo stack not truncated: RedoLen=%d CanRedo=%v", h.RedoLen(), h.CanRedo()(rx.Untracked()))
	}
	if h.Redo() {
		t.Fatalf("Redo() after branch push = true, want false")
	}
	if !h.Undo() || h.Get() != 2 {
		t.Fatalf("Undo() after branch push = %d, want 2", h.Get())
	}
	if !h.Undo() || h.Get() != 1 {
		t.Fatalf("second Undo() = %d, want 1", h.Get())
	}
}

func TestHistoryMaxDepthEviction(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	// Nil option and non-positive max values are safely ignored.
	hDefault := rx.NewHistory(ctx, 0, nil, rx.WithMaxHistory(0), rx.WithMaxHistory(-5))
	for i := 1; i <= 120; i++ {
		hDefault.Push(i)
	}
	if got := hDefault.UndoLen(); got != 100 {
		t.Fatalf("default max UndoLen() = %d, want 100", got)
	}

	h := rx.NewHistory(ctx, 0, rx.WithMaxHistory(3))
	for i := 1; i <= 5; i++ {
		h.Push(i)
	}
	if h.Get() != 5 {
		t.Fatalf("Get() = %d, want 5", h.Get())
	}
	if h.UndoLen() != 3 {
		t.Fatalf("UndoLen() = %d, want 3", h.UndoLen())
	}

	var popped []int
	for h.Undo() {
		popped = append(popped, h.Get())
	}
	want := []int{4, 3, 2}
	if !slices.Equal(popped, want) {
		t.Fatalf("undone values = %v, want %v (0 and 1 should have been evicted)", popped, want)
	}
}

func TestHistoryEqualDedup(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	type doc struct {
		ID   int
		Tags []string
	}
	eq := func(a, b doc) bool {
		return a.ID == b.ID && slices.Equal(a.Tags, b.Tags)
	}

	h := rx.NewHistoryEqual(ctx, doc{ID: 1, Tags: []string{"a"}}, eq)

	runs := 0
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = h.Current()(tr)
		runs++
	})
	if runs != 1 {
		t.Fatalf("initial watch runs = %d, want 1", runs)
	}

	// Equal push must be a no-op.
	h.Push(doc{ID: 1, Tags: []string{"a"}})
	if h.UndoLen() != 0 || runs != 1 {
		t.Fatalf("equal push was not skipped: UndoLen=%d runs=%d", h.UndoLen(), runs)
	}

	h.Push(doc{ID: 2, Tags: []string{"a", "b"}})
	if h.UndoLen() != 1 || runs != 2 {
		t.Fatalf("distinct push failed: UndoLen=%d runs=%d", h.UndoLen(), runs)
	}

	if !h.Undo() {
		t.Fatalf("Undo() = false, want true")
	}
	if h.RedoLen() != 1 || runs != 3 {
		t.Fatalf("after Undo: RedoLen=%d runs=%d", h.RedoLen(), runs)
	}

	// Equal push while redo stack is non-empty must also be a no-op (preserve redo stack).
	h.Push(doc{ID: 1, Tags: []string{"a"}})
	if h.RedoLen() != 1 || h.UndoLen() != 0 || runs != 3 {
		t.Fatalf("equal push disturbed stacks: UndoLen=%d RedoLen=%d runs=%d", h.UndoLen(), h.RedoLen(), runs)
	}
}

func TestHistoryReactiveNotificationsAndBatching(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	h := rx.NewHistory(ctx, 10)

	type snapshot struct {
		val     int
		canUndo bool
		canRedo bool
	}
	var observed []snapshot
	rx.WatchSync(ctx, func(tr *rx.Track) {
		observed = append(observed, snapshot{
			val:     h.Current()(tr),
			canUndo: h.CanUndo()(tr),
			canRedo: h.CanRedo()(tr),
		})
	})

	curOnlyRuns := 0
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = h.Current()(tr)
		curOnlyRuns++
	})

	h.Push(20)  // single batched update: (20, true, false)
	h.Undo()    // single batched update: (10, false, true)
	h.Redo()    // single batched update: (20, true, false)
	h.Clear()   // single batched update: (20, false, false); curOnlyRuns must NOT increment!
	h.Reset(99) // single batched update: (99, false, false)

	want := []snapshot{
		{val: 10, canUndo: false, canRedo: false},
		{val: 20, canUndo: true, canRedo: false},
		{val: 10, canUndo: false, canRedo: true},
		{val: 20, canUndo: true, canRedo: false},
		{val: 20, canUndo: false, canRedo: false},
		{val: 99, canUndo: false, canRedo: false},
	}
	if !slices.Equal(observed, want) {
		t.Fatalf("observed snapshots = %+v, want %+v", observed, want)
	}
	// Initial + Push + Undo + Redo + Reset = 5 (Clear must not spuriously notify Current)
	if curOnlyRuns != 5 {
		t.Fatalf("curOnlyRuns = %d, want 5", curOnlyRuns)
	}
}

func TestHistoryResetAndClear(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	h := rx.NewHistory(ctx, "a")
	h.Push("b")
	h.Push("c")
	h.Undo() // cur="b", undo=["a"], redo=["c"]

	h.Clear()
	if h.Get() != "b" {
		t.Fatalf("after Clear Get() = %q, want %q", h.Get(), "b")
	}
	if h.UndoLen() != 0 || h.RedoLen() != 0 {
		t.Fatalf("after Clear UndoLen=%d RedoLen=%d, want 0, 0", h.UndoLen(), h.RedoLen())
	}
	if h.CanUndo()(rx.Untracked()) || h.CanRedo()(rx.Untracked()) {
		t.Fatalf("after Clear CanUndo=%v CanRedo=%v, want false, false", h.CanUndo()(rx.Untracked()), h.CanRedo()(rx.Untracked()))
	}

	// Clearing an already empty history is a safe no-op.
	h.Clear()

	h.Push("d")
	h.Push("e")
	h.Undo()
	h.Reset("fresh")
	if h.Get() != "fresh" || h.Current()(rx.Untracked()) != "fresh" {
		t.Fatalf("after Reset Get()=%q Current()=%q, want %q", h.Get(), h.Current()(rx.Untracked()), "fresh")
	}
	if h.UndoLen() != 0 || h.RedoLen() != 0 {
		t.Fatalf("after Reset UndoLen=%d RedoLen=%d, want 0, 0", h.UndoLen(), h.RedoLen())
	}
	if h.CanUndo()(rx.Untracked()) || h.CanRedo()(rx.Untracked()) {
		t.Fatalf("after Reset CanUndo=%v CanRedo=%v, want false, false", h.CanUndo()(rx.Untracked()), h.CanRedo()(rx.Untracked()))
	}
}

func TestHistoryOwnerCleanupAndOwnerless(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	h := rx.NewHistory(ctx, 1)
	h.Push(2)
	h.Push(3)
	h.Undo()

	if h.UndoLen() != 1 || h.RedoLen() != 1 {
		t.Fatalf("before dispose UndoLen=%d RedoLen=%d, want 1, 1", h.UndoLen(), h.RedoLen())
	}

	owner.Dispose()

	if h.UndoLen() != 0 || h.RedoLen() != 0 {
		t.Fatalf("after owner.Dispose UndoLen=%d RedoLen=%d, want 0, 0", h.UndoLen(), h.RedoLen())
	}
	if h.CanUndo()(rx.Untracked()) || h.CanRedo()(rx.Untracked()) {
		t.Fatalf("after owner.Dispose CanUndo=%v CanRedo=%v, want false, false", h.CanUndo()(rx.Untracked()), h.CanRedo()(rx.Untracked()))
	}

	// Ownerless contexts (context.Background() and nil) must NOT panic.
	for _, ownerlessCtx := range []context.Context{context.Background(), nil} {
		ho := rx.NewHistory(ownerlessCtx, "start")
		ho.Push("next")
		if ho.Get() != "next" || ho.UndoLen() != 1 {
			t.Fatalf("ownerless Push failed: Get=%q UndoLen=%d", ho.Get(), ho.UndoLen())
		}
		if !ho.Undo() || ho.Get() != "start" {
			t.Fatalf("ownerless Undo failed: Get=%q", ho.Get())
		}
		if !ho.Redo() || ho.Get() != "next" {
			t.Fatalf("ownerless Redo failed: Get=%q", ho.Get())
		}
	}
}

func TestHistoryReentrantWatcher(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	h := rx.NewHistory(ctx, 0)
	var seen []int
	rx.WatchSync(ctx, func(tr *rx.Track) {
		v := h.Current()(tr)
		seen = append(seen, v)
		// Reading History methods inside a watcher must not deadlock.
		_ = h.Get()
		_ = h.UndoLen()
		_ = h.RedoLen()
		// Re-entrant Push inside a watcher must not deadlock.
		if v == 1 {
			h.Push(2)
		}
	})

	h.Push(1)
	if h.Get() != 2 || h.Current()(rx.Untracked()) != 2 {
		t.Fatalf("after re-entrant push Get()=%d Current()=%d, want 2", h.Get(), h.Current()(rx.Untracked()))
	}
	want := []int{0, 1, 2}
	if !slices.Equal(seen, want) {
		t.Fatalf("seen = %v, want %v", seen, want)
	}
}

func TestHistoryNilReceiver(t *testing.T) {
	var h *rx.History[int]
	if h.Get() != 0 || h.Peek() != 0 {
		t.Fatalf("nil Get/Peek should return 0")
	}
	if h.Current()(rx.Untracked()) != 0 {
		t.Fatalf("nil Current should return 0")
	}
	if h.CanUndo()(rx.Untracked()) || h.CanRedo()(rx.Untracked()) {
		t.Fatalf("nil CanUndo/CanRedo should return false")
	}
	if h.UndoLen() != 0 || h.RedoLen() != 0 {
		t.Fatalf("nil UndoLen/RedoLen should return 0")
	}
	if h.Undo() || h.Redo() {
		t.Fatalf("nil Undo/Redo should return false")
	}
	h.Push(1)
	h.Clear()
	h.Reset(2)
}

func TestHistoryConcurrentSafety(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	h := rx.NewHistory(ctx, 0, rx.WithMaxHistory(32))

	var watchCount atomic.Int64
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = h.Current()(tr)
		_ = h.CanUndo()(tr)
		_ = h.CanRedo()(tr)
		watchCount.Add(1)
	})

	const workers = 4
	const iters = 60
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		id := w
		go func() {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				switch i % 7 {
				case 0, 1, 2:
					h.Push(id*1000 + i)
				case 3:
					h.Undo()
				case 4:
					h.Redo()
				case 5:
					_ = h.Get()
					_ = h.Peek()
					_ = h.UndoLen()
					_ = h.RedoLen()
					_ = h.Current()(rx.Untracked())
					_ = h.CanUndo()(rx.Untracked())
					_ = h.CanRedo()(rx.Untracked())
				case 6:
					if i%21 == 6 {
						h.Clear()
					} else if i%21 == 13 {
						h.Reset(id)
					}
				}
				if i%4 == 0 {
					runtime.Gosched()
				}
			}
		}()
	}
	wg.Wait()

	// After all concurrent mutations settle, reactive signals must match History state.
	if got, want := h.Current()(rx.Untracked()), h.Get(); got != want {
		t.Fatalf("converged Current()=%d != Get()=%d", got, want)
	}
	if got, want := h.CanUndo()(rx.Untracked()), h.UndoLen() > 0; got != want {
		t.Fatalf("converged CanUndo()=%v != (UndoLen=%d > 0)", got, h.UndoLen())
	}
	if got, want := h.CanRedo()(rx.Untracked()), h.RedoLen() > 0; got != want {
		t.Fatalf("converged CanRedo()=%v != (RedoLen=%d > 0)", got, h.RedoLen())
	}
	if watchCount.Load() == 0 {
		t.Fatalf("expected reactive watcher to run at least once")
	}
}

func TestMapReactiveAndMemoized(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	src := rx.New(2)
	calls := 0
	// Non-comparable B ([]int) must work cleanly with Map[A, B any].
	doubled := rx.Map(ctx, src.Get, func(v int) []int {
		calls++
		return []int{v, v * 2}
	})

	var observed [][]int
	rx.WatchSync(ctx, func(tr *rx.Track) {
		observed = append(observed, doubled(tr))
	})

	if calls != 1 {
		t.Fatalf("initial map calls = %d, want 1", calls)
	}
	// Repeated reads without source change must hit the Memo cache.
	if got := doubled(rx.Untracked()); !slices.Equal(got, []int{2, 4}) {
		t.Fatalf("cached read = %v, want [2 4]", got)
	}
	if calls != 1 {
		t.Fatalf("memoized read re-invoked fn: calls = %d, want 1", calls)
	}

	src.Set(5)
	if calls != 2 {
		t.Fatalf("after src.Set(5) calls = %d, want 2", calls)
	}
	if len(observed) != 2 || !slices.Equal(observed[1], []int{5, 10}) {
		t.Fatalf("observed = %v, want [[2 4] [5 10]]", observed)
	}
}

func TestMapEqualSuppression(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	src := rx.New(1)
	parity := rx.MapEqual(
		ctx,
		src.Get,
		func(a, b string) bool { return a == b },
		func(v int) string {
			if v%2 == 0 {
				return "even"
			}
			return "odd"
		},
	)

	var seen []string
	rx.WatchSync(ctx, func(tr *rx.Track) {
		seen = append(seen, parity(tr))
	})

	src.Set(3) // still "odd" -> suppressed!
	src.Set(5) // still "odd" -> suppressed!
	src.Set(4) // "even" -> notifies
	src.Set(6) // still "even" -> suppressed!
	src.Set(7) // "odd" -> notifies

	want := []string{"odd", "even", "odd"}
	if !slices.Equal(seen, want) {
		t.Fatalf("seen = %v, want %v", seen, want)
	}
}

func TestMapNilAndOwnerlessFallback(t *testing.T) {
	src := rx.New(3)

	// Nil src or nil fn must safely return zero value.
	if got := rx.Map[int, string](context.Background(), nil, func(v int) string { return fmt.Sprint(v) })(rx.Untracked()); got != "" {
		t.Fatalf("Map(nil src) = %q, want empty", got)
	}
	if got := rx.Map[int, string](context.Background(), src.Get, nil)(rx.Untracked()); got != "" {
		t.Fatalf("Map(nil fn) = %q, want empty", got)
	}

	// Ownerless contexts (context.Background() and nil) fall back to direct reactive closure.
	for _, ownerlessCtx := range []context.Context{context.Background(), nil} {
		mapped := rx.Map(ownerlessCtx, src.Get, func(v int) int { return v * 10 })
		if got := mapped(rx.Untracked()); got != 30 {
			t.Fatalf("ownerless Map = %d, want 30", got)
		}

		// Even when created without an owner, reading it inside another Owner's WatchSync
		// still tracks src reactively via pass-through *rx.Track!
		wCtx, wOwner := rx.NewRootContext(context.Background())
		var vals []int
		rx.WatchSync(wCtx, func(tr *rx.Track) {
			vals = append(vals, mapped(tr))
		})
		src.Set(4)
		src.Set(3)
		wOwner.Dispose()

		want := []int{30, 40, 30}
		if !slices.Equal(vals, want) {
			t.Fatalf("ownerless reactive fallback vals = %v, want %v", vals, want)
		}
	}

	// Disposed owner also falls back safely.
	dCtx, dOwner := rx.NewRootContext(context.Background())
	dOwner.Dispose()
	disposedMap := rx.MapEqual(dCtx, src.Get, func(a, b int) bool { return a == b }, func(v int) int { return v + 1 })
	if got := disposedMap(rx.Untracked()); got != 4 {
		t.Fatalf("disposed-owner MapEqual = %d, want 4", got)
	}
}
