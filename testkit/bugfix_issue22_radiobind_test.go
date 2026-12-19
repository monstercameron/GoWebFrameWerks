//go:build !js || !wasm

package testkit_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// The browser unchecks the sibling radios of a clicked radio without firing
// change on them, and the client's checked binding writes only on its own
// element's change event (app/dom_fast_wasm.go bindCheckedDirect). So a
// sibling's bound signal keeps its value after the click: the client has this
// gap, and testkit matches it rather than writing sibling signals. This test
// pins the matched behaviour; if the client starts writing siblings, update it.
func TestBugfixIssue22RadioSiblingBoundSignalIsNotWritten(t *testing.T) {
	sa := rx.New(true)
	sb := rx.New(false)
	dom := testkit.Mount(t, func(context.Context) h.Node {
		return h.Div(
			h.Input(h.TestID("a"), h.Type("radio"), h.Name("g"), h.BindChecked(sa)),
			h.Input(h.TestID("b"), h.Type("radio"), h.Name("g"), h.BindChecked(sb)),
		)
	})

	dom.ByTestID("b").Click()

	if dom.ByTestID("a").Checked() || !dom.ByTestID("b").Checked() {
		t.Fatalf("radio DOM state after click: a.Checked = %v, b.Checked = %v, want false/true",
			dom.ByTestID("a").Checked(), dom.ByTestID("b").Checked())
	}
	if !sb.Peek() {
		t.Fatalf("clicked radio signal: sb = %v, want true", sb.Peek())
	}
	if !sa.Peek() {
		t.Fatalf("sibling radio signal: sa = %v, want true (client does not write siblings)", sa.Peek())
	}
}
