//go:build !fwdev

package router

import (
	"context"
	"reflect"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
)

func identityPage(context.Context, *Context) h.Node { return h.T("page") }

func identityLayout(_ context.Context, _ *Context, outlet h.Node) h.Node { return outlet }

// TestDevWrappersReturnInputUnchanged pins that without -tags fwdev the dev
// wrappers return the very function they were given, not a wrapper around it.
func TestDevWrappersReturnInputUnchanged(t *testing.T) {
	if got := devPage("/x", nil); got != nil {
		t.Error("devPage(route, nil) != nil, want nil")
	}
	if got, want := reflect.ValueOf(devPage("/x", identityPage)).Pointer(), reflect.ValueOf(PageFunc(identityPage)).Pointer(); got != want {
		t.Errorf("devPage returned function %#x, want the page itself %#x", got, want)
	}
	if got, want := reflect.ValueOf(devLayout(identityLayout)).Pointer(), reflect.ValueOf(LayoutFunc(identityLayout)).Pointer(); got != want {
		t.Errorf("devLayout returned function %#x, want the layout itself %#x", got, want)
	}
}
