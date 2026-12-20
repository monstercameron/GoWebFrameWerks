//go:build !js || !wasm

package app

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestBugfixIssue28BindEmptyAttrSSR(t *testing.T) {
	tree := h.Img(h.BindEmptyAttr("alt", func(*rx.Track) string { return "" }))
	got := RenderNodeSSR(context.Background(), tree, nil, nil, nil)
	if got != `<img alt="" data-fw="0">` {
		t.Fatalf("got %q, want `<img alt=\"\" data-fw=\"0\">`", got)
	}
}
