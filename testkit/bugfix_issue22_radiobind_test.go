//go:build !js || !wasm

package testkit_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// A browser unchecks the sibling radios of a selected radio. The bound signal of each
// sibling follows the DOM: selecting b writes false through a's binding (#22). Check on a
// radio does the same.
func TestBugfixIssue22RadioSiblingBoundSignalFollowsDOM(t *testing.T) {
	t.Run("click", func(t *testing.T) {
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
		if sa.Peek() {
			t.Fatalf("sibling radio signal: sa = %v, want false (DOM unchecked radio a)", sa.Peek())
		}
	})

	t.Run("check", func(t *testing.T) {
		sa := rx.New(true)
		sb := rx.New(false)
		dom := testkit.Mount(t, func(context.Context) h.Node {
			return h.Div(
				h.Input(h.TestID("a"), h.Type("radio"), h.Name("g"), h.BindChecked(sa)),
				h.Input(h.TestID("b"), h.Type("radio"), h.Name("g"), h.BindChecked(sb)),
			)
		})

		dom.ByTestID("b").Check(true)

		if sa.Peek() || !sb.Peek() {
			t.Fatalf("signals after Check(true) on b: sa = %v, sb = %v, want false/true", sa.Peek(), sb.Peek())
		}
	})
}
