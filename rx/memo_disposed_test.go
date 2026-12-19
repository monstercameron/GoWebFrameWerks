package rx_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// After the owner disposes, Memo.Get and Peek return the last value cached
// before disposal. They do not recompute, so a source write after disposal and
// a source write that was never read before disposal are both invisible.
func TestMemoAfterOwnerDisposeReturnsLastCachedValue(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	src := rx.New(1)
	m := rx.NewMemo(ctx, func(tr *rx.Track) int { return src.Get(tr) * 10 })

	if got := m.Get(rx.Untracked()); got != 10 {
		t.Fatalf("got %d before dispose, want 10", got)
	}
	owner.Dispose()

	src.Set(2)
	if got := m.Get(rx.Untracked()); got != 10 {
		t.Fatalf("got %d after dispose and a source write, want 10 (last cached value)", got)
	}
	if got := m.Peek(); got != 10 {
		t.Fatalf("got Peek %d after dispose, want 10 (last cached value)", got)
	}
}

// A source change that was dirty but never read before disposal is not
// applied: the memo keeps the value cached before the change.
func TestMemoDirtyAtDisposeKeepsStaleCachedValue(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	src := rx.New(1)
	m := rx.NewMemo(ctx, func(tr *rx.Track) int { return src.Get(tr) * 10 })
	_ = m.Get(rx.Untracked())

	src.Set(3)
	owner.Dispose()
	if got := m.Peek(); got != 10 {
		t.Fatalf("got %d for a memo dirty at dispose, want 10 (stale cached value)", got)
	}
}
