//go:build !js || !wasm

package h_test

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
)

var checkSymbol = h.NewSVGSymbol("icon-check", "0 0 24 24",
	h.Path(h.Attr("d", "M4 12l5 5L20 6"), h.Attr("fill", "currentColor")))

func TestSVGSymbolMarkup(t *testing.T) {
	const use = `<use href="#icon-check"></use></svg>`
	for _, tc := range []struct {
		name string
		node h.Node
		want string
	}{
		{"sprite, duplicate symbol once", h.SVGSprite([]h.SVGSymbol{checkSymbol, checkSymbol}),
			`<svg aria-hidden="true" focusable="false" width="0" height="0" display="none">` +
				`<symbol id="icon-check" viewBox="0 0 24 24"><path d="M4 12l5 5L20 6" fill="currentColor"></path></symbol></svg>`},
		{"decorative use", checkSymbol.Use(),
			`<svg aria-hidden="true" focusable="false" width="1em" height="1em">` + use},
		{"labelled use", checkSymbol.UseLabelled("Done"),
			`<svg role="img" aria-label="Done" focusable="false" width="1em" height="1em">` + use},
		{"blank label is decorative", checkSymbol.UseLabelled("  "),
			`<svg aria-hidden="true" focusable="false" width="1em" height="1em">` + use},
		{"size given by caller", checkSymbol.Use(h.Attr("width", "32"), h.Attr("Height", "32")),
			`<svg aria-hidden="true" focusable="false" width="32" Height="32">` + use},
	} {
		if got := renderSSR(t, tc.node); got != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", tc.name, got, tc.want)
		}
	}
	if checkSymbol.ID() != "icon-check" {
		t.Errorf("ID() = %q, want icon-check", checkSymbol.ID())
	}
}

func TestSVGSymbolRejectsUnsafeID(t *testing.T) {
	for _, id := range []string{"", "1x", "a b", `a"><script>`, "a#b", "é"} {
		func() {
			defer func() {
				r := recover()
				if r != nil && !strings.Contains(r.(error).Error(), "FW-SEC-UNSAFE-ATTR") {
					t.Errorf("id %q panicked with %v", id, r)
				}
			}()
			s := h.NewSVGSymbol(id, "")
			// Only a production build gets here.
			if got := renderSSR(t, s.Use()); got != "" || s.ID() != "" {
				t.Errorf("id %q renders %q with id %q, want nothing", id, got, s.ID())
			}
		}()
	}
}
