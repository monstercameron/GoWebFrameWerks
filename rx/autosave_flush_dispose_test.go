package rx_test

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// pendingAutoSaveEdit leaves one debounced edit pending on a fresh owner and
// returns the owner, the controller, and a function reporting the saved values.
func pendingAutoSaveEdit(t *testing.T) (*rx.Owner, *rx.AutoSaveController[string], func() []string) {
	t.Helper()
	ctx, owner := rx.NewRootContext(context.Background())
	src := rx.New("a")
	var mu sync.Mutex
	var saved []string
	c := rx.AutoSave(ctx, src.Get, time.Hour, func(_ context.Context, v string) error {
		mu.Lock()
		saved = append(saved, v)
		mu.Unlock()
		return nil
	})
	src.Set("b")
	return owner, c, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(saved)
	}
}

// Flush before the owner disposes saves the pending edit.
func TestAutoSaveFlushBeforeDisposeSavesPendingEdit(t *testing.T) {
	owner, c, savedValues := pendingAutoSaveEdit(t)
	c.Flush()
	owner.Dispose()
	if got := savedValues(); !slices.Equal(got, []string{"b"}) {
		t.Fatalf("got saves %v after Flush, want [b]", got)
	}
}

// A pending edit is dropped when the owner disposes, even if a flush is
// registered as an owner cleanup: the context is done by then, so Flush is a
// no-op. This pins the documented contract.
func TestAutoSaveDisposeDropsPendingEditEvenWithFlushCleanup(t *testing.T) {
	owner, c, savedValues := pendingAutoSaveEdit(t)
	owner.OnCleanup(func() { c.Flush() })
	owner.Dispose()
	if got := savedValues(); len(got) != 0 {
		t.Fatalf("got saves %v on dispose, want none (pending edit dropped)", got)
	}
}
