package rx_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

//go:noinline
func recurseFrames(depth int, fn func()) {
	if depth <= 0 {
		fn()
		return
	}
	recurseFrames(depth-1, fn)
}

type uncomparableSliceErr struct {
	tags []string
}

func (e uncomparableSliceErr) Error() string {
	if len(e.tags) == 0 {
		return "uncomparable-err"
	}
	return "uncomparable-err:" + e.tags[0]
}

type nilSafeTestController struct {
	connectCalls    atomic.Int32
	disconnectCalls atomic.Int32
}

func (c *nilSafeTestController) Connect(_ context.Context) {
	if c == nil {
		panic("Connect invoked on nil receiver")
	}
	c.connectCalls.Add(1)
}

func (c *nilSafeTestController) Disconnect() {
	if c == nil {
		panic("Disconnect invoked on nil receiver")
	}
	c.disconnectCalls.Add(1)
}

type valueZeroSizeController struct{}

var valueZeroSizeConnects atomic.Int32

func (valueZeroSizeController) Connect(_ context.Context) {
	valueZeroSizeConnects.Add(1)
}

type valueStructController struct {
	id int
}

var valueStructConnects atomic.Int32

func (valueStructController) Connect(_ context.Context) {
	valueStructConnects.Add(1)
}

// Defect 1: when first memo evaluator panics, concurrent evalDone waiters must
// not observe a stale zero value from stateClean; they must retry (or propagate).
func TestMemoWaiterRetriesAfterFirstEvaluatorPanics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		t.Cleanup(root.Dispose)

		entered := make(chan struct{})
		release := make(chan struct{})
		var calls atomic.Int32
		m := rx.NewMemo(ctx, func(_ *rx.Track) int {
			if calls.Add(1) == 1 {
				close(entered)
				<-release
				panic("first eval boom")
			}
			return 99
		})

		firstPanic := make(chan any, 1)
		go func() {
			defer func() {
				firstPanic <- recover()
			}()
			_ = m.Peek()
		}()
		<-entered

		waiterVal := make(chan int, 1)
		go func() {
			waiterVal <- m.Peek()
		}()
		synctest.Wait()

		close(release)
		synctest.Wait()

		if rec := <-firstPanic; rec != "first eval boom" {
			t.Fatalf("first evaluator panic got %v, want %q", rec, "first eval boom")
		}
		if got := <-waiterVal; got != 99 {
			t.Fatalf("concurrent waiter m.Peek() got %d, want 99", got)
		}
		if got := calls.Load(); got != 2 {
			t.Fatalf("memo eval calls got %d, want 2", got)
		}
	})
}

// Defect 1 (sequential): if memo evaluation panics, subsequent reads must retry
// rather than returning a cached zero value.
func TestMemoSequentialRetryAfterPanic(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	t.Cleanup(root.Dispose)

	var calls int
	m := rx.NewMemo(ctx, func(_ *rx.Track) int {
		calls++
		if calls == 1 {
			panic("transient boom")
		}
		return 42
	})

	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_ = m.Peek()
	}()
	if recovered != "transient boom" {
		t.Fatalf("first Peek panic got %v, want %q", recovered, "transient boom")
	}
	if got := m.Peek(); got != 42 {
		t.Fatalf("second Peek got %d, want 42", got)
	}
}

// Defect 2: checkMemoWrite must detect memoEvalFrame across arbitrarily deep stacks (>32 frames).
func TestCheckMemoWriteDetectsDeepRecursion(t *testing.T) {
	if isProductionBuild {
		t.Skip("memo-write guard is a no-op under -tags production")
	}

	depths := []struct {
		name  string
		depth int
	}{
		{name: "depth=40", depth: 40},
		{name: "depth=96", depth: 96},
	}

	for _, tc := range depths {
		t.Run(tc.name, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			s := rx.New(1)
			m := rx.NewMemo(ctx, func(tr *rx.Track) int {
				v := s.Get(tr)
				recurseFrames(tc.depth, func() {
					s.Set(v + 1)
				})
				return v
			})

			var gotCode errcode.Code
			func() {
				defer func() {
					if rec := recover(); rec != nil {
						if err, ok := rec.(error); ok {
							gotCode, _ = errcode.CodeOf(err)
						}
					}
				}()
				_ = m.Peek()
			}()
			if gotCode != errcode.RXMemoWrite {
				t.Fatalf("panic code got %q, want %q", gotCode, errcode.RXMemoWrite)
			}
		})
	}
}

// Defect 3: NewMemo on a zero-value Owner (nil rt) must evaluate and track changes cleanly.
func TestZeroValueOwnerMemoEvaluates(t *testing.T) {
	owner := &rx.Owner{}
	t.Cleanup(owner.Dispose)
	ctx := rx.WithOwner(context.Background(), owner)

	sig := rx.New(7)
	var runs int
	m := rx.NewMemo(ctx, func(tr *rx.Track) int {
		runs++
		return sig.Get(tr) * 2
	})

	if got := m.Peek(); got != 14 {
		t.Fatalf("initial m.Peek() got %d, want 14", got)
	}
	if got := m.Peek(); got != 14 || runs != 1 {
		t.Fatalf("cached m.Peek() got (val=%d, runs=%d), want (14, 1)", got, runs)
	}

	sig.Set(10)
	if got := m.Peek(); got != 20 || runs != 2 {
		t.Fatalf("updated m.Peek() got (val=%d, runs=%d), want (20, 2)", got, runs)
	}

	owner.Dispose()
	sig.Set(100)
	if got := m.Peek(); got != 20 || runs != 2 {
		t.Fatalf("disposed m.Peek() got (val=%d, runs=%d), want (20, 2)", got, runs)
	}
}

// Defect 4: cross-runtime Memo dependents must preserve early cutoff (stateCheck, not stateDirty).
func TestCrossRuntimeMemoEarlyCutoff(t *testing.T) {
	ctxA, rootA := rx.NewRootContext(context.Background())
	t.Cleanup(rootA.Dispose)
	ctxB, rootB := rx.NewRootContext(context.Background())
	t.Cleanup(rootB.Dispose)

	src := rx.New(2)
	parity := rx.NewMemo(ctxA, func(tr *rx.Track) int {
		return src.Get(tr) % 2
	})

	var bRuns int
	var bVal int
	rx.WatchSync(ctxB, func(tr *rx.Track) {
		bRuns++
		bVal = parity.Get(tr)
	})
	if bRuns != 1 || bVal != 0 {
		t.Fatalf("initial watch got (runs=%d, val=%d), want (1, 0)", bRuns, bVal)
	}

	// 2 -> 4 preserves parity 0: foreign-runtime watcher must skip re-running.
	src.Set(4)
	if bRuns != 1 || bVal != 0 {
		t.Fatalf("after early-cutoff Set(4) got (runs=%d, val=%d), want (1, 0)", bRuns, bVal)
	}

	// 4 -> 5 changes parity to 1: foreign-runtime watcher must re-run once.
	src.Set(5)
	if bRuns != 2 || bVal != 1 {
		t.Fatalf("after parity-changing Set(5) got (runs=%d, val=%d), want (2, 1)", bRuns, bVal)
	}
}

// Defect 5: Action.Submit with an unknown concurrency mode must not leave a.mu locked.
func TestActionSubmitUnknownModeDoesNotDeadlock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		t.Cleanup(root.Dispose)

		act := rx.NewAction(ctx, func(_ context.Context, in int) (int, error) {
			return in, nil
		}, rx.WithConcurrency(rx.ActionConcurrency(99)))

		act.Submit(1)
		act.Submit(2)
		act.Reset()
		synctest.Wait()

		if act.IsPending(rx.Untracked()) {
			t.Fatalf("Pending got true, want false")
		}
		if _, ok := act.Data(rx.Untracked()); ok {
			t.Fatalf("Value ok got true, want false")
		}
		root.Dispose()
	})
}

// Defect 6: Uncomparable dynamic error types across ActionQueue, Resource,
// AsyncMemo, and AutoSave must not panic or deadlock, and panicking user eq
// predicates must never leave internal mutexes locked.
func TestUncomparableErrorsAndPanickingEqNeverDeadlock(t *testing.T) {
	t.Run("ActionQueueConsecutiveUncomparableErrors", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			act := rx.NewAction(ctx, func(_ context.Context, tag string) (string, error) {
				if tag == "done" {
					return "ok", nil
				}
				return "", uncomparableSliceErr{tags: []string{tag}}
			}, rx.WithConcurrency(rx.ActionQueue))

			act.Submit("a")
			act.Submit("b")
			act.Submit("done")
			synctest.Wait()

			v, ok := act.Data(rx.Untracked())
			if !ok || v != "ok" {
				t.Fatalf("Value got (%q, %v), want (%q, true)", v, ok, "ok")
			}
			if err := act.Err(rx.Untracked()); err != nil {
				t.Fatalf("Err got %v, want nil", err)
			}
			if act.IsPending(rx.Untracked()) {
				t.Fatalf("Pending got true, want false")
			}
		})
	})

	t.Run("ResourceAndAsyncMemoConsecutiveUncomparableErrors", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			keySig := rx.New("a")
			res := rx.NewResourceSource(ctx, keySig.Get, func(_ context.Context, k string) (string, error) {
				return "", uncomparableSliceErr{tags: []string{k}}
			})
			am := rx.NewAsyncMemo(ctx, func(tr *rx.Track, _ context.Context) (string, error) {
				k := keySig.Get(tr)
				return "", uncomparableSliceErr{tags: []string{k}}
			})
			synctest.Wait()

			keySig.Set("b")
			synctest.Wait()

			if res.Err(rx.Untracked()) == nil || res.Err(rx.Untracked()).Error() != "uncomparable-err:b" {
				t.Fatalf("Resource.Err got %v, want uncomparable-err:b", res.Err(rx.Untracked()))
			}
			if am.Err(rx.Untracked()) == nil || am.Err(rx.Untracked()).Error() != "uncomparable-err:b" {
				t.Fatalf("AsyncMemo.Err got %v, want uncomparable-err:b", am.Err(rx.Untracked()))
			}
		})
	})

	t.Run("AutoSaveConsecutiveUncomparableErrorsAndPanickingEqual", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			src := rx.New("v0")
			var n atomic.Int32
			as := rx.AutoSave(ctx, src.Get, 10*time.Millisecond, func(_ context.Context, v string) error {
				if n.Add(1) <= 2 {
					return uncomparableSliceErr{tags: []string{v}}
				}
				return nil
			})

			src.Set("v1")
			time.Sleep(20 * time.Millisecond)
			synctest.Wait()

			src.Set("v2")
			time.Sleep(20 * time.Millisecond)
			synctest.Wait()

			if got := as.Err(rx.Untracked()); got == nil || got.Error() != "uncomparable-err:v2" {
				t.Fatalf("AutoSave.Err got %v, want uncomparable-err:v2", got)
			}

			src.Set("v3")
			time.Sleep(20 * time.Millisecond)
			synctest.Wait()

			if got := as.Err(rx.Untracked()); got != nil {
				t.Fatalf("AutoSave.Err after success got %v, want nil", got)
			}

			// Panicking Equal in AutoSave must not leave internal mutex deadlocked.
			var boom atomic.Bool
			boom.Store(true)
			src2 := rx.New("init")
			as2 := rx.AutoSave(ctx, src2.Get, 10*time.Millisecond, func(_ context.Context, _ string) error {
				return nil
			}, rx.AutoSaveOptions[string]{
				Equal: func(a, b string) bool {
					if boom.Load() {
						panic("autosave eq boom")
					}
					return a == b
				},
			})
			func() {
				defer func() { _ = recover() }()
				src2.Set("next")
			}()
			boom.Store(false)
			src2.Set("clean")
			as2.Flush()
		})
	})

	t.Run("SignalSetPanickingEqDoesNotDeadlock", func(t *testing.T) {
		shouldPanic := true
		sig := rx.NewEqual(0, func(a, b int) bool {
			if shouldPanic {
				panic("eq boom")
			}
			return a == b
		})

		func() {
			defer func() { _ = recover() }()
			sig.Set(1)
		}()

		shouldPanic = false
		sig.Set(2)
		if got := sig.Peek(); got != 2 {
			t.Fatalf("sig.Peek() after recovered eq panic got %d, want 2", got)
		}
	})

	t.Run("SignalAnyUncomparableSetDoesNotDeadlock", func(t *testing.T) {
		sig := rx.New[any]([]int{1})
		func() {
			defer func() { _ = recover() }()
			sig.Set([]int{2})
		}()
		sig.Set(42)
		if got := sig.Peek(); got != 42 {
			t.Fatalf("sig.Peek() after recovered uncomparable Set got %v, want 42", got)
		}
	})

	t.Run("SelectorAnyUncomparableDoesNotDeadlock", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		t.Cleanup(root.Dispose)

		src := rx.New[any](1)
		sel := rx.NewSelector(ctx, src.Get)
		func() {
			defer func() { _ = recover() }()
			_ = sel.IsSelected(rx.Untracked(), []int{1})
		}()
		func() {
			defer func() { _ = recover() }()
			_ = sel.PeekSelected([]int{1})
		}()
		if !sel.PeekSelected(1) {
			t.Fatalf("sel.Peek(1) got false, want true")
		}
	})

	t.Run("HistoryPushPanickingEqDoesNotDeadlock", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		t.Cleanup(root.Dispose)

		shouldPanic := true
		h := rx.NewHistoryEqual(ctx, 0, func(a, b int) bool {
			if shouldPanic {
				panic("history eq boom")
			}
			return a == b
		})
		func() {
			defer func() { _ = recover() }()
			h.Push(1)
		}()
		shouldPanic = false
		h.Push(2)
		if got := h.Peek(); got != 2 {
			t.Fatalf("h.Get() got %d, want 2", got)
		}
	})
}

// Defect 7: a recovered panic inside a nested CommandHistory.Batch must discard
// only the inner batch's partial commands without leaking them into the outer batch.
func TestCommandHistoryNestedBatchPanicDiscardsInnerCommands(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	t.Cleanup(root.Dispose)

	h := rx.NewCommandHistory(ctx)
	var undone []string
	var redone []string

	h.Batch("outer", func() {
		h.Record(rx.Command{
			Label: "outer-1",
			Do:    func() { redone = append(redone, "outer-1") },
			Undo:  func() { undone = append(undone, "outer-1") },
		})
		func() {
			defer func() { _ = recover() }()
			h.Batch("inner", func() {
				h.Record(rx.Command{
					Label: "inner-partial",
					Do:    func() { redone = append(redone, "inner-partial") },
					Undo:  func() { undone = append(undone, "inner-partial") },
				})
				panic("inner abort")
			})
		}()
		h.Record(rx.Command{
			Label: "outer-2",
			Do:    func() { redone = append(redone, "outer-2") },
			Undo:  func() { undone = append(undone, "outer-2") },
		})
	})

	if got := h.UndoLen(); got != 1 {
		t.Fatalf("UndoLen got %d, want 1", got)
	}
	if !h.Undo() {
		t.Fatal("Undo got false, want true")
	}
	wantUndone := []string{"outer-2", "outer-1"}
	if len(undone) != len(wantUndone) || undone[0] != wantUndone[0] || undone[1] != wantUndone[1] {
		t.Fatalf("undone got %v, want %v", undone, wantUndone)
	}
	if !h.Redo() {
		t.Fatal("Redo got false, want true")
	}
	wantRedone := []string{"outer-1", "outer-2"}
	if len(redone) != len(wantRedone) || redone[0] != wantRedone[0] || redone[1] != wantRedone[1] {
		t.Fatalf("redone got %v, want %v", redone, wantRedone)
	}
}

// Defect 8: UseController must treat typed nil pointers as no-ops (never invoking
// Connect/Disconnect on nil receivers) while still supporting value controllers.
func TestUseControllerTypedNilAndValueControllers(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	t.Cleanup(root.Dispose)

	t.Run("untyped nil interface", func(t *testing.T) {
		if got := rx.UseController[rx.Controller](ctx, nil); got != nil {
			t.Fatalf("got %v, want nil", got)
		}
	})

	t.Run("typed nil concrete pointer", func(t *testing.T) {
		var nilPtr *nilSafeTestController
		if got := rx.UseController(ctx, nilPtr); got != nil {
			t.Fatalf("got %v, want nil", got)
		}
	})

	t.Run("typed nil boxed in Controller interface", func(t *testing.T) {
		var nilPtr *nilSafeTestController
		var iface rx.Controller = nilPtr
		_ = rx.UseController(ctx, iface)
	})

	t.Run("zero-sized value controller still connects", func(t *testing.T) {
		before := valueZeroSizeConnects.Load()
		_ = rx.UseController(ctx, valueZeroSizeController{})
		if got := valueZeroSizeConnects.Load() - before; got != 1 {
			t.Fatalf("valueZeroSizeConnects delta got %d, want 1", got)
		}
	})

	t.Run("zero-value struct controller still connects", func(t *testing.T) {
		before := valueStructConnects.Load()
		_ = rx.UseController(ctx, valueStructController{})
		if got := valueStructConnects.Load() - before; got != 1 {
			t.Fatalf("valueStructConnects delta got %d, want 1", got)
		}
	})

	t.Run("valid pointer controller connects and disconnects", func(t *testing.T) {
		child := rx.NewChildOwner(root)
		childCtx := rx.WithOwner(ctx, child)
		c := &nilSafeTestController{}
		got := rx.UseController(childCtx, c)
		if got != c || c.connectCalls.Load() != 1 {
			t.Fatalf("got (same=%v, connects=%d), want (true, 1)", got == c, c.connectCalls.Load())
		}
		child.Dispose()
		if got := c.disconnectCalls.Load(); got != 1 {
			t.Fatalf("disconnectCalls got %d, want 1", got)
		}
	})
}

// Defect 9: zero-value (and read-only) Lens must not diverge FieldSignal from
// Store or bump Store version / notify subscribers on Set/Update.
func TestStoreZeroValueAndReadOnlyLensSetIsNoOp(t *testing.T) {
	type pair struct {
		A int
		B int
	}

	ctx, root := rx.NewRootContext(context.Background())
	t.Cleanup(root.Dispose)

	s := rx.NewStore(pair{A: 10, B: 20})
	var wholeNotifies int
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = s.Get(tr)
		wholeNotifies++
	})

	var zeroLens rx.Lens[pair, int]
	fZero := rx.Field(s, zeroLens)
	fZero.Set(99)
	fZero.Update(func(cur int) int { return cur + 5 })

	if got := fZero.Peek(); got != 0 {
		t.Fatalf("zeroLens FieldSignal.Peek() got %d, want 0", got)
	}
	if wholeNotifies != 1 {
		t.Fatalf("Store whole notifications got %d, want 1 (no spurious bump)", wholeNotifies)
	}

	readOnlyLens := rx.NewLens(func(p pair) int { return p.A }, nil)
	fRO := rx.FieldEqual(s, readOnlyLens, nil)
	fRO.Set(777)
	if got := fRO.Peek(); got != 10 {
		t.Fatalf("readOnlyLens FieldSignal.Peek() got %d, want 10", got)
	}
	if wholeNotifies != 1 {
		t.Fatalf("Store whole notifications after read-only Set got %d, want 1", wholeNotifies)
	}

	// Verify Store updates still propagate cleanly to read-only FieldSignal.
	s.Set(pair{A: 30, B: 40})
	if got := fRO.Peek(); got != 30 {
		t.Fatalf("readOnlyLens FieldSignal.Peek() after Store.Set got %d, want 30", got)
	}

	// Concurrent Store.Set + Field.Set on zero-value lens must not deadlock or diverge.
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			fZero.Set(i)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			s.Set(pair{A: i, B: i})
		}
	}()
	wg.Wait()
	if got := fZero.Peek(); got != 0 {
		t.Fatalf("zeroLens FieldSignal.Peek() after concurrent writes got %d, want 0", got)
	}
}

// Defect 10: rx.WithOwner child context must close Done() immediately when its
// parent context is cancelled (already-cancelled, live-cancelled, nested child,
// or owner disposed first), with zero leaked goroutines.
func TestWithOwnerPropagatesParentContextCancellation(t *testing.T) {
	t.Run("alreadyCancelledParentClosesDoneImmediately", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			rootCtx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			cancelCtx, cancel := context.WithCancel(rootCtx)
			cancel()

			child := root.NewChild()
			childCtx := rx.WithOwner(cancelCtx, child)

			select {
			case <-childCtx.Done():
			default:
				t.Fatal("childCtx.Done() not closed for already-cancelled parent")
			}
			if got := childCtx.Err(); got != context.Canceled {
				t.Fatalf("childCtx.Err() got %v, want context.Canceled", got)
			}

			// Derived context.WithTimeout (as in awaitSuspenseSync) must abort immediately.
			waitCtx, waitCancel := context.WithTimeout(childCtx, 5*time.Second)
			defer waitCancel()
			select {
			case <-waitCtx.Done():
			default:
				t.Fatal("waitCtx.Done() not closed immediately for cancelled parent")
			}
			if got := waitCtx.Err(); got != context.Canceled {
				t.Fatalf("waitCtx.Err() got %v, want context.Canceled", got)
			}
		})
	})

	t.Run("liveParentCancelClosesChildAndGrandchildDone", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			rootCtx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			cancelCtx, cancel := context.WithCancel(rootCtx)
			child := root.NewChild()
			childCtx := rx.WithOwner(cancelCtx, child)
			grand := child.NewChild()
			grandCtx := rx.WithOwner(childCtx, grand)

			ch1 := childCtx.Done()
			ch2 := childCtx.Done()
			if ch1 != ch2 {
				t.Fatal("successive childCtx.Done() calls returned different channels")
			}
			gch := grandCtx.Done()

			select {
			case <-ch1:
				t.Fatal("childCtx.Done() closed before parent cancel")
			case <-gch:
				t.Fatal("grandCtx.Done() closed before parent cancel")
			default:
			}

			cancel()
			synctest.Wait()

			select {
			case <-ch1:
			default:
				t.Fatal("childCtx.Done() did not close after parent cancel")
			}
			select {
			case <-gch:
			default:
				t.Fatal("grandCtx.Done() did not close after parent cancel")
			}
			if got := childCtx.Err(); got != context.Canceled {
				t.Fatalf("childCtx.Err() got %v, want context.Canceled", got)
			}
			if got := grandCtx.Err(); got != context.Canceled {
				t.Fatalf("grandCtx.Err() got %v, want context.Canceled", got)
			}
		})
	})

	t.Run("ownerDisposeBeforeParentCancelClosesDoneAfterCleanups", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			rootCtx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			cancelCtx, cancel := context.WithCancel(rootCtx)
			defer cancel()

			child := root.NewChild()
			var cleaned atomic.Bool
			child.OnCleanup(func() {
				cleaned.Store(true)
			})
			childCtx := rx.WithOwner(cancelCtx, child)
			ch := childCtx.Done()

			child.Dispose()
			select {
			case <-ch:
			default:
				t.Fatal("childCtx.Done() did not close on child.Dispose()")
			}
			if !cleaned.Load() {
				t.Fatal("child cleanup did not run before childCtx.Done() closed")
			}
			if got := childCtx.Err(); got != context.Canceled {
				t.Fatalf("childCtx.Err() got %v, want context.Canceled", got)
			}
		})
	})
}
