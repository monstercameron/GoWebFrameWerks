//go:build fwdev

package rx_test

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func recordTestComponent(ctx context.Context, name, kind string) uint64 {
	return rxinternal.RecordComponent(ctx, devhook.ComponentMeta{Name: name, Kind: kind})
}

func newComponentRoot(t *testing.T) (context.Context, *rx.Owner) {
	t.Helper()
	devhook.ResetComponents()
	t.Cleanup(devhook.ResetComponents)
	ctx, root := rx.NewRootContext(context.Background())
	t.Cleanup(root.Dispose)
	return ctx, root
}

func TestRecordComponentParentage(t *testing.T) {
	ctx, root := newComponentRoot(t)
	page := root.NewChild()
	pageCtx := rx.WithOwner(ctx, page)
	// A plain child owner in between is not a component and must be skipped.
	mid := page.NewChild()
	row := mid.NewChild()

	pageID := recordTestComponent(pageCtx, "ui.Page", "page")
	rowID := recordTestComponent(rx.WithOwner(ctx, row), "ui.Row", "for-row")
	if pageID == 0 || rowID == 0 || pageID == rowID {
		t.Fatalf("IDs = %d and %d, want two distinct non-zero owner IDs", pageID, rowID)
	}

	d, ok := devhook.ComponentByID(rowID)
	if !ok {
		t.Fatalf("row component not registered")
	}
	if d.ParentID != pageID {
		t.Errorf("row ParentID = %d, want the page %d (the non-component owner is skipped)", d.ParentID, pageID)
	}
	if pd, _ := devhook.ComponentByID(pageID); pd.ParentID != 0 || pd.ChildCount != 1 {
		t.Errorf("page = %+v, want no parent and one child", pd.ComponentInfo)
	}
}

func TestRecordComponentWithoutOwner(t *testing.T) {
	devhook.ResetComponents()
	t.Cleanup(devhook.ResetComponents)
	if id := recordTestComponent(context.Background(), "x", "named"); id != 0 {
		t.Errorf("RecordComponent(no owner) = %d, want 0", id)
	}
	if got := devhook.Components(); got != nil {
		t.Errorf("Components() = %v, want none", got)
	}
}

func TestDevName(t *testing.T) {
	tests := []struct {
		name         string
		recordFirst  bool
		devName      string
		wantName     string
		wantKind     string
		wantRegister bool
	}{
		{name: "renames a framework component", recordFirst: true, devName: "Totals", wantName: "Totals", wantKind: "if", wantRegister: true},
		{name: "names an owner the framework did not record", devName: "Sidebar", wantName: "Sidebar", wantKind: "named", wantRegister: true},
		{name: "empty name changes nothing", recordFirst: true, devName: "", wantName: "ui.Cond.func1", wantKind: "if", wantRegister: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx, root := newComponentRoot(t)
			o := root.NewChild()
			cctx := rx.WithOwner(ctx, o)
			var id uint64
			if tc.recordFirst {
				id = recordTestComponent(cctx, "ui.Cond.func1", "if")
			}
			rx.DevName(cctx, tc.devName)
			comps := devhook.Components()
			if !tc.wantRegister {
				if len(comps) != 0 {
					t.Fatalf("Components() = %+v, want none", comps)
				}
				return
			}
			if len(comps) != 1 {
				t.Fatalf("len(Components()) = %d, want 1: %+v", len(comps), comps)
			}
			c := comps[0]
			if c.Name != tc.wantName || c.Kind != tc.wantKind {
				t.Errorf("component = %q (%s), want %q (%s)", c.Name, c.Kind, tc.wantName, tc.wantKind)
			}
			if tc.devName != "" {
				// The call site recorded is this test file, not rx internals.
				if c.File != "rx/dev_component_fwdev_test.go" || c.Line <= 0 {
					t.Errorf("source = %s:%d, want the DevName call site in rx/dev_component_fwdev_test.go", c.File, c.Line)
				}
			}
			if tc.recordFirst && c.OwnerID != id {
				t.Errorf("OwnerID = %d, want %d", c.OwnerID, id)
			}
		})
	}
}

func TestDevNameWithoutOwner(t *testing.T) {
	devhook.ResetComponents()
	t.Cleanup(devhook.ResetComponents)
	rx.DevName(context.Background(), "Orphan")
	if got := devhook.Components(); got != nil {
		t.Errorf("Components() = %v, want none for a context without an owner", got)
	}
}

func TestComponentReadsAndEffects(t *testing.T) {
	ctx, root := newComponentRoot(t)
	o := root.NewChild()
	cctx := rx.WithOwner(ctx, o)
	id := recordTestComponent(cctx, "ui.Cart", "page")

	qty := rx.New(2).DevKey("cart.qty")
	plain := rx.New("x")
	total := rx.NewMemo(cctx, func(t *rx.Track) int { return qty.Get(t) * 10 })
	rx.WatchSync(cctx, func(t *rx.Track) {
		_ = total.Get(t)
		_ = plain.Get(t)
	})

	d, ok := devhook.ComponentByID(id)
	if !ok {
		t.Fatalf("component not registered")
	}
	var keyed, derived, unkeyed bool
	for _, r := range d.Reads {
		switch {
		case r.Key == "cart.qty":
			keyed = true
			if r.Value != 2 {
				t.Errorf("cart.qty = %v, want 2", r.Value)
			}
		case r.Kind == "derived":
			derived = true
			if !r.HasValue || r.Value != 20 {
				t.Errorf("derived read = %+v, want value 20", r)
			}
		case r.Kind == "signal" && strings.HasPrefix(r.Key, "rx/dev_component_fwdev_test.go:"):
			// An unnamed signal is named from its creation site in fwdev.
			unkeyed = true
			if r.Ref == "" || r.Value != "x" {
				t.Errorf("automatic read = %+v, want a ref and value x", r)
			}
		}
	}
	// The memo and the watch are both owned by the page owner, so its inputs
	// are the dev-keyed signal the memo reads, the memo itself and the plain signal.
	if !keyed || !derived || !unkeyed {
		t.Errorf("Reads = %+v, want a keyed signal, a derived and an unkeyed signal read", d.Reads)
	}

	if len(d.Effects) == 0 {
		t.Fatalf("Effects empty, want the watch and the memo")
	}
	var watch devhook.ComponentEffect
	for _, e := range d.Effects {
		if e.Kind == "effect" {
			watch = e
		}
	}
	if watch.Runs != 1 {
		t.Errorf("watch Runs = %d, want 1 after the initial run", watch.Runs)
	}
	before := watch.Runs
	plain.Set("y")
	d, _ = devhook.ComponentByID(id)
	for _, e := range d.Effects {
		if e.Kind == "effect" && e.Runs != before+1 {
			t.Errorf("watch Runs = %d, want %d after one change", e.Runs, before+1)
		}
	}
}

func TestDisposedDescendantsLeaveRegistry(t *testing.T) {
	ctx, root := newComponentRoot(t)
	parent := root.NewChild()
	child := parent.NewChild()
	grand := child.NewChild()
	ids := []uint64{
		recordTestComponent(rx.WithOwner(ctx, parent), "p", "page"),
		recordTestComponent(rx.WithOwner(ctx, child), "c", "if"),
		recordTestComponent(rx.WithOwner(ctx, grand), "g", "for-row"),
	}
	parent.Dispose()
	for _, id := range ids {
		if devhook.HasComponent(id) {
			t.Errorf("component %d still registered after its ancestor was disposed", id)
		}
	}
}
