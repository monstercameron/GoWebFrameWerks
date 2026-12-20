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
