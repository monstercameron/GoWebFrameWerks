//go:build !fwdev

package devcomp_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/devcomp"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestProductionIsNoOp pins the production contract: no identity is captured,
// nothing is registered, and no node gains a data-fw-owner attribute.
func TestProductionIsNoOp(t *testing.T) {
	t.Cleanup(devcomp.SetTagging(true)) // even a dev server's request changes nothing
	fn := func(context.Context) view.Node { return &view.ElementNode{Tag: "li"} }
	if got := devcomp.New("for-row", fn); got != nil {
		t.Errorf("New() = %v, want nil outside fwdev", got)
	}
	if got := devcomp.NewPage("page", "/", fn); got != nil {
		t.Errorf("NewPage() = %v, want nil outside fwdev", got)
	}

	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()
	if id := devcomp.Enter(ctx, nil, "k", true); id != 0 {
		t.Errorf("Enter() = %d, want 0", id)
	}
	n := &view.ElementNode{Tag: "li"}
	if got := devcomp.Exit(7, n); got != view.Node(n) {
		t.Errorf("Exit() changed the node outside fwdev")
	}
	wrapped := devcomp.Branch("if", fn, fn)
	el := wrapped(ctx).(*view.ElementNode)
	if len(el.Items) != 0 {
		t.Errorf("Branch() tagged the root outside fwdev: %+v", el.Items)
	}
	if got := devhook.Components(); got != nil {
		t.Errorf("Components() = %v, want nil", got)
	}
}
