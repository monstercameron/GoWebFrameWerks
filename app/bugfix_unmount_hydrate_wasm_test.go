//go:build js && wasm

package app

import (
	"context"
	"slices"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// bugfixUnmountRec counts runs of an OnUnmount hook and keeps the element it
// received, so a test can check that a hydrated hook got the adopted node.
type bugfixUnmountRec struct {
	runs int
	el   js.Value
}

// span returns the element under test: a span with a data-u marker whose
// OnUnmount hook records into r.
func (r *bugfixUnmountRec) span() view.Node {
	return h.Span(h.Data("u", "1"), h.OnUnmount(func(el *h.ElRef) {
		r.runs++
		if v, ok := el.JS(); ok {
			r.el = v
		}
	}), h.T("x"))
}

// TestBugfixUnmountHookHydratedAndMounted checks that h.OnUnmount fires exactly
// once for an element adopted by SSR hydration, and for the same element
// mounted by the client, both when its h.If branch is removed and when the
// owner that mounted it is disposed. Hydration used to drop UnmountHook items,
// so adopted elements never ran their hook.
func TestBugfixUnmountHookHydratedAndMounted(t *testing.T) {
	t.Run("hydrated/owner_dispose", func(t *testing.T) {
		d := newFakeDOM(t)
		ctx, _, rt := newTestWasmRuntime(t, &App{})
		var r bugfixUnmountRec
		root := d.makeDiv("hyd-unmount-owner")
		root.Set("innerHTML", `<span data-fw="0" data-u="1">x</span>`)
		before := root.Get("firstChild")
		subCtx, subOwner := rx.NewRootContext(ctx)
		if err := hydrateRoot(subCtx, rt, root, r.span()); err != nil {
			t.Fatalf("hydrateRoot: %v", err)
		}
		if r.runs != 0 {
			t.Fatalf("runs before dispose got %d, want 0", r.runs)
		}
		subOwner.Dispose()
		subOwner.Dispose()
		if r.runs != 1 {
			t.Fatalf("runs after dispose got %d, want 1", r.runs)
		}
		if !r.el.Equal(before) {
			t.Fatalf("hook element is not the server-rendered node")
		}
	})

	t.Run("hydrated/if_branch_removal", func(t *testing.T) {
		d := newFakeDOM(t)
		ctx, _, rt := newTestWasmRuntime(t, &App{})
		var r bugfixUnmountRec
		show := rx.New(true)
		node := h.If(func(tr *rx.Track) bool { return show.Get(tr) }, func(context.Context) h.Node {
			return r.span()
		})
		root := d.makeDiv("hyd-unmount-if")
		root.Set("innerHTML", `<!--$0--><span data-fw="0.0" data-u="1">x</span><!--/0-->`)
		before := root.Get("firstChild").Get("nextSibling")
		if err := hydrateRoot(ctx, rt, root, node); err != nil {
			t.Fatalf("hydrateRoot: %v", err)
		}
		if r.runs != 0 {
			t.Fatalf("runs before removal got %d, want 0", r.runs)
		}
		show.Set(false)
		if r.runs != 1 {
			t.Fatalf("runs after branch removal got %d, want 1", r.runs)
		}
		if !r.el.Equal(before) {
			t.Fatalf("hook element is not the server-rendered node")
		}
		show.Set(true)
		show.Set(false)
		if r.runs != 2 {
			t.Fatalf("runs after second removal got %d, want 2", r.runs)
		}
	})

	t.Run("mounted/owner_dispose", func(t *testing.T) {
		d := newFakeDOM(t)
		ctx, _, rt := newTestWasmRuntime(t, &App{})
		var r bugfixUnmountRec
		parent := d.makeDiv("mnt-unmount-owner")
		subCtx, subOwner := rx.NewRootContext(ctx)
		if _, err := mountRootNode(subCtx, rt, parent, r.span()); err != nil {
			t.Fatalf("mountRootNode: %v", err)
		}
		subOwner.Dispose()
		subOwner.Dispose()
		if r.runs != 1 {
			t.Fatalf("runs after dispose got %d, want 1", r.runs)
		}
	})

	t.Run("mounted/if_branch_removal", func(t *testing.T) {
		d := newFakeDOM(t)
		ctx, _, rt := newTestWasmRuntime(t, &App{})
		var r bugfixUnmountRec
		show := rx.New(true)
		node := h.If(func(tr *rx.Track) bool { return show.Get(tr) }, func(context.Context) h.Node {
			return r.span()
		})
		parent := d.makeDiv("mnt-unmount-if")
		subCtx, subOwner := rx.NewRootContext(ctx)
		if _, err := mountRootNode(subCtx, rt, parent, node); err != nil {
			t.Fatalf("mountRootNode: %v", err)
		}
		if r.runs != 0 {
			t.Fatalf("runs before removal got %d, want 0", r.runs)
		}
		show.Set(false)
		if r.runs != 1 {
			t.Fatalf("runs after branch removal got %d, want 1", r.runs)
		}
		subOwner.Dispose()
		if r.runs != 1 {
			t.Fatalf("runs after dispose got %d, want 1 (no second run)", r.runs)
		}
	})
}

// TestBugfixUnmountHookHydratedKeyedRows checks the keyed h.For path: rows
// adopted by hydration run their OnUnmount hook once when the row is removed
// and once for each remaining row when the list owner is disposed.
func TestBugfixUnmountHookHydratedKeyedRows(t *testing.T) {
	d := newFakeDOM(t)
	ctx, _, rt := newTestWasmRuntime(t, &App{})
	keys := rx.NewEqual([]string{"a", "b", "c"}, slices.Equal[[]string])
	counts := map[string]int{}
	fn := &view.ForNode{Rows: func(tok view.TrackToken) []view.ForRow {
		var rows []view.ForRow
		for _, k := range keys.Get(tok.(*rx.Track)) {
			rows = append(rows, view.ForRow{Key: k, Render: func(context.Context) view.Node {
				return h.Li(h.Data("r", "1"), h.OnUnmount(func(*h.ElRef) { counts[k]++ }), h.T(k))
			}})
		}
		return rows
	}}
	root := d.makeDiv("hyd-unmount-rows")
	root.Set("innerHTML", `<ul><!--$0--><!--$0:K:a--><li data-r="1">a</li><!--/0:K-->`+
		`<!--$0:K:b--><li data-r="1">b</li><!--/0:K--><!--$0:K:c--><li data-r="1">c</li><!--/0:K--><!--/0--></ul>`)
	if err := hydrateRoot(ctx, rt, root, &view.ElementNode{Tag: "ul", Items: []view.Item{fn}}); err != nil {
		t.Fatalf("hydrateRoot: %v", err)
	}
	keys.Set([]string{"a", "c"})
	if counts["b"] != 1 || counts["a"] != 0 || counts["c"] != 0 {
		t.Fatalf("counts after removing b got %v, want b=1 only", counts)
	}
	keys.Set([]string{"a", "c"})
	if counts["b"] != 1 {
		t.Fatalf("b count after no-op update got %d, want 1", counts["b"])
	}
}
