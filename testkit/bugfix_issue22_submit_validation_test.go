//go:build !js || !wasm

package testkit_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// TestEl.Submit runs constraint validation as requestSubmit does (#22): an invalid form
// does not submit, and it reports the invalid control.
func TestBugfixIssue22SubmitRunsConstraintValidation(t *testing.T) {
	tests := []struct {
		name        string
		value       string
		wantSubmit  int
		wantInvalid int
	}{
		{name: "required empty does not submit", value: "", wantSubmit: 0, wantInvalid: 1},
		{name: "required filled submits", value: "ada", wantSubmit: 1, wantInvalid: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var submits, invalids int
			dom := testkit.Mount(t, func(context.Context) h.Node {
				return h.Form(h.TestID("f"), h.OnSubmit(func(h.Event) { submits++ }),
					h.Input(h.TestID("name"), h.Required(true), h.OnInvalid(func(h.Event) { invalids++ })),
				)
			})
			if tc.value != "" {
				dom.ByTestID("name").Input(tc.value)
			}
			dom.ByTestID("name").Submit()
			if submits != tc.wantSubmit || invalids != tc.wantInvalid {
				t.Fatalf("submits = %d, invalids = %d, want %d, %d", submits, invalids, tc.wantSubmit, tc.wantInvalid)
			}
		})
	}
}
