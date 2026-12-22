//go:build !js || !wasm

package testkit_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// TestPortalContentLeavesWithItsOwner guards issue 232: like the client, testkit takes the content
// of an h.Portal away with the part that drew it, and nothing else in the target.
func TestPortalContentLeavesWithItsOwner(t *testing.T) {
	first, second := rx.New(true), rx.New(false)
	var ctx context.Context
	portal := func(text string) func(context.Context) h.Node {
		return func(context.Context) h.Node {
			return h.Portal("#modal-root", func(context.Context) h.Node { return h.P(h.T(text)) })
		}
	}
	dom := testkit.Mount(t, func(c context.Context) h.Node {
		ctx = c
		return h.Main(
			h.Div(h.ID("modal-root"), h.T("root:")),
			h.If(first.Get, portal("first")),
			h.If(second.Get, portal("second")),
		)
	})
	show := func(a, b bool) {
		rx.Batch(ctx, func() { first.Set(a); second.Set(b) })
		dom.Flush()
	}
	for _, step := range []struct {
		first, second bool
		want          string
	}{
		{true, false, "root:first"},
		{true, true, "root:firstsecond"},
		{false, true, "root:second"},
		{false, false, "root:"},
		{true, false, "root:first"},
	} {
		show(step.first, step.second)
		if got := dom.QueryAll("#modal-root")[0].Text(); got != step.want {
			t.Errorf("first=%t second=%t: got %q, want %q", step.first, step.second, got, step.want)
		}
	}
}
