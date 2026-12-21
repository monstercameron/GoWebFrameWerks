//go:build js && wasm

package app

import (
	"context"
	"strconv"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/devcomp"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestMountHoistedRowsCarryTheirOwnOwner pins that rows returning one hoisted
// node each get their own data-fw-owner. A page writes the ID into the node
// itself, so the pointer-keyed static HTML cache must not replay one row's ID.
func TestMountHoistedRowsCarryTheirOwnOwner(t *testing.T) {
	d := newFakeDOM(t)
	a := &App{onError: func(_ context.Context, err error) { t.Errorf("mount reported %v", err) }}
	ctx, _, rt := newTestWasmRuntime(t, a)

	hoisted := h.Li(h.T("row"))
	keys := make([]int, 10)
	for i := range keys {
		keys[i] = i
	}
	list := rx.NewKeyedList(keys, func(k int) int { return k })
	rows := h.For(list, func(context.Context, rx.Read[int], rx.Read[int]) h.Node { return hoisted })

	root := d.makeDiv("hoisted-root")
	if _, err := mountNode(ctx, rt, root, js.Undefined(), h.Ul(rows)); err != nil {
		t.Fatalf("mountNode() error = %v, want nil", err)
	}

	items := root.Get("children").Index(0).Get("children")
	if got := items.Get("length").Int(); got != len(keys) {
		t.Fatalf("rows = %d, want %d", got, len(keys))
	}
	seen := map[string]bool{}
	for i := range keys {
		attr := items.Index(i).Call("getAttribute", devcomp.OwnerAttr)
		if !devhook.Enabled {
			if !attr.IsNull() {
				t.Errorf("row %d has %s outside fwdev", i, devcomp.OwnerAttr)
			}
			continue
		}
		if attr.IsNull() {
			t.Fatalf("row %s has no %s", strconv.Itoa(i), devcomp.OwnerAttr)
		}
		if seen[attr.String()] {
			t.Errorf("row %d repeats owner %s", i, attr.String())
		}
		seen[attr.String()] = true
	}
}
