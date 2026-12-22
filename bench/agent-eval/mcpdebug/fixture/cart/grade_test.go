//go:build !js || !wasm

package cart_test

import (
	"context"
	"testing"

	"cartfix/cart"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// TestGradeBadgeTracksCart is the grader. It runs the page in the headless
// testkit, performs the user's clicks, and checks the header badge and the
// product lines. It does not inspect the source.
func TestGradeBadgeTracksCart(t *testing.T) {
	env := testkit.New(t)
	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		return cart.Page(ctx)
	})

	dom.ByTestID("add-apple").Click()
	dom.ByTestID("add-apple").Click()

	if got, want := dom.ByTestID("line-apples").Text(), "Apples: 2"; got != want {
		t.Fatalf("apples line got %q, want %q", got, want)
	}
	if got, want := dom.ByTestID("badge").Text(), "Cart (2)"; got != want {
		t.Fatalf("after two apples, badge got %q, want %q", got, want)
	}

	dom.ByTestID("add-pear").Click()

	if got, want := dom.ByTestID("line-pears").Text(), "Pears: 1"; got != want {
		t.Fatalf("pears line got %q, want %q", got, want)
	}
	if got, want := dom.ByTestID("badge").Text(), "Cart (3)"; got != want {
		t.Fatalf("after a pear, badge got %q, want %q", got, want)
	}
	env.AssertNoLeaks()
}
