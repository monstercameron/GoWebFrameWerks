//go:build !js || !wasm

package testkit_test

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// The client recovers a panicking event handler and reports it to the
// enclosing owner (app/events_wasm.go:562-581 execUserHandler and
// handleRecoveredPanic), so an h.ErrorBoundary renders its fallback.
func TestBugfixIssue22HandlerPanicRoutesToErrorBoundary(t *testing.T) {
	dom := testkit.Mount(t, func(context.Context) h.Node {
		return h.ErrorBoundary(
			func(err error, _ func()) h.Node {
				return h.P(h.TestID("fallback"), h.T("fallback: "+err.Error()))
			},
			func(context.Context) h.Node {
				return h.Button(h.TestID("boom"), h.Click(func() { panic("click boom") }))
			},
		)
	})

	dom.ByTestID("boom").Click()

	if !dom.ByTestID("fallback").Exists() {
		t.Fatalf("fallback after handler panic: fallback not rendered, HTML = %q", dom.HTML())
	}
	if got := dom.ByTestID("fallback").Text(); !strings.Contains(got, "click boom") {
		t.Errorf("fallback text got %q, want it to contain %q", got, "click boom")
	}
	if dom.ByTestID("boom").Exists() {
		t.Errorf("button still mounted after boundary caught the panic")
	}
}

// With no boundary above the handler the panic is not handled, so it must
// still escape Click to the test (the client would only report it).
func TestBugfixIssue22HandlerPanicWithoutBoundaryEscapes(t *testing.T) {
	dom := testkit.Mount(t, func(context.Context) h.Node {
		return h.Button(h.TestID("boom"), h.Click(func() { panic("click boom") }))
	})

	var got any
	func() {
		defer func() { got = recover() }()
		dom.ByTestID("boom").Click()
	}()
	if got != "click boom" {
		t.Errorf("unhandled handler panic got %v, want %q", got, "click boom")
	}
}
