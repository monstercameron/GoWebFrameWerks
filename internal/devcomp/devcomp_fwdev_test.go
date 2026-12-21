//go:build fwdev

package devcomp_test

import (
	"context"
	"runtime"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/devcomp"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func userRow(context.Context) view.Node { return &view.ElementNode{Tag: "li"} }

func TestEnterExitRecordsAndTags(t *testing.T) {
	t.Cleanup(devcomp.SetTagging(true))
	devhook.ResetComponents()
	t.Cleanup(devhook.ResetComponents)

	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()
	rowOwner := root.NewChild()
	defer rowOwner.Dispose()
	rowCtx := rx.WithOwner(ctx, rowOwner)

	fn := devcomp.New("for-row", userRow)
	id := devcomp.Enter(rowCtx, fn, "42", true)
	if id == 0 {
		t.Fatalf("Enter() = 0, want an owner ID")
	}
	node := devcomp.Exit(id, userRow(rowCtx))
	el, ok := node.(*view.ElementNode)
	if !ok {
		t.Fatalf("Exit() = %T, want *view.ElementNode", node)
	}
	var tagged bool
	for _, it := range el.Items {
		if a, ok := it.(view.Attr); ok && a.Name == devcomp.OwnerAttr && a.Value != "" {
			tagged = true
		}
	}
	if !tagged {
		t.Errorf("Exit() did not add %s", devcomp.OwnerAttr)
	}

	d, ok := devhook.ComponentByID(id)
	if !ok {
		t.Fatalf("component %d not registered", id)
	}
	if d.Name != "devcomp_test.userRow" || d.Kind != "for-row" || d.Key != "42" || !d.HasKey {
		t.Errorf("component = %+v, want devcomp_test.userRow for-row key 42", d.ComponentInfo)
	}
	if d.File != "devcomp/devcomp_fwdev_test.go" || d.Line <= 0 {
		t.Errorf("source = %s:%d, want devcomp/devcomp_fwdev_test.go with a line", d.File, d.Line)
	}

	rowOwner.Dispose()
	if devhook.HasComponent(id) {
		t.Errorf("component still registered after its owner was disposed")
	}
}

func TestExitZeroIDLeavesNode(t *testing.T) {
	n := &view.ElementNode{Tag: "li"}
	if got := devcomp.Exit(0, n); got != view.Node(n) {
		t.Errorf("Exit(0) = %#v, want the node unchanged", got)
	}
}

func TestNewPageRecordsRoute(t *testing.T) {
	t.Cleanup(devcomp.SetTagging(true))
	devhook.ResetComponents()
	t.Cleanup(devhook.ResetComponents)

	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()
	id := devcomp.Enter(ctx, devcomp.NewPage("page", "/cart/{id}", userRow), "", false)
	d, ok := devhook.ComponentByID(id)
	if !ok || d.Route != "/cart/{id}" || d.Kind != "page" {
		t.Errorf("component = %+v ok=%v, want a page with route /cart/{id}", d.ComponentInfo, ok)
	}
}

func TestBranchNamesAndTagsEachCall(t *testing.T) {
	t.Cleanup(devcomp.SetTagging(true))
	devhook.ResetComponents()
	t.Cleanup(devhook.ResetComponents)

	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()
	then := func(context.Context) view.Node { return &view.ElementNode{Tag: "p"} }
	wrapped := devcomp.Branch("if", then, then)

	first := wrapped(ctx).(*view.ElementNode)
	if len(first.Items) != 1 {
		t.Fatalf("branch root has %d items, want the owner attr only", len(first.Items))
	}
	comps := devhook.Components()
	if len(comps) != 1 || comps[0].Kind != "if" {
		t.Fatalf("Components() = %+v, want one if component", comps)
	}
	if got := devcomp.Branch("if", then, nil); got != nil {
		t.Errorf("Branch(nil fn) is not nil")
	}
}

func TestServerIdentifiesOnlyWhenAsked(t *testing.T) {
	devhook.ResetComponents()
	t.Cleanup(devhook.ResetComponents)
	t.Cleanup(devcomp.SetTagging(false))
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	n := &view.ElementNode{Tag: "li"}
	id := devcomp.Enter(ctx, devcomp.New("for-row", userRow), "", false)
	got := devcomp.Exit(id, n)
	// A page (js/wasm) always identifies; a server only when asked.
	if runtime.GOARCH == "wasm" {
		if !devhook.HasComponent(id) {
			t.Errorf("page did not record a component")
		}
		return
	}
	if got != view.Node(n) || id != 0 {
		t.Errorf("server recorded owner %d and returned %#v, want nothing recorded and the node unchanged", id, got)
	}
}
