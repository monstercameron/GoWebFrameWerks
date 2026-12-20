//go:build js && wasm

package app

import (
	"syscall/js"
	"testing"
)

// TestBugfixIssue25TrustedTypesStateIsPerRuntime checks that the Trusted Types
// policy cache belongs to each runtime. Two runtimes on one page share the
// window.__FW_TT__ policy, but neither may inherit the other's cached policy
// or innerHTML setter from a package-level variable.
func TestBugfixIssue25TrustedTypesStateIsPerRuntime(t *testing.T) {
	m := installMockDOM(t, false)
	g := js.Global()
	win := g.Get("window")
	tt := g.Get("Object").New()
	policy := g.Get("Object").New()
	creates := 0
	tt.Set("createPolicy", m.addFunc(func(_ js.Value, _ []js.Value) any {
		creates++
		return policy
	}))
	win.Set("trustedTypes", tt)
	t.Cleanup(func() {
		win.Set("trustedTypes", js.Undefined())
		win.Set(fwTTSlot, js.Undefined())
	})

	first := &jsGlobals{}
	second := &jsGlobals{}
	if got := fwTrustedHTMLPolicy(first); !got.Equal(policy) {
		t.Fatalf("first runtime policy got %v, want the created policy", got)
	}
	if !second.ttPolicy.IsUndefined() {
		t.Fatalf("policy cached on the first runtime leaked into the second")
	}
	if got := fwTrustedHTMLPolicy(second); !got.Equal(policy) || creates != 1 {
		t.Fatalf("second runtime policy got %v (creates=%d), want the shared policy once", got, creates)
	}
	if first.ttPolicy.IsUndefined() || second.ttPolicy.IsUndefined() {
		t.Fatalf("each runtime must cache its own policy reference")
	}
}
