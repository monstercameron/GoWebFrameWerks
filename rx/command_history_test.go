package rx_test

import (
	"context"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestCommandHistoryExecuteRecordUndoRedo(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	h := rx.NewCommandHistory(ctx)

	if h.CanUndo()(rx.Untracked()) || h.CanRedo()(rx.Untracked()) {
		t.Fatalf("initial CanUndo=%v CanRedo=%v, want false, false", h.CanUndo()(rx.Untracked()), h.CanRedo()(rx.Untracked()))
	}
	if h.UndoLen() != 0 || h.RedoLen() != 0 || h.LastLabel() != "" {
		t.Fatalf("initial UndoLen=%d RedoLen=%d LastLabel=%q, want 0, 0, \"\"", h.UndoLen(), h.RedoLen(), h.LastLabel())
	}
	if h.Undo() || h.Redo() {
		t.Fatalf("Undo/Redo on empty stack should return false")
	}

	val := 0
	h.Execute(rx.Command{
		Label: "add 5",
		Do:    func() { val += 5 },
		Undo:  func() { val -= 5 },
	})
	if val != 5 {
		t.Fatalf("after Execute val = %d, want 5", val)
	}
	if h.UndoLen() != 1 || h.RedoLen() != 0 || h.LastLabel() != "add 5" {
		t.Fatalf("after Execute UndoLen=%d RedoLen=%d LastLabel=%q", h.UndoLen(), h.RedoLen(), h.LastLabel())
	}
	if !h.CanUndo()(rx.Untracked()) || h.CanRedo()(rx.Untracked()) {
		t.Fatalf("CanUndo=%v CanRedo=%v, want true, false", h.CanUndo()(rx.Untracked()), h.CanRedo()(rx.Untracked()))
	}

	// Record does NOT invoke Do, only records the already-applied edit.
	val += 10
	doCalls := 0
	h.Record(rx.Command{
		Label: "add 10",
		Do: func() {
			doCalls++
			val += 10
		},
		Undo: func() { val -= 10 },
	})
	if doCalls != 0 || val != 15 {
		t.Fatalf("Record unexpectedly invoked Do: doCalls=%d val=%d", doCalls, val)
	}
	if h.UndoLen() != 2 || h.LastLabel() != "add 10" {
		t.Fatalf("after Record UndoLen=%d LastLabel=%q, want 2, \"add 10\"", h.UndoLen(), h.LastLabel())
	}

	// Undo "add 10"
	if !h.Undo() {
		t.Fatalf("first Undo returned false")
	}
	if val != 5 || h.UndoLen() != 1 || h.RedoLen() != 1 || h.LastLabel() != "add 5" {
		t.Fatalf("after first Undo: val=%d UndoLen=%d RedoLen=%d LastLabel=%q", val, h.UndoLen(), h.RedoLen(), h.LastLabel())
	}
	if !h.CanUndo()(rx.Untracked()) || !h.CanRedo()(rx.Untracked()) {
		t.Fatalf("CanUndo=%v CanRedo=%v, want true, true", h.CanUndo()(rx.Untracked()), h.CanRedo()(rx.Untracked()))
	}

	// Undo "add 5"
	if !h.Undo() {
		t.Fatalf("second Undo returned false")
	}
	if val != 0 || h.UndoLen() != 0 || h.RedoLen() != 2 || h.LastLabel() != "" {
		t.Fatalf("after second Undo: val=%d UndoLen=%d RedoLen=%d LastLabel=%q", val, h.UndoLen(), h.RedoLen(), h.LastLabel())
	}
	if h.CanUndo()(rx.Untracked()) || !h.CanRedo()(rx.Untracked()) {
		t.Fatalf("CanUndo=%v CanRedo=%v, want false, true", h.CanUndo()(rx.Untracked()), h.CanRedo()(rx.Untracked()))
	}
	if h.Undo() {
		t.Fatalf("third Undo should return false")
	}

	// Redo "add 5"
	if !h.Redo() {
		t.Fatalf("first Redo returned false")
	}
	if val != 5 || h.LastLabel() != "add 5" {
		t.Fatalf("after first Redo: val=%d LastLabel=%q", val, h.LastLabel())
	}

	// Redo "add 10"
	if !h.Redo() {
		t.Fatalf("second Redo returned false")
	}
	if val != 15 || doCalls != 1 || h.UndoLen() != 2 || h.RedoLen() != 0 || h.LastLabel() != "add 10" {
		t.Fatalf("after second Redo: val=%d doCalls=%d UndoLen=%d RedoLen=%d LastLabel=%q", val, doCalls, h.UndoLen(), h.RedoLen(), h.LastLabel())
	}
	if h.Redo() {
		t.Fatalf("third Redo should return false")
	}

	// Nil Do and Undo callbacks must be safe.
	h.Execute(rx.Command{Label: "noop"})
	if !h.Undo() || !h.Redo() {
		t.Fatalf("Undo/Redo of nil-callback command should succeed")
	}
}

func TestCommandHistoryBranchTruncationAndMaxHistory(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	// Default max history is 1000; negative options are ignored.
	hDef := rx.NewCommandHistory(ctx, nil, rx.WithMaxHistory(-10))
	if hDef.MaxHistory() != 1000 {
		t.Fatalf("default MaxHistory = %d, want 1000", hDef.MaxHistory())
	}
	for i := 0; i < 1050; i++ {
		hDef.Record(rx.Command{Label: "op"})
	}
	if got := hDef.UndoLen(); got != 1000 {
		t.Fatalf("default max UndoLen = %d, want 1000", got)
	}
	if got := hDef.DroppedCount(); got != 50 {
		t.Fatalf("default max DroppedCount = %d, want 50", got)
	}
	hDef.Clear()
	if got := hDef.DroppedCount(); got != 0 {
		t.Fatalf("after Clear DroppedCount = %d, want 0", got)
	}

	// Max history eviction keeps newest N commands.
	var undone []int
	h := rx.NewCommandHistory(ctx, rx.WithMaxHistory(3))
	if h.MaxHistory() != 3 {
		t.Fatalf("MaxHistory = %d, want 3", h.MaxHistory())
	}
	for i := 1; i <= 5; i++ {
		n := i
		h.Execute(rx.Command{
			Label: "step",
			Undo:  func() { undone = append(undone, n) },
		})
	}
	if h.UndoLen() != 3 {
		t.Fatalf("UndoLen = %d, want 3", h.UndoLen())
	}
	if h.DroppedCount() != 2 {
		t.Fatalf("DroppedCount = %d, want 2", h.DroppedCount())
	}
	for h.Undo() {
	}
	if !slices.Equal(undone, []int{5, 4, 3}) {
		t.Fatalf("undone = %v, want [5 4 3]", undone)
	}

	// Recording or executing after Undo clears the redo stack.
	if h.RedoLen() != 3 {
		t.Fatalf("RedoLen = %d, want 3", h.RedoLen())
	}
	h.Record(rx.Command{Label: "branch"})
	if h.RedoLen() != 0 || h.CanRedo()(rx.Untracked()) {
		t.Fatalf("redo stack not cleared on Record: RedoLen=%d CanRedo=%v", h.RedoLen(), h.CanRedo()(rx.Untracked()))
	}
	if h.UndoLen() != 1 || h.LastLabel() != "branch" {
		t.Fatalf("after branch Record: UndoLen=%d LastLabel=%q", h.UndoLen(), h.LastLabel())
	}
}

func TestCommandHistoryBatch(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	h := rx.NewCommandHistory(ctx)

	var log []string
	// Empty Batch pushes nothing.
	h.Batch("empty", func() {})
	if h.UndoLen() != 0 || h.CanUndo()(rx.Untracked()) || h.LastLabel() != "" {
		t.Fatalf("empty Batch pushed an entry: UndoLen=%d LastLabel=%q", h.UndoLen(), h.LastLabel())
	}

	// Composite Batch groups Execute and Record, including nested Batch.
	h.Batch("bulk edit", func() {
		h.Execute(rx.Command{
			Label: "c1",
			Do:    func() { log = append(log, "do1") },
			Undo:  func() { log = append(log, "undo1") },
		})
		h.Batch("nested", func() {
			log = append(log, "applied2")
			h.Record(rx.Command{
				Label: "c2",
				Do:    func() { log = append(log, "do2") },
				Undo:  func() { log = append(log, "undo2") },
			})
			h.Execute(rx.Command{
				Label: "c3",
				Do:    func() { log = append(log, "do3") },
				Undo:  func() { log = append(log, "undo3") },
			})
		})
	})

	if h.UndoLen() != 1 || h.LastLabel() != "bulk edit" {
		t.Fatalf("after Batch: UndoLen=%d LastLabel=%q, want 1, \"bulk edit\"", h.UndoLen(), h.LastLabel())
	}
	if want := []string{"do1", "applied2", "do3"}; !slices.Equal(log, want) {
		t.Fatalf("initial log = %v, want %v", log, want)
	}

	// Undo runs sub-commands in reverse order.
	log = nil
	if !h.Undo() {
		t.Fatalf("Undo of batch returned false")
	}
	if want := []string{"undo3", "undo2", "undo1"}; !slices.Equal(log, want) {
		t.Fatalf("batch undo log = %v, want %v", log, want)
	}
	if h.UndoLen() != 0 || h.RedoLen() != 1 {
		t.Fatalf("after batch Undo: UndoLen=%d RedoLen=%d, want 0, 1", h.UndoLen(), h.RedoLen())
	}

	// Empty Batch while redo stack is non-empty must preserve redo stack.
	h.Batch("noop", func() {})
	if h.RedoLen() != 1 {
		t.Fatalf("empty Batch cleared redo stack: RedoLen=%d, want 1", h.RedoLen())
	}

	// Redo runs sub-commands in forward order.
	log = nil
	if !h.Redo() {
		t.Fatalf("Redo of batch returned false")
	}
	if want := []string{"do1", "do2", "do3"}; !slices.Equal(log, want) {
		t.Fatalf("batch redo log = %v, want %v", log, want)
	}

	// Panic inside Batch must unwind cleanly so subsequent operations work.
	func() {
		defer func() { _ = recover() }()
		h.Batch("boom", func() {
			h.Record(rx.Command{Label: "partial"})
			panic("abort")
		})
	}()
	if h.UndoLen() != 1 {
		t.Fatalf("panicked Batch polluted undo stack: UndoLen=%d, want 1", h.UndoLen())
	}
	h.Execute(rx.Command{Label: "after-panic"})
	if h.UndoLen() != 2 || h.LastLabel() != "after-panic" {
		t.Fatalf("history broken after panicked Batch: UndoLen=%d LastLabel=%q", h.UndoLen(), h.LastLabel())
	}
}

func TestCommandHistoryKeyedListPatchAndGlitchFreeSignals(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	list := rx.NewKeyedList([]derivedRow{
		{ID: 1, Name: "row-1", Score: 10},
		{ID: 2, Name: "row-2", Score: 20},
	}, func(r derivedRow) int { return r.ID })

	h := rx.NewCommandHistory(ctx)

	type view struct {
		score   int
		canUndo bool
		canRedo bool
	}
	var seen []view
	rx.WatchSync(ctx, func(tr *rx.Track) {
		r, _ := list.GetKey(tr, 1)
		seen = append(seen, view{
			score:   r.Score,
			canUndo: h.CanUndo()(tr),
			canRedo: h.CanRedo()(tr),
		})
	})

	patchScore := func(id, oldScore, newScore int) rx.Command {
		return rx.Command{
			Label: "edit score",
			Do: func() {
				list.UpdateKey(id, func(r *derivedRow) { r.Score = newScore })
			},
			Undo: func() {
				list.UpdateKey(id, func(r *derivedRow) { r.Score = oldScore })
			},
		}
	}

	h.Execute(patchScore(1, 10, 99))
	h.Undo()
	h.Redo()

	want := []view{
		{score: 10, canUndo: false, canRedo: false},
		{score: 99, canUndo: true, canRedo: false},
		{score: 10, canUndo: false, canRedo: true},
		{score: 99, canUndo: true, canRedo: false},
	}
	if !slices.Equal(seen, want) {
		t.Fatalf("observed views = %+v, want %+v", seen, want)
	}
}

func TestCommandHistoryReentrancy(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	sig := rx.New(0)
	h := rx.NewCommandHistory(ctx)

	watcherRuns := 0
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = sig.Get(tr)
		_ = h.CanUndo()(tr)
		_ = h.CanRedo()(tr)
		// Reading CommandHistory inside reactive watcher must never deadlock.
		_ = h.UndoLen()
		_ = h.RedoLen()
		_ = h.LastLabel()
		watcherRuns++
	})

	// Undo invoking rx.Batch and reading CommandHistory methods must not deadlock.
	h.Execute(rx.Command{
		Label: "set 1",
		Do: func() {
			rx.Batch(ctx, func() {
				sig.Set(1)
				_ = h.UndoLen()
			})
		},
		Undo: func() {
			rx.Batch(ctx, func() {
				sig.Set(0)
				if h.RedoLen() != 1 {
					t.Errorf("during Undo, RedoLen = %d, want 1", h.RedoLen())
				}
			})
		},
	})

	if !h.Undo() {
		t.Fatalf("Undo returned false")
	}
	if sig.Peek() != 0 || watcherRuns == 0 {
		t.Fatalf("after Undo: sig=%d watcherRuns=%d", sig.Peek(), watcherRuns)
	}

	// Re-entrant Undo inside Undo preserves LIFO order on redo stack.
	h.Clear()
	var order []string
	h.Record(rx.Command{
		Label: "first",
		Do:    func() { order = append(order, "do-first") },
		Undo:  func() { order = append(order, "undo-first") },
	})
	h.Record(rx.Command{
		Label: "second",
		Do:    func() { order = append(order, "do-second") },
		Undo: func() {
			order = append(order, "undo-second")
			h.Undo() // re-entrantly undoes "first"
		},
	})

	if !h.Undo() {
		t.Fatalf("re-entrant Undo returned false")
	}
	if h.UndoLen() != 0 || h.RedoLen() != 2 {
		t.Fatalf("after re-entrant Undo: UndoLen=%d RedoLen=%d, want 0, 2", h.UndoLen(), h.RedoLen())
	}
	if !h.Redo() || !h.Redo() {
		t.Fatalf("Redo after re-entrant Undo failed")
	}
	wantOrder := []string{"undo-second", "undo-first", "do-first", "do-second"}
	if !slices.Equal(order, wantOrder) {
		t.Fatalf("re-entrant LIFO order = %v, want %v", order, wantOrder)
	}
}

func TestCommandHistoryClearOwnerCleanupNilAndOwnerless(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	h := rx.NewCommandHistory(ctx)
	h.Record(rx.Command{Label: "a"})
	h.Record(rx.Command{Label: "b"})
	h.Undo()

	h.Clear()
	if h.UndoLen() != 0 || h.RedoLen() != 0 || h.LastLabel() != "" {
		t.Fatalf("after Clear: UndoLen=%d RedoLen=%d LastLabel=%q", h.UndoLen(), h.RedoLen(), h.LastLabel())
	}
	if h.CanUndo()(rx.Untracked()) || h.CanRedo()(rx.Untracked()) {
		t.Fatalf("after Clear: CanUndo=%v CanRedo=%v, want false, false", h.CanUndo()(rx.Untracked()), h.CanRedo()(rx.Untracked()))
	}
	// Second Clear is a safe no-op.
	h.Clear()

	// Owner dispose releases slices and updates signals.
	h.Record(rx.Command{Label: "c"})
	h.Record(rx.Command{Label: "d"})
	h.Undo()
	owner.Dispose()

	if h.UndoLen() != 0 || h.RedoLen() != 0 || h.LastLabel() != "" {
		t.Fatalf("after owner.Dispose: UndoLen=%d RedoLen=%d LastLabel=%q", h.UndoLen(), h.RedoLen(), h.LastLabel())
	}
	if h.CanUndo()(rx.Untracked()) || h.CanRedo()(rx.Untracked()) {
		t.Fatalf("after owner.Dispose: CanUndo=%v CanRedo=%v, want false, false", h.CanUndo()(rx.Untracked()), h.CanRedo()(rx.Untracked()))
	}

	// Ownerless contexts work safely.
	for _, ownerlessCtx := range []context.Context{context.Background(), nil} {
		ho := rx.NewCommandHistory(ownerlessCtx)
		x := 0
		ho.Execute(rx.Command{
			Label: "inc",
			Do:    func() { x++ },
			Undo:  func() { x-- },
		})
		if x != 1 || ho.UndoLen() != 1 || !ho.Undo() || x != 0 || !ho.Redo() || x != 1 {
			t.Fatalf("ownerless CommandHistory failed: x=%d", x)
		}
	}

	// Nil receiver is safe on every method.
	var nilH *rx.CommandHistory
	nilH.Execute(rx.Command{Label: "x"})
	nilH.Record(rx.Command{Label: "x"})
	nilH.Batch("b", func() {})
	nilH.Clear()
	if nilH.Undo() || nilH.Redo() {
		t.Fatalf("nil Undo/Redo should return false")
	}
	if nilH.UndoLen() != 0 || nilH.RedoLen() != 0 || nilH.LastLabel() != "" {
		t.Fatalf("nil lens/label should be zero")
	}
	if nilH.MaxHistory() != 0 || nilH.DroppedCount() != 0 {
		t.Fatalf("nil MaxHistory/DroppedCount should be zero")
	}
	if nilH.CanUndo()(rx.Untracked()) || nilH.CanRedo()(rx.Untracked()) {
		t.Fatalf("nil CanUndo/CanRedo should return false")
	}
}

func TestCommandHistoryConcurrentSafety(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	h := rx.NewCommandHistory(ctx, rx.WithMaxHistory(32))

	var watchCount atomic.Int64
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = h.CanUndo()(tr)
		_ = h.CanRedo()(tr)
		watchCount.Add(1)
	})

	var counter atomic.Int64
	const workers = 4
	const iters = 60
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				switch i % 6 {
				case 0, 1:
					h.Execute(rx.Command{
						Label: "inc",
						Do:    func() { counter.Add(1) },
						Undo:  func() { counter.Add(-1) },
					})
				case 2:
					h.Record(rx.Command{
						Label: "rec",
						Do:    func() { counter.Add(1) },
						Undo:  func() { counter.Add(-1) },
					})
				case 3:
					h.Undo()
				case 4:
					h.Redo()
				case 5:
					_ = h.UndoLen()
					_ = h.RedoLen()
					_ = h.LastLabel()
					_ = h.CanUndo()(rx.Untracked())
					_ = h.CanRedo()(rx.Untracked())
					if i%18 == 5 {
						h.Clear()
					}
				}
				if i%4 == 0 {
					runtime.Gosched()
				}
			}
		}()
	}
	wg.Wait()

	if got, want := h.CanUndo()(rx.Untracked()), h.UndoLen() > 0; got != want {
		t.Fatalf("converged CanUndo=%v != (UndoLen=%d > 0)", got, h.UndoLen())
	}
	if got, want := h.CanRedo()(rx.Untracked()), h.RedoLen() > 0; got != want {
		t.Fatalf("converged CanRedo=%v != (RedoLen=%d > 0)", got, h.RedoLen())
	}
	if watchCount.Load() == 0 {
		t.Fatalf("expected reactive watcher to run at least once")
	}
}

func TestCommandHistoryUnlimitedWithZeroOption(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	// WithMaxHistory(0) explicitly configures unlimited history; subsequent negative values are ignored.
	h := rx.NewCommandHistory(ctx, rx.WithMaxHistory(50), rx.WithMaxHistory(0), rx.WithMaxHistory(-5))
	if got := h.MaxHistory(); got != 0 {
		t.Fatalf("MaxHistory = %d, want 0 (unlimited)", got)
	}

	const total = 5000
	var undone []int
	for i := 1; i <= total; i++ {
		n := i
		h.Record(rx.Command{
			Label: "edit",
			Undo:  func() { undone = append(undone, n) },
		})
	}
	if got := h.UndoLen(); got != total {
		t.Fatalf("unlimited UndoLen = %d, want %d", got, total)
	}
	if got := h.DroppedCount(); got != 0 {
		t.Fatalf("unlimited DroppedCount = %d, want 0", got)
	}

	count := 0
	for h.Undo() {
		count++
	}
	if count != total || len(undone) != total {
		t.Fatalf("undone count = %d (len=%d), want %d", count, len(undone), total)
	}
	if undone[0] != total || undone[total-1] != 1 {
		t.Fatalf("undone endpoints = [%d ... %d], want [%d ... 1]", undone[0], undone[total-1], total)
	}
}
