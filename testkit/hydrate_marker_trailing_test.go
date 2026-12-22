//go:build !js || !wasm

package testkit_test

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// TestHydrationOpenMarkerWithoutCloseBeforeElementIsMismatch checks a bound
// value that has an opening marker but no closing marker, followed by an
// element in the same parent. Such a value cannot be located, so hydration
// reports a mismatch and still renders the page.
func TestHydrationOpenMarkerWithoutCloseBeforeElementIsMismatch(t *testing.T) {
	a, _, _ := buildTestApp(t)
	mutated := false
	dom, warns := testkit.RoundTripHydrateMismatch(t, a, "/items/7", func(raw string) string {
		const old = `<p data-testid="email-echo"><!--$5--></p>`
		mutated = strings.Contains(raw, old)
		return strings.Replace(raw, old, `<p data-testid="email-echo"><!--$5--><b>tail</b></p>`, 1)
	})
	if !mutated {
		t.Fatal("the SSR output did not contain the bound value to mutate")
	}
	found := false
	for _, w := range warns {
		if strings.Contains(w, "missing text hydration markers") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no missing-marker mismatch warning, got %v", warns)
	}
	if !dom.ByTestID("count").Exists() {
		t.Fatal("page did not render after the mismatch")
	}
}
