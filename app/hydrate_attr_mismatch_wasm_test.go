//go:build js && wasm

package app

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// The server renders bound attributes, and the first hydration pass must patch
// any value that differs from the client value. Before the fix the first pass
// only recorded the client value, so a mismatch stayed in the DOM until the
// binding changed again. Text bindings already patch on the first pass.
func TestHydrateBindAttrPatchesServerMismatch(t *testing.T) {
	env := installFakeBrowserDOM(t)
	el := env.newNode(1, "div", "").setAttr("data-theme", "a")
	target := &lazyHydrateElem{el: el.jsVal}

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	items := &hydrateElemItems{dynAttrs: []view.DynamicAttr{{
		Name: "data-theme",
		Eval: func(view.TrackToken) string { return "b" },
	}}}
	bindElemDynProperties(ctx, owner, &wasmRuntime{}, nil, target, items, true)

	if got := el.attrs["data-theme"]; got != "b" {
		t.Fatalf("data-theme after first hydration pass = %q, want %q", got, "b")
	}
}

// A boolean attribute rendered by the server must follow the client state on
// the first hydration pass, in both directions.
func TestHydrateBindBoolAttrPatchesServerMismatch(t *testing.T) {
	tests := []struct {
		name         string
		serverHas    bool
		clientOn     bool
		wantHasAfter bool
	}{
		{name: "server on client off removes attribute", serverHas: true, clientOn: false, wantHasAfter: false},
		{name: "server off client on adds attribute", serverHas: false, clientOn: true, wantHasAfter: true},
		{name: "matching state is left as rendered", serverHas: true, clientOn: true, wantHasAfter: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := installFakeBrowserDOM(t)
			el := env.newNode(1, "div", "")
			if tc.serverHas {
				el.setAttr("data-flag", "")
			}
			target := &lazyHydrateElem{el: el.jsVal}

			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			items := &hydrateElemItems{dynBools: []view.DynamicBoolAttr{{
				Name: "data-flag",
				Eval: func(view.TrackToken) bool { return tc.clientOn },
			}}}
			bindElemDynProperties(ctx, owner, &wasmRuntime{}, nil, target, items, true)

			_, has := el.attrs["data-flag"]
			if has != tc.wantHasAfter {
				t.Fatalf("data-flag present after first hydration pass = %t, want %t", has, tc.wantHasAfter)
			}
		})
	}
}
