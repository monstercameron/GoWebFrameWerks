//go:build js && wasm

package app

import (
	"testing"
)

// Issue #25 CL-08: a chunk hydrator whose template never arrives is released
// when the stream ends, not only when the owner is disposed.
func TestBugfixIssue25StreamEndReleasesOrphanHydrator(t *testing.T) {
	d := newFakeDOM(t)
	ctx, _, rt := newTestWasmRuntime(t, nil)

	d.installMutationObserver()
	registerChunkHydrator(rt, "orphan", func() { t.Fatal("orphan hydrator should never run") })

	d.doc.Set("readyState", "loading")
	startStreamObserver(ctx, rt)

	// The stream ends with no template and no suspense placeholder left, and the
	// observer is woken by a mutation that adds nothing.
	d.doc.Set("readyState", "complete")
	d.fireMutation(0)

	if len(rt.chunkHydrators) != 0 {
		t.Fatalf("got %d chunk hydrators after the stream ended, want none", len(rt.chunkHydrators))
	}
}
