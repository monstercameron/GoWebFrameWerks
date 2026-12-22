//go:build production

package h_test

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func TestIFrameProductionRendersNothingWhenInvalid(t *testing.T) {
	good := h.IFrameOpts{
		Src:     "https://www.youtube-nocookie.com/embed/x",
		Origins: []string{"https://www.youtube-nocookie.com"},
		Title:   "Me at the zoo",
	}
	if _, ok := h.IFrame(good).(*view.ElementNode); !ok {
		t.Fatalf("valid IFrame did not render an element in production")
	}
	bad := []h.IFrameOpts{
		{Src: "https://evil.com/x", Origins: []string{"https://good.com"}, Title: "t"},
		{Src: "https://www.youtube-nocookie.com/embed/x", Origins: []string{"https://www.youtube-nocookie.com"}, Title: ""},
		{Src: "https://www.youtube-nocookie.com/embed/x", Origins: []string{"https://www.youtube-nocookie.com"}, Title: "t", Sandbox: []string{"allow-nothing"}},
	}
	for i, opts := range bad {
		if _, ok := h.IFrame(opts).(view.NoneNode); !ok {
			t.Fatalf("case %d: invalid IFrame did not render None in production", i)
		}
	}
	// A conflicting src item is not blocked by h.Attr, so IFrame refuses it and
	// production renders nothing.
	if _, ok := h.IFrame(good, h.Attr("src", "https://evil.com/x")).(view.NoneNode); !ok {
		t.Fatalf("conflicting src item rendered a frame in production")
	}
}
