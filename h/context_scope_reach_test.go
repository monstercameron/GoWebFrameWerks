//go:build !js || !wasm

package h_test

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestWithContextNilArguments checks the two no-op inputs: a nil context returns
// the node unchanged, and a nil node stays nil.
func TestWithContextNilArguments(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)

	if got := h.WithContext(context.Background(), nil); got != nil {
		t.Fatalf("WithContext(ctx, nil) = %v, want nil", got)
	}
	plain := renderScope(t, ctx, h.Div(h.T("plain")))
	if got := renderScope(t, ctx, h.WithContext(nil, h.Div(h.T("plain")))); got != plain {
		t.Fatalf("WithContext(nil, node) rendered %q, want %q", got, plain)
	}
}

// TestWithContextReachesNestedElementsAndGroups checks that a branch inside an
// element, a fragment, a group or a deeper element still sees the page values.
func TestWithContextReachesNestedElementsAndGroups(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)
	page := context.WithValue(ctx, scopeKey{}, "es")
	open := rx.New(true)
	branch := func() h.Item {
		return h.If(open.Get, func(c context.Context) h.Node { return scopeProbe(c) })
	}

	cases := []struct {
		name string
		node h.Node
	}{
		{"element", h.Div(branch())},
		{"nested element", h.Div(h.Section(h.P(branch())))},
		{"fragment", h.Fragment(branch())},
		{"group inside element", h.Div(h.Group(branch(), h.T("|")))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			without := renderScope(t, ctx, tc.node)
			if !strings.Contains(without, "missing") {
				t.Fatalf("without WithContext the branch should not see the page value, got %s", without)
			}
			with := renderScope(t, ctx, h.WithContext(page, tc.node))
			if strings.Contains(with, "missing") || !strings.Contains(with, "es") {
				t.Fatalf("WithContext rendered %s, want the page value es in the branch", with)
			}
		})
	}
}

// TestWithContextFallsBackToRendererValue checks that a key the page does not
// hold is still read from the renderer's context.
func TestWithContextFallsBackToRendererValue(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)
	root := context.WithValue(ctx, scopeKey{}, "en")
	page := context.WithValue(context.Background(), otherKey{}, "page")
	node := h.WithContext(page, h.If(rx.New(true).Get, func(c context.Context) h.Node { return scopeProbe(c) }))
	if got := renderScope(t, root, h.Div(node)); !strings.Contains(got, "en") {
		t.Fatalf("branch rendered %s, want the renderer value en", got)
	}
}

type otherKey struct{}

// TestWithContextBranchRenderingNothing checks that a branch whose callback
// returns nil renders empty and does not break its siblings.
func TestWithContextBranchRenderingNothing(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)
	page := context.WithValue(ctx, scopeKey{}, "es")
	node := h.WithContext(page, h.Div(
		h.If(rx.New(true).Get, func(context.Context) h.Node { return nil }),
		h.If(rx.New(true).Get, func(c context.Context) h.Node { return scopeProbe(c) }),
	))
	got := renderScope(t, ctx, node)
	if !strings.Contains(got, "es") || strings.Contains(got, "missing") {
		t.Fatalf("sibling branch lost its page value: %s", got)
	}
}
