//go:build !js || !wasm

package anim_test

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixPresenceStyleWrapperKeepsDisplayContents renders a fragment-bodied
// Presence through SSR and requires the wrapper to carry a stylesheet class
// whose rule is display:contents, with no inline style attribute (SSR and the
// client both drop those under the strict CSP).
func TestBugfixPresenceStyleWrapperKeepsDisplayContents(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)

	show := rx.New(true)
	node := anim.Presence(show.Get, anim.Transition{}, func(context.Context, rx.Read[anim.Phase]) h.Node {
		return h.Fragment(h.Span(h.T("one")), h.Span(h.T("two")))
	})
	cond, ok := node.(*view.CondNode)
	if !ok || cond == nil || cond.Then == nil {
		t.Fatalf("got %T, want non-nil *view.CondNode", node)
	}

	sink := css.NewSink()
	out := app.RenderNodeSSR(ctx, cond.Then(ctx), sink, nil, nil)

	if strings.Contains(strings.ToLower(out), "style=") {
		t.Errorf("SSR output %q contains an inline style attribute, want none", out)
	}
	m := regexp.MustCompile(`^<div class="([^"]+)"`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("SSR output %q, want a <div class=...> wrapper", out)
	}
	rules := sink.Render()
	if !strings.Contains(rules, m[1]) || !strings.Contains(rules, "display:contents") {
		t.Errorf("stylesheet %q, want a rule for class %q with display:contents", rules, m[1])
	}
}
