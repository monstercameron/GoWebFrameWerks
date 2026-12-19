package rx_test

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type bugfixRx3UncomparableErr struct{ tags []string }

func (e bugfixRx3UncomparableErr) Error() string { return "uncomparable" }

// TestBugfixRx3ActionQueueUncomparableErrors guards against a == b panicking on consecutive
// uncomparable errors while the signal lock is held.
func TestBugfixRx3ActionQueueUncomparableErrors(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		t.Cleanup(root.Dispose)

		act := rx.NewAction(ctx, func(_ context.Context, tag string) (string, error) {
			if tag == "done" {
				return "ok", nil
			}
			return "", bugfixRx3UncomparableErr{tags: []string{tag}}
		}, rx.WithConcurrency(rx.ActionQueue))
		act.Submit("a")
		act.Submit("b")
		act.Submit("done")
		synctest.Wait()
		if v, ok := act.Value(rx.Untracked()); !ok || v != "ok" {
			t.Fatalf("Value got (%q, %v), want (\"ok\", true)", v, ok)
		}
	})
}

// TestBugfixRx3NestedBatchPanicDiscardsInner guards against a recovered inner Batch panic
// leaking its partial commands into the outer batch.
func TestBugfixRx3NestedBatchPanicDiscardsInner(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)

	h := rx.NewCommandHistory(ctx)
	var undone []string
	rec := func(label string) {
		h.Record(rx.Command{Label: label, Undo: func() { undone = append(undone, label) }})
	}
	h.Batch("outer", func() {
		rec("outer-1")
		func() {
			defer func() { _ = recover() }()
			h.Batch("inner", func() {
				rec("inner-partial")
				panic("inner abort")
			})
		}()
		rec("outer-2")
	})
	if !h.Undo() {
		t.Fatal("got Undo=false, want true")
	}
	if want := []string{"outer-2", "outer-1"}; !slices.Equal(undone, want) {
		t.Fatalf("got undone=%v, want %v", undone, want)
	}
}
