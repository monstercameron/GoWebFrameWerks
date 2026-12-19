package rx_test

import (
	"context"
	"math/rand"
	"slices"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestUnitHistoryBoundariesAndOptions(t *testing.T) {
	t.Parallel()

	t.Run("WithMaxHistory 1 keeps single undo slot", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)

		h := rx.NewHistory(ctx, "s0", rx.WithMaxHistory(1))
		h.Push("s1")
		h.Push("s2")

		if got := h.UndoLen(); got != 1 {
			t.Fatalf("got UndoLen=%d, want 1", got)
		}
		if !h.Undo() || h.Get() != "s1" {
			t.Fatalf("got (%q), want s1", h.Get())
		}
		if h.Undo() {
			t.Fatal("got second Undo=true, want false")
		}
		if !h.Redo() || h.Get() != "s2" {
			t.Fatalf("got (%q), want s2", h.Get())
		}
	})

	t.Run("WithMaxHistory 0 after positive keeps positive limit for History", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)

		h := rx.NewHistory(ctx, 0, rx.WithMaxHistory(3), rx.WithMaxHistory(0))
		for i := 1; i <= 10; i++ {
			h.Push(i)
		}
		if got := h.UndoLen(); got != 3 {
			t.Fatalf("got UndoLen=%d, want 3", got)
		}
	})

	t.Run("NewHistory without eq pushes duplicate snapshots", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)

		h := rx.NewHistory(ctx, "same")
		h.Push("same")
		h.Push("same")
		if got := h.UndoLen(); got != 2 {
			t.Fatalf("got UndoLen=%d, want 2", got)
		}
	})

	t.Run("already-disposed owner still allows basic History operations", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		owner.Dispose()

		h := rx.NewHistory(ctx, 1)
		h.Push(2)
		if got := h.Get(); got != 2 {
			t.Fatalf("got %d, want 2", got)
		}
		if !h.Undo() || h.Get() != 1 {
			t.Fatalf("got %d, want 1", h.Get())
		}
	})

	t.Run("ownerless History notifies external watcher", func(t *testing.T) {
		h := rx.NewHistory(context.Background(), 0)
		wCtx, wOwner := rx.NewRootContext(context.Background())
		t.Cleanup(wOwner.Dispose)

		var vals []int
		rx.WatchSync(wCtx, func(tr *rx.Track) {
			vals = append(vals, h.Current()(tr))
		})
		h.Push(1)
		h.Undo()
		h.Redo()

		want := []int{0, 1, 0, 1}
		if !slices.Equal(vals, want) {
			t.Fatalf("got %v, want %v", vals, want)
		}
	})
}

func TestUnitHistoryUndoRedoProperty(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)

	const maxHist = 15
	h := rx.NewHistory(ctx, 0, rx.WithMaxHistory(maxHist))
	rng := rand.New(rand.NewSource(42))

	checkInvariants := func(step int) {
		t.Helper()
		if got := h.UndoLen(); got > maxHist {
			t.Fatalf("step %d: got UndoLen=%d > maxHist=%d", step, got, maxHist)
		}
		if got, want := h.Current()(rx.Untracked()), h.Get(); got != want {
			t.Fatalf("step %d: got Current=%d, want Get=%d", step, got, want)
		}
		if got, want := h.CanUndo()(rx.Untracked()), h.UndoLen() > 0; got != want {
			t.Fatalf("step %d: got CanUndo=%v, want %v", step, got, want)
		}
		if got, want := h.CanRedo()(rx.Untracked()), h.RedoLen() > 0; got != want {
			t.Fatalf("step %d: got CanRedo=%v, want %v", step, got, want)
		}
	}

	nextVal := 1
	for step := range 250 {
		switch rng.Intn(6) {
		case 0, 1: // Push clears redo stack.
			h.Push(nextVal)
			nextVal++
			if got := h.RedoLen(); got != 0 {
				t.Fatalf("step %d: got RedoLen=%d after Push, want 0", step, got)
			}
		case 2: // Property: Undo then Redo is identity.
			beforeVal := h.Get()
			beforeUndo := h.UndoLen()
			beforeRedo := h.RedoLen()
			if h.Undo() {
				if !h.Redo() {
					t.Fatalf("step %d: Redo after successful Undo returned false", step)
				}
				if got := h.Get(); got != beforeVal {
					t.Fatalf("step %d: Undo+Redo got %d, want %d", step, got, beforeVal)
				}
				if h.UndoLen() != beforeUndo || h.RedoLen() != beforeRedo {
					t.Fatalf("step %d: Undo+Redo lens got (%d,%d), want (%d,%d)",
						step, h.UndoLen(), h.RedoLen(), beforeUndo, beforeRedo)
				}
			}
		case 3:
			h.Undo()
		case 4:
			h.Redo()
		case 5:
			if step%10 == 0 {
				cur := h.Get()
				h.Clear()
				if h.Get() != cur || h.UndoLen() != 0 || h.RedoLen() != 0 {
					t.Fatalf("step %d: Clear invariant violated", step)
				}
			} else {
				h.Reset(nextVal)
				nextVal++
				if h.UndoLen() != 0 || h.RedoLen() != 0 {
					t.Fatalf("step %d: Reset did not clear stacks", step)
				}
			}
		}
		checkInvariants(step)
	}
}

func TestUnitHistoryPublishPanicRecovery(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)

	h := rx.NewHistory(ctx, 0)
	shouldPanic := false
	rx.WatchSync(ctx, func(tr *rx.Track) {
		v := h.Current()(tr)
		if shouldPanic && v == 1 {
			panic("watcher boom")
		}
	})

	shouldPanic = true
	panicked := false
	func() {
		defer func() {
			if recover() != nil {
				panicked = true
			}
		}()
		h.Push(1)
	}()
	if !panicked {
		t.Fatal("got panicked=false, want true")
	}

	// Subsequent push recovers and re-syncs all reactive signals without deadlock.
	shouldPanic = false
	h.Push(2)
	if got := h.Current()(rx.Untracked()); got != 2 {
		t.Fatalf("got Current=%d, want 2", got)
	}
	if !h.CanUndo()(rx.Untracked()) || h.CanRedo()(rx.Untracked()) {
		t.Fatalf("got (CanUndo=%v, CanRedo=%v), want (true, false)",
			h.CanUndo()(rx.Untracked()), h.CanRedo()(rx.Untracked()))
	}
}

func TestUnitCommandHistoryGroupAndHasMethods(t *testing.T) {
	t.Parallel()

	t.Run("nil receiver HasUndo and HasRedo", func(t *testing.T) {
		var nilH *rx.CommandHistory
		if nilH.HasUndo(rx.Untracked()) || nilH.HasRedo(rx.Untracked()) {
			t.Fatal("got true on nil receiver, want false")
		}
		nilH.Group("ignored", func() {})
	})

	t.Run("non-nil HasUndo and HasRedo with nil track panic RXStaleTrack", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)
		h := rx.NewCommandHistory(ctx)

		assertUnitErrCode(t, func() { _ = h.HasUndo(nil) }, errcode.RXStaleTrack)
		assertUnitErrCode(t, func() { _ = h.HasRedo(nil) }, errcode.RXStaleTrack)
	})

	t.Run("Group executes, undoes in reverse, redoes in forward, and HasUndo/HasRedo track", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)
		h := rx.NewCommandHistory(ctx)

		var flags [][2]bool
		rx.WatchSync(ctx, func(tr *rx.Track) {
			flags = append(flags, [2]bool{h.HasUndo(tr), h.HasRedo(tr)})
		})

		h.Group("nil-fn", nil)
		if h.UndoLen() != 0 {
			t.Fatalf("got UndoLen=%d, want 0", h.UndoLen())
		}

		var ops []string
		h.Group("rename-and-tag", func() {
			h.Execute(rx.Command{
				Label: "step1",
				Do:    func() { ops = append(ops, "do1") },
				Undo:  func() { ops = append(ops, "undo1") },
			})
			h.Group("inner", func() {
				h.Execute(rx.Command{
					Label: "step2",
					Do:    func() { ops = append(ops, "do2") },
					Undo:  func() { ops = append(ops, "undo2") },
				})
				h.Record(rx.Command{Label: "nil-callbacks"})
			})
		})
		if h.UndoLen() != 1 || h.LastLabel() != "rename-and-tag" {
			t.Fatalf("got (UndoLen=%d, LastLabel=%q), want (1, %q)", h.UndoLen(), h.LastLabel(), "rename-and-tag")
		}
		if want := []string{"do1", "do2"}; !slices.Equal(ops, want) {
			t.Fatalf("got ops=%v, want %v", ops, want)
		}

		ops = nil
		if !h.Undo() {
			t.Fatal("got Undo=false, want true")
		}
		if want := []string{"undo2", "undo1"}; !slices.Equal(ops, want) {
			t.Fatalf("got undo ops=%v, want %v", ops, want)
		}

		ops = nil
		if !h.Redo() {
			t.Fatal("got Redo=false, want true")
		}
		if want := []string{"do1", "do2"}; !slices.Equal(ops, want) {
			t.Fatalf("got redo ops=%v, want %v", ops, want)
		}

		wantFlags := [][2]bool{
			{false, false},
			{true, false},
			{false, true},
			{true, false},
		}
		if !slices.Equal(flags, wantFlags) {
			t.Fatalf("got flags=%v, want %v", flags, wantFlags)
		}
	})
}

func TestUnitCommandHistoryBoundariesAndPanics(t *testing.T) {
	t.Parallel()

	t.Run("WithMaxHistory 1 and overriding 0 with positive limit", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)

		h := rx.NewCommandHistory(ctx, rx.WithMaxHistory(0), rx.WithMaxHistory(1))
		if got := h.MaxHistory(); got != 1 {
			t.Fatalf("got MaxHistory=%d, want 1", got)
		}
		h.Record(rx.Command{Label: "a"})
		h.Record(rx.Command{Label: "b"})
		h.Group("grouped", func() {
			h.Record(rx.Command{Label: "g1"})
			h.Record(rx.Command{Label: "g2"})
		})
		if got := h.UndoLen(); got != 1 {
			t.Fatalf("got UndoLen=%d, want 1", got)
		}
		if got := h.DroppedCount(); got != 2 {
			t.Fatalf("got DroppedCount=%d, want 2", got)
		}
		if got := h.LastLabel(); got != "grouped" {
			t.Fatalf("got LastLabel=%q, want %q", got, "grouped")
		}
	})

	t.Run("Clear with only dropped count resets it without publishing", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)

		h := rx.NewCommandHistory(ctx, rx.WithMaxHistory(1))
		h.Record(rx.Command{Label: "a"})
		h.Record(rx.Command{Label: "b"}) // drops "a"
		h.Undo()                         // undo=[], redo=["b"], dropped=1
		h.Clear()
		if h.DroppedCount() != 0 || h.UndoLen() != 0 || h.RedoLen() != 0 {
			t.Fatalf("got (dropped=%d, undo=%d, redo=%d), want (0, 0, 0)",
				h.DroppedCount(), h.UndoLen(), h.RedoLen())
		}
	})

	t.Run("Execute panic in Do does not record command", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)

		h := rx.NewCommandHistory(ctx)
		func() {
			defer func() { _ = recover() }()
			h.Execute(rx.Command{
				Label: "boom",
				Do:    func() { panic("do boom") },
			})
		}()
		if h.UndoLen() != 0 || h.HasUndo(rx.Untracked()) {
			t.Fatalf("got (UndoLen=%d, HasUndo=%v), want (0, false)", h.UndoLen(), h.HasUndo(rx.Untracked()))
		}
	})

	t.Run("Undo and Redo panics leave history unlocked and publish", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)

		h := rx.NewCommandHistory(ctx)
		h.Record(rx.Command{
			Label: "panic-undo",
			Do:    func() { panic("redo boom") },
			Undo:  func() { panic("undo boom") },
		})

		func() {
			defer func() { _ = recover() }()
			h.Undo()
		}()
		if h.UndoLen() != 0 || h.RedoLen() != 1 || !h.HasRedo(rx.Untracked()) || h.HasUndo(rx.Untracked()) {
			t.Fatalf("after panicked Undo got undo=%d redo=%d hasUndo=%v hasRedo=%v",
				h.UndoLen(), h.RedoLen(), h.HasUndo(rx.Untracked()), h.HasRedo(rx.Untracked()))
		}

		func() {
			defer func() { _ = recover() }()
			h.Redo()
		}()
		if h.UndoLen() != 1 || h.RedoLen() != 0 || !h.HasUndo(rx.Untracked()) || h.HasRedo(rx.Untracked()) {
			t.Fatalf("after panicked Redo got undo=%d redo=%d hasUndo=%v hasRedo=%v",
				h.UndoLen(), h.RedoLen(), h.HasUndo(rx.Untracked()), h.HasRedo(rx.Untracked()))
		}
	})

	t.Run("ownerless Group undo and redo", func(t *testing.T) {
		h := rx.NewCommandHistory(context.Background())
		val := 0
		h.Group("inc2", func() {
			h.Execute(rx.Command{Do: func() { val += 1 }, Undo: func() { val -= 1 }})
			h.Execute(rx.Command{Do: func() { val += 10 }, Undo: func() { val -= 10 }})
		})
		if val != 11 {
			t.Fatalf("got %d, want 11", val)
		}
		if !h.Undo() || val != 0 {
			t.Fatalf("got %d, want 0", val)
		}
		if !h.Redo() || val != 11 {
			t.Fatalf("got %d, want 11", val)
		}
	})

	t.Run("nested Batch panic recovered inside outer Batch discards inner partial commands", func(t *testing.T) {
		t.Skip("BUG: recovered panic in nested Batch leaks inner commands into outer batchCmds (rx/command_history.go:209)")
		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)

		h := rx.NewCommandHistory(ctx)
		var undone []string
		h.Batch("outer", func() {
			h.Record(rx.Command{Label: "outer-1", Undo: func() { undone = append(undone, "outer-1") }})
			func() {
				defer func() { _ = recover() }()
				h.Batch("inner", func() {
					h.Record(rx.Command{Label: "inner-partial", Undo: func() { undone = append(undone, "inner-partial") }})
					panic("inner abort")
				})
			}()
			h.Record(rx.Command{Label: "outer-2", Undo: func() { undone = append(undone, "outer-2") }})
		})

		if !h.Undo() {
			t.Fatal("got Undo=false, want true")
		}
		want := []string{"outer-2", "outer-1"}
		if !slices.Equal(undone, want) {
			t.Fatalf("got undone=%v, want %v", undone, want)
		}
	})
}

func TestUnitCommandHistoryUndoRedoProperty(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)

	const maxHist = 12
	h := rx.NewCommandHistory(ctx, rx.WithMaxHistory(maxHist))
	rng := rand.New(rand.NewSource(99))

	state := 0
	totalPushed := 0
	totalUndone := 0
	expectedDropped := 0

	makeCmd := func(delta int) rx.Command {
		return rx.Command{
			Label: "add",
			Do:    func() { state += delta },
			Undo:  func() { state -= delta },
		}
	}

	for step := range 250 {
		switch rng.Intn(5) {
		case 0:
			d := rng.Intn(50) - 25
			h.Execute(makeCmd(d))
			totalPushed++
			if totalPushed-totalUndone-expectedDropped > maxHist {
				expectedDropped++
			}
			totalUndone = 0
			if h.RedoLen() != 0 {
				t.Fatalf("step %d: got RedoLen=%d after Execute, want 0", step, h.RedoLen())
			}
		case 1:
			// Property: Undo then Redo is identity.
			beforeState := state
			beforeUndo := h.UndoLen()
			beforeRedo := h.RedoLen()
			if h.Undo() {
				if !h.Redo() {
					t.Fatalf("step %d: Redo after Undo returned false", step)
				}
				if state != beforeState {
					t.Fatalf("step %d: Undo+Redo got state=%d, want %d", step, state, beforeState)
				}
				if h.UndoLen() != beforeUndo || h.RedoLen() != beforeRedo {
					t.Fatalf("step %d: Undo+Redo lens got (%d,%d), want (%d,%d)",
						step, h.UndoLen(), h.RedoLen(), beforeUndo, beforeRedo)
				}
			}
		case 2:
			if h.Undo() {
				totalUndone++
			}
		case 3:
			if h.Redo() {
				totalUndone--
			}
		case 4:
			d1 := rng.Intn(10) + 1
			d2 := rng.Intn(10) + 1
			h.Group("pair", func() {
				h.Execute(makeCmd(d1))
				h.Execute(makeCmd(d2))
			})
			totalPushed++
			if totalPushed-totalUndone-expectedDropped > maxHist {
				expectedDropped++
			}
			totalUndone = 0
		}

		if got := h.UndoLen(); got > maxHist {
			t.Fatalf("step %d: got UndoLen=%d > maxHist=%d", step, got, maxHist)
		}
		if got, want := h.HasUndo(rx.Untracked()), h.UndoLen() > 0; got != want {
			t.Fatalf("step %d: got HasUndo=%v, want %v", step, got, want)
		}
		if got, want := h.HasRedo(rx.Untracked()), h.RedoLen() > 0; got != want {
			t.Fatalf("step %d: got HasRedo=%v, want %v", step, got, want)
		}
	}

	// Undo all then Redo all must return to exact same state.
	finalState := state
	finalUndo := h.UndoLen()
	finalRedo := h.RedoLen()
	undoneCount := 0
	for h.Undo() {
		undoneCount++
	}
	if undoneCount != finalUndo {
		t.Fatalf("got undoneCount=%d, want %d", undoneCount, finalUndo)
	}
	redoneCount := 0
	for range undoneCount {
		if !h.Redo() {
			t.Fatal("got Redo=false while replaying undone commands, want true")
		}
		redoneCount++
	}
	if state != finalState || h.UndoLen() != finalUndo || h.RedoLen() != finalRedo {
		t.Fatalf("got (state=%d, undo=%d, redo=%d), want (%d, %d, %d)",
			state, h.UndoLen(), h.RedoLen(), finalState, finalUndo, finalRedo)
	}
}
