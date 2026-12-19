//go:build js && wasm

package app

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// TestBugfixIssue25StaticCacheRunsHeadDirectivePerRow mounts a keyed For whose
// rows all return the same element carrying a head directive. The head directive
// registers per-instance work (CL-09), so every row must run it; a cached static
// subtree must not skip it for rows 2..n.
func TestBugfixIssue25StaticCacheRunsHeadDirectivePerRow(t *testing.T) {
	m, rt := bugfixAppDOMSetup(t, false)
	const rows = 4
	evals := 0
	shared := h.Li(h.T("x")).(*view.ElementNode)
	shared.Items = append(shared.Items, view.HeadDirective{
		Kind: "bindTitle",
		Eval: func(view.TrackToken) string {
			evals++
			return "t"
		},
	})
	node := &view.ElementNode{Tag: "ul", Items: []view.Item{&view.ForNode{
		Rows: func(view.TrackToken) []view.ForRow {
			out := make([]view.ForRow, rows)
			for i := range out {
				out[i] = view.ForRow{
					Key:    string(rune('a' + i)),
					Render: func(context.Context) view.Node { return shared },
				}
			}
			return out
		},
	}}}
	bugfixAppDOMMount(t, m, rt, node)
	if evals != rows {
		t.Fatalf("head directive evaluations: got %d, want %d (one per row)", evals, rows)
	}
}
