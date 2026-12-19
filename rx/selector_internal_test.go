package rx

import (
	"context"
	"testing"
)

func TestSelectorRemoveSubZerosKeyInSlab(t *testing.T) {
	t.Parallel()

	ctx, root := NewRootContext(context.Background())
	defer root.Dispose()

	k1 := new(int)
	*k1 = 101
	k2 := new(int)
	*k2 = 202

	selected := New(k1)
	sel := NewSelector(ctx, selected.Get)

	child := NewChildOwner(root)
	childCtx := WithOwner(ctx, child)
	var matched bool
	WatchSync(childCtx, func(tr *Track) {
		matched = sel.IsSelected(tr, k2)
	})
	if matched {
		t.Fatalf("expected initial match=false")
	}

	sel.mu.RLock()
	slot := sel.subs[k2]
	sel.mu.RUnlock()
	if slot == nil || slot.key != k2 || slot.parent != sel {
		t.Fatalf("expected active selectorKey slot for k2")
	}

	// Disposing child removes the sole subscriber for k2 and must zero slot.key and slot.parent
	// so pointer-bearing keys are not retained in sel.keySlab.
	child.Dispose()

	sel.mu.RLock()
	_, stillPresent := sel.subs[k2]
	sel.mu.RUnlock()
	if stillPresent {
		t.Fatalf("expected k2 to be deleted from sel.subs")
	}
	slot.mu.RLock()
	gotKey := slot.key
	gotParent := slot.parent
	slot.mu.RUnlock()
	if gotKey != nil {
		t.Fatalf("slot.key = %v, want nil (zeroed on deletion)", gotKey)
	}
	if gotParent != nil {
		t.Fatalf("slot.parent = %v, want nil (cleared on deletion)", gotParent)
	}
}
