//go:build !js || !wasm

package app

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// TestBugfixAttrParity2SSR pins the shared parity table to the SSR renderer;
// the js/wasm twin runs the same table against the client mount paths.
func TestBugfixAttrParity2SSR(t *testing.T) {
	for _, tc := range bugfixAttrParity2Cases() {
		t.Run(tc.name, func(t *testing.T) {
			out := RenderNodeSSR(context.Background(), &view.ElementNode{Tag: "animate", Items: tc.items}, nil, nil, nil)
			got, n := bugfixAttrParity2Extract(out, tc.attr)
			if (n > 0) != tc.found || n > 1 || got != tc.want {
				t.Fatalf("SSR %s = %q (count %d), want %q (found %v); html %s", tc.attr, got, n, tc.want, tc.found, out)
			}
		})
	}
}
