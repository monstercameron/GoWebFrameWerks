//go:build js && wasm

package app

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixIssue28BindEmptyAttrClient pins issue #28 H-09 on the client: an
// h.BindEmptyAttr attribute stays present with an empty value after mount and
// after a reactive update, while h.BindAttr keeps removing it.
func TestBugfixIssue28BindEmptyAttrClient(t *testing.T) {
	tests := []struct {
		name        string
		empty       bool
		wantPresent bool
	}{
		{name: "BindEmptyAttr keeps alt", empty: true, wantPresent: true},
		{name: "BindAttr removes alt", empty: false, wantPresent: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := newFakeDOM(t)
			ctx, _, rt := newTestWasmRuntime(t, nil)
			alt := rx.New("photo")
			bind := h.BindAttr
			if tc.empty {
				bind = h.BindEmptyAttr
			}
			parent := d.makeDiv("issue28-bindempty-" + tc.name)
			if _, err := mountRootNode(ctx, rt, parent, h.Img(bind("alt", alt.Get))); err != nil {
				t.Fatalf("mountRootNode: %v", err)
			}
			el := parent.Get("firstChild")
			if got := jsString(el.Call("getAttribute", "alt")); got != "photo" {
				t.Fatalf("initial alt got %q, want %q", got, "photo")
			}
			alt.Set("")
			rt.flushDOMOps()
			if got := el.Call("hasAttribute", "alt").Bool(); got != tc.wantPresent {
				t.Fatalf("after empty update hasAttribute(alt) got %v, want %v", got, tc.wantPresent)
			}
		})
	}
}
