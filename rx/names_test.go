package rx

import (
	"context"
	"testing"
)

func TestAtBindsArgument(t *testing.T) {
	ctx, root := NewRootContext(context.Background())
	t.Cleanup(root.Dispose)
	src := New("b")
	sel := NewSelector[string](ctx, src.Get)

	tests := []struct {
		name string
		get  Getter[bool]
		want bool
	}{
		{name: "selected key", get: At(sel.IsSelected, "b"), want: true},
		{name: "other key", get: At(sel.IsSelected, "a"), want: false},
		{name: "nil read yields zero", get: At[string, bool](nil, "b"), want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.get(Untracked()); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}

	get := At(sel.IsSelected, "a")
	runs := 0
	WatchSync(ctx, func(tr *Track) {
		runs++
		get(tr)
	})
	src.Set("a")
	if runs != 2 {
		t.Errorf("runs after the key was selected: got %d, want 2", runs)
	}
	src.Set("c")
	if runs != 3 {
		t.Errorf("runs after the key was deselected: got %d, want 3", runs)
	}
	if allocs := testing.AllocsPerRun(100, func() { get(Untracked()) }); allocs != 0 {
		t.Errorf("allocations per read: got %v, want 0", allocs)
	}
}

func TestSelectorIsSelectedAndPeekSelected(t *testing.T) {
	ctx, root := NewRootContext(context.Background())
	t.Cleanup(root.Dispose)
	src := New(2)
	sel := NewSelector[int](ctx, src.Get)
	for _, key := range []int{1, 2, 3} {
		if got, want := sel.IsSelected(Untracked(), key), key == 2; got != want {
			t.Errorf("IsSelected(%d): got %v, want %v", key, got, want)
		}
		if got, want := sel.PeekSelected(key), key == 2; got != want {
			t.Errorf("PeekSelected(%d): got %v, want %v", key, got, want)
		}
	}
}

func TestHistoryCanUndoRedo(t *testing.T) {
	ctx, root := NewRootContext(context.Background())
	t.Cleanup(root.Dispose)
	h := NewHistory(ctx, 0)
	check := func(step string, wantUndo, wantRedo bool) {
		t.Helper()
		if got := h.CanUndo(Untracked()); got != wantUndo {
			t.Errorf("%s: CanUndo got %v, want %v", step, got, wantUndo)
		}
		if got := h.CanRedo(Untracked()); got != wantRedo {
			t.Errorf("%s: CanRedo got %v, want %v", step, got, wantRedo)
		}
	}
	check("initial", false, false)
	h.Push(1)
	check("after push", true, false)
	h.Undo()
	check("after undo", false, true)
	if got, want := h.Get(Untracked()), h.Peek(); got != want || got != 0 {
		t.Errorf("Get after undo: got %d, Peek %d, want 0", got, want)
	}

	var nilHistory *History[int]
	if nilHistory.CanUndo(Untracked()) || nilHistory.CanRedo(Untracked()) {
		t.Errorf("nil History: got true, want false for CanUndo and CanRedo")
	}
	if allocs := testing.AllocsPerRun(100, func() { h.CanUndo(Untracked()) }); allocs != 0 {
		t.Errorf("allocations per CanUndo: got %v, want 0", allocs)
	}
}

func TestTransitionPending(t *testing.T) {
	ctx, root := NewRootContext(context.Background())
	t.Cleanup(root.Dispose)
	ctx = WithTransitions(ctx)
	if TransitionPending(ctx)(Untracked()) {
		t.Errorf("TransitionPending with nothing queued: got true, want false")
	}
}
