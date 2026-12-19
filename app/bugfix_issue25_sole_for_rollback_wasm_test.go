//go:build js && wasm

package app

import (
	"context"
	"slices"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// A For that is the sole child of an element first tries the fast serialize
// mount. Row 0 is fast-mountable and row 1 is not, so the attempt rolls back and
// the eager path renders the rows again. This pins the measured behaviour: each
// row renders three times, the discarded attempt's owners are disposed, and the
// owners of the last two renders are live. Render side effects must therefore be
// owner-scoped.
func TestSoleForRollbackRendersPerRowAndLeaksNoOwners(t *testing.T) {
	d := newFakeDOM(t)
	ctx, _, rt := newTestWasmRuntime(t, nil)
	list := rx.NewKeyedList([]string{"a", "b"}, func(s string) string { return s })

	renders := make([]int, 2)
	var owners []*rx.Owner
	node := h.Ul(h.For(list, func(rc context.Context, it rx.Read[string], idx rx.Read[int]) h.Node {
		i := idx.Peek()
		renders[i]++
		if o, ok := rx.OwnerFromContext(rc); ok {
			owners = append(owners, o)
		}
		if i == 0 {
			return h.Li(h.Text(it.Get))
		}
		// Not a single element: makes the fast attempt roll back.
		return h.Fragment(h.Li(h.Text(it.Get)))
	}))

	root := d.makeDiv("sole-for-rollback")
	if _, err := mountRootNode(ctx, rt, root, node); err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(renders, []int{3, 3}) {
		t.Fatalf("got Render calls per index %v, want [3 3] (measured; the double render documented in the issue)", renders)
	}
	for k, o := range owners {
		if wantLive := k >= len(owners)-2; o.Disposed() == wantLive {
			t.Fatalf("got owner %d disposed=%v, want disposed=%v (first attempt disposed, final render live)", k, o.Disposed(), !wantLive)
		}
	}
	live := 0
	for _, o := range owners {
		if !o.Disposed() {
			live++
		}
	}
	if live != 2 {
		t.Fatalf("got %d live row owners after mount, want 2 (the discarded attempt's owners must be disposed)", live)
	}
	if got := childTexts(root.Get("firstChild")); !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("got DOM rows %v, want [a b]", got)
	}
}
