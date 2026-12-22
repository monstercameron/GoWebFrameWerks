//go:build !js || !wasm

package h_test

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type scopeKey struct{}

// scopeProbe renders the value of scopeKey as text, or "missing".
func scopeProbe(ctx context.Context) h.Node {
	v, ok := ctx.Value(scopeKey{}).(string)
	if !ok {
		return h.T("missing")
	}
	return h.T(v)
}

func renderScope(t *testing.T, ctx context.Context, n h.Node) string {
	t.Helper()
	return app.RenderNodeSSR(ctx, n, css.NewSink(), nil, nil)
}

func TestWithContextReachesControlBranches(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)
	page := context.WithValue(ctx, scopeKey{}, "es")

	open := rx.New(true)
	key := rx.New("a")
	sw := rx.New(1)
	list := rx.NewKeyedList([]int{1, 2}, func(v int) int { return v })

	cases := []struct {
		name  string
		build func(ctx context.Context) h.Node
	}{
		{"If", func(context.Context) h.Node {
			return h.If(open.Get, func(c context.Context) h.Node { return scopeProbe(c) })
		}},
		{"IfElse otherwise", func(context.Context) h.Node {
			return h.IfElse(func(*rx.Track) bool { return false }, nil, func(c context.Context) h.Node { return scopeProbe(c) })
		}},
		{"Key", func(context.Context) h.Node {
			return h.Key(key.Get, func(c context.Context, _ string) h.Node { return scopeProbe(c) })
		}},
		{"Switch", func(context.Context) h.Node {
			return h.Switch(sw.Get, h.Case(1, func(c context.Context) h.Node { return scopeProbe(c) }))
		}},
		{"For", func(context.Context) h.Node {
			return h.For(list, func(c context.Context, _ rx.Read[int], _ rx.Read[int]) h.Node { return scopeProbe(c) })
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			without := renderScope(t, ctx, h.Div(tc.build(page)))
			if !strings.Contains(without, "missing") {
				t.Fatalf("without WithContext the branch should not see the page value, got %s", without)
			}
			with := renderScope(t, ctx, h.Div(h.WithContext(page, tc.build(page))))
			if strings.Contains(with, "missing") || !strings.Contains(with, "es") {
				t.Fatalf("WithContext branch got %s, want the page value es", with)
			}
		})
	}
}

func TestWithContextPageValueWinsOverRenderer(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)
	root := context.WithValue(ctx, scopeKey{}, "en")
	page := context.WithValue(root, scopeKey{}, "es")
	node := h.WithContext(page, h.If(rx.New(true).Get, func(c context.Context) h.Node { return scopeProbe(c) }))
	if got := renderScope(t, root, h.Div(node)); !strings.Contains(got, "es") || strings.Contains(got, ">en<") {
		t.Fatalf("page value did not win over the renderer value: %s", got)
	}
}

func TestWithContextKeepsRendererOwner(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)
	page := context.WithValue(context.Background(), scopeKey{}, "es")
	var got *rx.Owner
	node := h.WithContext(page, h.If(rx.New(true).Get, func(c context.Context) h.Node {
		o, ok := rx.OwnerFromContext(c)
		if ok {
			got = o
		}
		return h.T("x")
	}))
	renderScope(t, ctx, h.Div(node))
	want, _ := rx.OwnerFromContext(ctx)
	if got == nil || got == want {
		t.Fatalf("callback owner = %v, want a renderer-owned child (renderer owner %v)", got, want)
	}
}
