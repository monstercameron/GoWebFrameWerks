package rx

import (
	"context"
	"errors"
	"testing"
)

func TestUnitSelectorInternalUntrackedAndMemoFresh(t *testing.T) {
	t.Parallel()

	ctx, root := NewRootContext(context.Background())
	t.Cleanup(root.Dispose)

	selected := New(1)
	sel := NewSelector(ctx, selected.Get)

	// Untracked Is must not allocate an entry in sel.subs.
	if !sel.IsSelected(Untracked(), 1) {
		t.Fatal("got false, want true")
	}
	if sel.IsSelected(Untracked(), 99) {
		t.Fatal("got true, want false")
	}
	sel.mu.RLock()
	nSubs := len(sel.subs)
	sel.mu.RUnlock()
	if nSubs != 0 {
		t.Fatalf("got len(sel.subs)=%d after Untracked Is, want 0", nSubs)
	}

	// Selector consumed through a Memo exercises sourceVersion and ensureFreshLocked.
	m := NewMemo(ctx, func(tr *Track) bool {
		return sel.IsSelected(tr, 2)
	})
	var seen []bool
	WatchSync(ctx, func(tr *Track) {
		seen = append(seen, m.Get(tr))
	})
	// Unrelated transition 1 -> 3 keeps memo cached without recomputing.
	selected.Set(3)
	selected.Set(2)
	selected.Set(4)
	if len(seen) != 3 || seen[0] || !seen[1] || seen[2] {
		t.Fatalf("got seen=%v, want [false true false]", seen)
	}

	// Direct check of selectorKey sourceVersion / ensureFreshLocked contract.
	sel.mu.RLock()
	keySlot := sel.subs[2]
	sel.mu.RUnlock()
	if keySlot == nil {
		t.Fatal("expected active slot for key 2")
	}
	if got, want := keySlot.ensureFreshLocked(nil, nil), keySlot.sourceVersion(); got != want {
		t.Fatalf("got ensureFreshLocked=%d, want sourceVersion=%d", got, want)
	}
}

func TestUnitHistoryInternalClearsRefs(t *testing.T) {
	t.Parallel()

	ctx, owner := NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)

	p0, p1, p2, p3 := new(int), new(int), new(int), new(int)
	h := NewHistory(ctx, p0)
	h.Push(p1)
	h.Push(p2)
	if !h.Undo() {
		t.Fatal("got Undo=false, want true")
	}
	// Popped undo slot must be zeroed.
	if cap(h.undo) > len(h.undo) && h.undo[:cap(h.undo)][len(h.undo)] != nil {
		t.Fatal("popped undo slot retained pointer reference")
	}
	// Branch push must zero redo backing array.
	oldRedo := h.redo[:cap(h.redo)]
	h.Push(p3)
	if oldRedo[0] != nil {
		t.Fatal("cleared redo slot retained pointer reference")
	}
}

func TestUnitCommandHistoryInternalClearsRefs(t *testing.T) {
	t.Parallel()

	ctx, owner := NewRootContext(context.Background())
	h := NewCommandHistory(ctx)
	h.Record(Command{Label: "a", Undo: func() {}})
	h.Record(Command{Label: "b", Undo: func() {}})
	oldUndo := h.undo[:cap(h.undo)]
	h.Undo()
	if oldUndo[1].Label != "" || oldUndo[1].Undo != nil {
		t.Fatal("popped command undo slot was not zeroed")
	}
	owner.Dispose()
	if h.undo != nil || h.redo != nil || h.batchCmds != nil {
		t.Fatal("owner dispose did not release CommandHistory slices")
	}
}

func TestUnitPersistInternalErrors(t *testing.T) {
	t.Parallel()

	var nilBag *PersistBag
	if err := nilBag.DecodeWire(`{}`); !errors.Is(err, errPersistNilBag) {
		t.Fatalf("got err=%v, want errPersistNilBag", err)
	}
	b := NewPersistBag()
	if err := b.DecodeWire(`{invalid`); !errors.Is(err, errPersistWireFormat) {
		t.Fatalf("got err=%v, want errPersistWireFormat", err)
	}
}
