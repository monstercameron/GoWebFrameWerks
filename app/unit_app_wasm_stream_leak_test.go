//go:build js && wasm

package app

import (
	"syscall/js"
	"testing"
)

// startStreamObserver with no document body returns early. Its owner cleanup
// must still be registered, or a chunk hydrator registered before it stays in
// the runtime after the owner disposes.
func TestStreamObserverWithoutBodyReleasesHydratorsOnDispose(t *testing.T) {
	d := newFakeDOM(t)
	ctx, owner, rt := newTestWasmRuntime(t, nil)
	registerChunkHydrator(rt, "leak-probe", func() {})

	prevBody := d.doc.Get("body")
	d.doc.Set("body", js.Null())
	t.Cleanup(func() { d.doc.Set("body", prevBody) })

	startStreamObserver(ctx, rt)
	owner.Dispose()

	if len(rt.chunkHydrators) != 0 {
		t.Fatalf("got %d chunk hydrators for the disposed runtime, want none", len(rt.chunkHydrators))
	}
}

// A streamed node with nothing after it may be only partly parsed while the
// document loads, so it is not used until a sibling follows or loading ends.
func TestStreamNodeParsedWaitsForTheParser(t *testing.T) {
	d := newFakeDOM(t)
	_, _, rt := newTestWasmRuntime(t, nil)
	body := d.doc.Get("body")
	prev := d.doc.Get("readyState")
	t.Cleanup(func() { d.doc.Set("readyState", prev) })
	d.doc.Set("readyState", "loading")

	script := d.doc.Call("createElement", "script")
	script.Call("setAttribute", "data-fw-res", "k")
	script.Set("textContent", `{"half":`)
	body.Call("appendChild", script)
	if applyStreamScriptNode(rt, script) {
		t.Fatal("a script that is still being parsed was applied")
	}
	if script.Get("parentNode").IsNull() {
		t.Fatal("a script that is still being parsed was removed")
	}
	body.Call("appendChild", d.doc.Call("createComment", ""))
	if !streamNodeParsed(rt, script) {
		t.Error("a script with a node after it still counts as incomplete")
	}

	last := d.doc.Call("createElement", "template")
	body.Call("appendChild", last)
	if streamNodeParsed(rt, last) {
		t.Error("the last node counts as complete while the document loads")
	}
	d.doc.Set("readyState", "interactive")
	if !streamNodeParsed(rt, last) {
		t.Error("the last node counts as incomplete after the document was parsed")
	}
}
