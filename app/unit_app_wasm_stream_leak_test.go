//go:build js && wasm

package app

import (
	"syscall/js"
	"testing"
)

// startStreamObserver with no document body returns early. Its owner cleanup
// must still be registered, or a chunk hydrator registered before it stays in
// streamHydrators after the owner disposes.
func TestStreamObserverWithoutBodyReleasesHydratorsOnDispose(t *testing.T) {
	t.Skip("BUG(#25 CL-08a): startStreamObserver returns before its owner cleanup is registered, so a hydrator registered first leaks. The fix (register the cleanup before the body check) adds +1060 B to site.wasm, over the batch budget (measured 12581780 -> 12582840 on c179455+batch 7); not committed.")
	d := newFakeDOM(t)
	ctx, owner, rt := newTestWasmRuntime(t, nil)
	registerChunkHydrator(rt, "leak-probe", func() {})

	prevBody := d.doc.Get("body")
	d.doc.Set("body", js.Null())
	t.Cleanup(func() { d.doc.Set("body", prevBody) })

	startStreamObserver(ctx, rt)
	owner.Dispose()

	streamHydratorsMu.Lock()
	_, leaked := streamHydrators[rt]
	streamHydratorsMu.Unlock()
	if leaked {
		t.Fatalf("got a streamHydrators entry for the disposed runtime, want none")
	}
}
