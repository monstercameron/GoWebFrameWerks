//go:build production

package h_test

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

func TestRawFragmentProductionRendersNothingWhenRejected(t *testing.T) {
	if _, ok := h.RawFragment(sanitize.TrustedHTML("<p>ok</p>")).(view.RawHTMLNode); !ok {
		t.Fatal("valid fragment did not render in production")
	}
	if _, ok := h.RawFragment(sanitize.TrustedHTML("<p>open")).(view.NoneNode); !ok {
		t.Fatal("rejected fragment did not render None in production")
	}
}
