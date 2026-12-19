package a11y

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestTrackFirstPredicates(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	t.Cleanup(root.Dispose)
	u := rx.Untracked()

	tv := NewTreeView(ctx, TreeOptions{
		Nodes: []TreeNode{{ID: "a", Children: []TreeNode{{ID: "a1"}}}, {ID: "b"}},
	})
	tv.Toggle("a")
	tv.Select("b")
	for _, tc := range []struct {
		id                         string
		wantExpanded, wantSelected bool
	}{
		{id: "a", wantExpanded: true},
		{id: "a1"},
		{id: "b", wantSelected: true},
		{id: "missing"},
	} {
		if got := tv.IsExpanded(u, tc.id); got != tc.wantExpanded {
			t.Errorf("IsExpanded(%q): got %v, want %v", tc.id, got, tc.wantExpanded)
		}
		if got := tv.IsSelected(u, tc.id); got != tc.wantSelected {
			t.Errorf("IsSelected(%q): got %v, want %v", tc.id, got, tc.wantSelected)
		}
	}

	st := NewStepper(ctx, StepperOptions{Steps: []StepDef{{ID: "one"}, {ID: "two"}}})
	st.CompleteCurrent()
	for i, want := range []bool{true, false} {
		if got := st.IsCompleted(u, i); got != want {
			t.Errorf("IsCompleted(%d) after CompleteCurrent: got %v, want %v", i, got, want)
		}
	}

	acc := NewAccordion(ctx, 3)
	acc.Expand(1)
	for i := range 3 {
		if got, want := acc.IsExpanded(u, i), i == 1; got != want {
			t.Errorf("IsExpanded(%d) after Expand(1): got %v, want %v", i, got, want)
		}
	}
	bound := rx.At(acc.IsExpanded, 1)
	acc.Collapse(1)
	if bound(u) {
		t.Errorf("rx.At(acc.IsExpanded, 1) after Collapse(1): got true, want false")
	}
}

func TestIsOpenMatchesOpenSignal(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	t.Cleanup(root.Dispose)
	u := rx.Untracked()
	dlg := NewDialog(ctx, DialogOptions{})
	if dlg.IsOpen(u) {
		t.Errorf("IsOpen before Show: got true, want false")
	}
	dlg.Show()
	if got, want := dlg.IsOpen(u), dlg.OpenSignal().Peek(); !got || got != want {
		t.Errorf("IsOpen after Show: got %v, want %v (Open signal %v)", got, true, want)
	}
	tip := NewTooltip(ctx, TooltipOptions{})
	tip.Show()
	tip.Close()
	if tip.IsOpen(u) {
		t.Errorf("Tooltip IsOpen after Close: got true, want false")
	}
}
