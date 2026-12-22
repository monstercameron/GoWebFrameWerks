package h

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// WithContext returns node so that the branch and row callbacks of the If,
// IfElse, Unless, Key, Switch and For builders inside it receive the values of
// ctx. The builders call their callbacks with the renderer's context, which does
// not carry values the enclosing component added (rx.Provide, i18n.WithLocale,
// context.WithValue). Wrap the node in the context the component built with:
//
//	ctx = rx.Provide(ctx, langKey, "es")
//	return h.WithContext(ctx, h.If(open, func(ctx context.Context) h.Node {
//		return router.Link(localized(ctx, "/about"), h.T("About"))
//	}))
//
// Inside a callback, a value that ctx holds wins over the renderer's value for
// the same key, so the page's override reaches its branches. The callback keeps
// the renderer's owner, so rx.WatchSync, rx.Resource and Owner disposal still
// follow the branch's lifetime, and its cancellation and deadline still come from
// the renderer. Each render of the branch sees the values again, in SSR, streamed
// output, client mount, hydration and later re-renders.
//
// WithContext wraps the branches of the node and of the element, fragment and
// group nodes inside it. It does not reach into Suspense, Await or ErrorBoundary
// children, nor into a component's own Render, which take their own context. A
// node that is not wrapped is rendered as before, and nothing is added to the
// nodes it does not wrap. The fw vet check branch-context reports a branch
// callback whose ctx parameter shadows a page context that was not passed
// through WithContext.
func WithContext(ctx context.Context, node Node) Node {
	if ctx == nil || node == nil {
		return node
	}
	return &view.CondNode{
		When: func(view.TrackToken) bool { return true },
		Then: func(rc context.Context) view.Node {
			return scopeNode(node, rc, ctx)
		},
	}
}

// scopedContext is the context a scoped callback runs with. Values come from
// the page context first and then from the renderer. Done, Err and Deadline come
// from the renderer, so cancellation and timeouts are the renderer's.
type scopedContext struct {
	context.Context
	page context.Context
}

// Value looks the key up in the page context first, then in the renderer.
func (c scopedContext) Value(key any) any {
	if v := c.page.Value(key); v != nil {
		return v
	}
	return c.Context.Value(key)
}

// scopeFor returns the context a callback gets for the renderer's context rc
// inside a page context page. The renderer's owner is attached last, so
// rx.OwnerFromContext returns it, not the page's owner.
func scopeFor(rc, page context.Context) context.Context {
	if rc == nil {
		return page
	}
	sc := scopedContext{Context: rc, page: page}
	if owner, ok := rx.OwnerFromContext(rc); ok {
		return rx.WithOwner(sc, owner)
	}
	return sc
}

// scopeNode returns n with its callbacks scoped to page. rc is the renderer's
// context, used only to compute the owner of the node's own callbacks. Only
// the nodes that carry callbacks are copied.
func scopeNode(n Node, rc, page context.Context) view.Node {
	switch v := n.(type) {
	case *view.ElementNode:
		return &view.ElementNode{Tag: v.Tag, Items: scopeItems(v.Items, page), SafeTag: v.SafeTag}
	case *view.FragmentNode:
		return &view.FragmentNode{Items: scopeItems(v.Items, page)}
	case *view.CondNode:
		return &view.CondNode{
			When:      v.When,
			Then:      scopeBranch(v.Then, page),
			Otherwise: scopeBranch(v.Otherwise, page),
		}
	case *view.SwitchNode:
		eval := v.Eval
		return &view.SwitchNode{
			Eval: func(t view.TrackToken) (int, func(context.Context) view.Node) {
				idx, render := eval(t)
				return idx, scopeBranch(render, page)
			},
		}
	case *view.ForNode:
		out := *v
		if v.Rows != nil {
			rows := v.Rows
			out.Rows = func(t view.TrackToken) []view.ForRow {
				in := rows(t)
				outRows := make([]view.ForRow, len(in))
				for i, r := range in {
					outRows[i] = view.ForRow{Key: r.Key, Render: scopeBranch(r.Render, page)}
				}
				return outRows
			}
		}
		if v.RowsFast != nil {
			fast := v.RowsFast
			out.RowsFast = func(t view.TrackToken) view.ForCursor {
				return scopedCursor{cursor: fast(t), page: page}
			}
		}
		return &out
	}
	return n
}

// scopeItems returns items with every nested node and item group scoped.
func scopeItems(items []view.Item, page context.Context) []view.Item {
	out := make([]view.Item, len(items))
	for i, it := range items {
		out[i] = scopeItem(it, page)
	}
	return out
}

// scopeItem scopes one item: a node or an item group is scoped, other items
// are returned as they are.
func scopeItem(it view.Item, page context.Context) view.Item {
	switch v := it.(type) {
	case view.ItemGroup:
		return view.ItemGroup{Items: scopeItems(v.Items, page)}
	case view.Node:
		return scopeNode(v, nil, page)
	}
	return it
}

// scopeBranch wraps a branch callback so that it runs with the page's values.
// The node it returns is scoped too, since the renderer renders that node with
// its own context.
func scopeBranch(render func(context.Context) view.Node, page context.Context) func(context.Context) view.Node {
	if render == nil {
		return nil
	}
	return func(rc context.Context) view.Node {
		n := render(scopeFor(rc, page))
		if n == nil {
			return nil
		}
		return scopeNode(n, rc, page)
	}
}

// scopedCursor scopes the rows of a ForCursor.
type scopedCursor struct {
	cursor view.ForCursor
	page   context.Context
}

func (c scopedCursor) Len() int         { return c.cursor.Len() }
func (c scopedCursor) Key(i int) string { return c.cursor.Key(i) }
func (c scopedCursor) Render(i int, rowCtx context.Context) view.Node {
	n := c.cursor.Render(i, scopeFor(rowCtx, c.page))
	if n == nil {
		return nil
	}
	return scopeNode(n, rowCtx, c.page)
}
