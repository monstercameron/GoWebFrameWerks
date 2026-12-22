package h

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

type scopeInternalKey struct{}

// recordingCursor is a ForCursor whose rows record the context they render with.
type recordingCursor struct {
	seen  []context.Context
	empty bool
}

func (c *recordingCursor) Len() int { return 2 }

func (c *recordingCursor) Key(i int) string { return string(rune('a' + i)) }

func (c *recordingCursor) Render(i int, rowCtx context.Context) view.Node {
	c.seen = append(c.seen, rowCtx)
	if c.empty {
		return nil
	}
	return T("row")
}

func valueOf(ctx context.Context) string {
	v, _ := ctx.Value(scopeInternalKey{}).(string)
	return v
}

// TestScopeForPrefersPageAndFallsBack covers the two context shapes scopeFor
// can receive: no renderer context at all, and a renderer context with no owner.
func TestScopeForPrefersPageAndFallsBack(t *testing.T) {
	page := context.WithValue(context.Background(), scopeInternalKey{}, "page")
	if got := scopeFor(nil, page); got != page {
		t.Fatalf("scopeFor(nil, page) returned a new context, want the page itself")
	}

	renderer := context.WithValue(context.Background(), otherScopeKey{}, "renderer")
	sc := scopeFor(renderer, page)
	if got := valueOf(sc); got != "page" {
		t.Fatalf("page value = %q, want page", got)
	}
	if got, _ := sc.Value(otherScopeKey{}).(string); got != "renderer" {
		t.Fatalf("renderer-only value = %q, want renderer", got)
	}
}

type otherScopeKey struct{}

// TestScopeNodeLeavesPlainNodesAlone checks that nodes without callbacks come
// back as the same value, and that an item that is neither a node nor a group
// passes through unchanged.
func TestScopeNodeLeavesPlainNodesAlone(t *testing.T) {
	page := context.Background()
	text := T("x")
	if got := scopeNode(text, nil, page); got != text {
		t.Fatalf("scopeNode changed a text node: %#v", got)
	}
	attr := ID("a")
	if got := scopeItem(attr, page); got != attr {
		t.Fatalf("scopeItem changed an attribute item: %#v", got)
	}
	if got := scopeBranch(nil, page); got != nil {
		t.Fatal("scopeBranch(nil) returned a callback")
	}
}

// TestScopeNodeScopesRowsFastCursor checks the zero-closure row path that the
// wasm DOM reconciler uses: rows render with the page value, and a row that
// renders nothing stays nil.
func TestScopeNodeScopesRowsFastCursor(t *testing.T) {
	page := context.WithValue(context.Background(), scopeInternalKey{}, "es")
	inner := &recordingCursor{}
	fn := &view.ForNode{RowsFast: func(view.TrackToken) view.ForCursor { return inner }}

	scoped, ok := scopeNode(fn, nil, page).(*view.ForNode)
	if !ok || scoped.RowsFast == nil {
		t.Fatalf("scopeNode dropped the RowsFast path: %#v", scopeNode(fn, nil, page))
	}
	cur := scoped.RowsFast(nil)
	if cur.Len() != 2 || cur.Key(1) != "b" {
		t.Fatalf("cursor Len/Key = %d/%q, want 2/b", cur.Len(), cur.Key(1))
	}
	if node := cur.Render(0, context.Background()); node == nil {
		t.Fatal("row rendered nil, want the text node")
	}
	if got := valueOf(inner.seen[0]); got != "es" {
		t.Fatalf("row context value = %q, want the page value es", got)
	}

	inner.empty = true
	if node := cur.Render(1, context.Background()); node != nil {
		t.Fatalf("row that renders nothing returned %#v, want nil", node)
	}
}
