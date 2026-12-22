//go:build !js || !wasm

package h_test

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// TestWithContextClientMountAndRerender mounts a branch that reads a page value
// on the client, then hides and shows it again. The value must be there on each
// mount, so a later re-render of the branch sees it too.
func TestWithContextClientMountAndRerender(t *testing.T) {
	open := rx.New(true)
	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		page := context.WithValue(ctx, scopeKey{}, "es")
		return h.WithContext(page, h.If(open.Get, func(c context.Context) h.Node {
			return scopeProbe(c)
		}))
	})
	if got := dom.Text(); !strings.Contains(got, "es") {
		t.Fatalf("mounted text %q, want the page value es", got)
	}
	open.Set(false)
	open.Set(true)
	if got := dom.Text(); !strings.Contains(got, "es") {
		t.Fatalf("re-rendered text %q, want the page value es", got)
	}
}
