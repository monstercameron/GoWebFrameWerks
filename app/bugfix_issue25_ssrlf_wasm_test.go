//go:build js && wasm

package app

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixIssue25SSRLeadingNewlineHydrates hydrates the server markup that
// bugfix_issue25_ssrlf_native_test.go asserts for each LF-sensitive element,
// and requires that hydration reports no mismatch and keeps the element.
// The markup strings below must match the native test.
func TestBugfixIssue25SSRLeadingNewlineHydrates(t *testing.T) {
	bindFoo := rx.New("\nfoo")
	tests := []struct {
		name   string
		markup string
		node   func() h.Node
	}{
		{
			name:   "pre",
			markup: "<pre>\n\nline1\nline2</pre>",
			node:   func() h.Node { return h.Pre(h.T("\nline1\nline2")) },
		},
		{
			name:   "pre only LF",
			markup: "<pre>\n\n</pre>",
			node:   func() h.Node { return h.Pre(h.T("\n")) },
		},
		{
			name:   "textarea static",
			markup: "<textarea>\n\nfoo</textarea>",
			node:   func() h.Node { return h.Textarea(h.T("\nfoo")) },
		},
		{
			name:   "textarea bound",
			markup: `<textarea data-fw="0">` + "\n\nfoo</textarea>",
			node:   func() h.Node { return h.Textarea(h.BindValue(bindFoo)) },
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var reported []error
			a := &App{onError: func(_ context.Context, err error) { reported = append(reported, err) }}
			d := newFakeDOM(t)
			ctx, _, rt := newTestWasmRuntime(t, a)
			root := d.makeDiv("ssrlf-root")
			root.Set("innerHTML", tc.markup)
			el := root.Get("firstChild")
			if err := hydrateRoot(ctx, rt, root, tc.node()); err != nil {
				t.Fatalf("hydrateRoot failed: %v", err)
			}
			if len(reported) != 0 {
				t.Fatalf("hydration reported %d error(s), first: %v, want none", len(reported), reported[0])
			}
			if got := root.Get("firstChild"); !got.Equal(el) {
				t.Fatalf("hydration replaced the %s element, want it adopted in place", tc.name)
			}
		})
	}
}
