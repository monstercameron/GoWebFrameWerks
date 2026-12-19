//go:build js && wasm

package app

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixIssue25SoleForRollbackDisposesRows mounts a section whose sole child
// is a For whose first row is fast-mountable and whose second row is not, so the
// inline sole-child fast path rolls back to the eager path. The row owners made
// by the abandoned speculative attempt must be disposed (APP-12 lifetime claim).
// It also records Render calls per row: the speculative attempt re-renders rows
// on the eager fallback, which is by design under the Render purity contract
// checked by StrictModeProbe; see the APP-12 verdict in the report.
func TestBugfixIssue25SoleForRollbackDisposesRows(t *testing.T) {
	m, rt := bugfixAppDOMSetup(t, false)
	const rows = 3
	first := make([]*rx.Owner, rows)
	renders := make([]int, rows)
	node := &view.ElementNode{Tag: "section", Items: []view.Item{&view.ForNode{
		Rows: func(view.TrackToken) []view.ForRow {
			out := make([]view.ForRow, rows)
			for i := range out {
				out[i] = view.ForRow{
					Key: string(rune('a' + i)),
					Render: func(rc context.Context) view.Node {
						renders[i]++
						if o, ok := rx.OwnerFromContext(rc); ok && first[i] == nil {
							first[i] = o
						}
						if i == 1 {
							return &view.FragmentNode{Items: []view.Item{h.Li(h.T("x")), h.Li(h.T("y"))}}
						}
						return h.Li(h.T("z"))
					},
				}
			}
			return out
		},
	}}}
	bugfixAppDOMMount(t, m, rt, node)
	for i := range first {
		if first[i] == nil {
			t.Fatalf("row %d: no owner captured, Render calls %v", i, renders)
		}
	}
	for _, i := range []int{0, 1} {
		if !first[i].Disposed() {
			t.Errorf("speculative row %d owner: Disposed() got false, want true", i)
		}
	}
}
