//go:build !js || !wasm

package testkit_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// A click on an element inside a submit button activates the button, so the
// owning form submits (APP-07).
func TestBugfixIssue22ClickInsideSubmitButtonSubmits(t *testing.T) {
	var submits int
	dom := testkit.Mount(t, func(context.Context) h.Node {
		return h.Form(h.TestID("f"), h.OnSubmit(func(h.Event) { submits++ }),
			h.Button(h.TestID("b"), h.Type("submit"), h.Span(h.TestID("s"), h.T("go"))))
	})
	dom.ByTestID("s").Click()
	if submits != 1 {
		t.Fatalf("submits after click inside button = %d, want 1", submits)
	}
}
