//go:build js && wasm

package app

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// bugfixIssue25ReadySSR renders a ul with a leading sibling (so the For is not
// the sole child and batch hydration is not used) followed by n keyed rows.
func bugfixIssue25ReadySSR(n int) string {
	var sb strings.Builder
	sb.WriteString("<ul><li>head</li><!--$0-->")
	for i := 0; i < n; i++ {
		k := fmt.Sprintf("k%d", i)
		sb.WriteString("<!--$0:K:" + k + "--><li data-r=\"1\">" + k + "</li><!--/0:K-->")
	}
	sb.WriteString("<!--/0--></ul>")
	return sb.String()
}

// bugfixIssue25ReadyHydrate hydrates n SSR rows (three chunks for 130) under a
// fresh runtime and returns the fake DOM, mount owner, runtime and a version
// signal the row list reads, so a test can force a reactive update.
func bugfixIssue25ReadyHydrate(t *testing.T, n int) (*fakeDOM, *rx.Owner, *wasmRuntime, *rx.Signal[int]) {
	t.Helper()
	d := newFakeDOM(t)
	ctx, owner, rt := newTestWasmRuntime(t, &App{})
	ver := rx.New(0)

	fn := &view.ForNode{Rows: func(tok view.TrackToken) []view.ForRow {
		_ = ver.Get(tok.(*rx.Track))
		rows := make([]view.ForRow, n)
		for i := range rows {
			k := fmt.Sprintf("k%d", i)
			rows[i] = view.ForRow{Key: k, Render: func(context.Context) view.Node {
				return h.Li(h.Data("r", "1"), h.T(k))
			}}
		}
		return rows
	}}
	root := d.makeDiv("hyd-root")
	root.Set("innerHTML", bugfixIssue25ReadySSR(n))
	node := &view.ElementNode{Tag: "ul", Items: []view.Item{
		h.Li(h.T("head")).(*view.ElementNode), fn,
	}}
	if err := hydrateRoot(ctx, rt, root, node); err != nil {
		t.Fatalf("hydrateRoot: %v", err)
	}
	return d, owner, rt, ver
}

// TestBugfixIssue25ChunkedHydrationReadyAfterChunks checks that the ready flag
// is not published while chunked For hydration still has rows without handlers
// (CL-06). Either the remaining chunks running from their timers or a reactive
// update that binds the tail synchronously releases it.
func TestBugfixIssue25ChunkedHydrationReadyAfterChunks(t *testing.T) {
	tests := []struct {
		name    string
		release func(d *fakeDOM, ver *rx.Signal[int])
	}{
		{"timers", func(d *fakeDOM, _ *rx.Signal[int]) { d.runTimers() }},
		{"reactive update", func(_ *fakeDOM, ver *rx.Signal[int]) { ver.Set(1) }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d, owner, rt, ver := bugfixIssue25ReadyHydrate(t, 130)
			acquireWasmReady(rt, owner)
			if got := d.win.Get(wasmReadyGlobal).Truthy(); got {
				t.Fatalf("ready flag after mount with pending chunks: got %v, want false", got)
			}
			tc.release(d, ver)
			if got := d.win.Get(wasmReadyGlobal).Truthy(); !got {
				t.Fatalf("ready flag after all chunks settled: got %v, want true", got)
			}
		})
	}
}
