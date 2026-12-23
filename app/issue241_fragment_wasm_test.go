//go:build js && wasm

package app

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// Issue #241: a document listener needs no element, so a fragment attaches it,
// also when the shortcut has a delay and needs an owner for its timers.
func TestIssue241FragmentAttachesDocumentListeners(t *testing.T) {
	d := newFakeDOM(t)
	ctx, _, rt := newTestWasmRuntime(t, nil)
	attached := 0
	gh := func() h.Item {
		it, ok := h.OnDocument("keydown", func(h.Event) {}).(view.GlobalEventHandler)
		if !ok {
			t.Fatal("OnDocument is not a view.GlobalEventHandler")
		}
		it.OnAttach = func(c context.Context) {
			if c == nil {
				t.Error("OnAttach got no context")
			}
			attached++
		}
		return it
	}
	parent := d.makeDiv("issue241")
	tree := h.Div(h.Fragment(gh(), h.Fragment(h.Group(gh())), h.P(h.T("content"))))
	if _, err := mountRootNode(ctx, rt, parent, tree); err != nil {
		t.Fatalf("mountRootNode: %v", err)
	}
	if attached != 2 {
		t.Fatalf("attached listeners got %d, want 2", attached)
	}
	if got := parent.Get("textContent").String(); got != "content" {
		t.Fatalf("content got %q, want %q", got, "content")
	}
}
