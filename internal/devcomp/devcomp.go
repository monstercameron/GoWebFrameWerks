// Package devcomp gives the functions the framework calls to build a component
// an identity for the dev inspector (fw_component_tree, fw_component,
// fw_highlight): the function's name and source line, the h.For row key, and a
// data-fw-owner attribute on the component's root elements.
//
// Every entry point checks devhook.Enabled, which is the constant false outside
// -tags fwdev, so production builds compile the package's callers to what they
// were before and capture nothing extra in their closures.
package devcomp

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// OwnerAttr is the attribute -tags fwdev builds put on the root elements of each
// component, so the inspector maps an element to its component by owner ID.
const OwnerAttr = "data-fw-owner"

// Fn is the identity of a user function the framework calls to build a component.
type Fn struct {
	kind  string
	route string
	loc   devhook.FuncLoc
}

// New describes fn, the function the application wrote and the framework will
// call for a component of the given kind. It returns nil, which makes every
// later step a no-op, outside fwdev and on a server that was not asked to tag
// (see TagEnv).
func New(kind string, fn any) *Fn {
	if !devhook.Enabled || !tagging() {
		return nil
	}
	return &Fn{kind: kind, loc: devhook.FuncLocation(fn)}
}

// NewPage is New for a router page, which also records its route pattern.
func NewPage(kind, route string, fn any) *Fn {
	if !devhook.Enabled || !tagging() {
		return nil
	}
	return &Fn{kind: kind, route: route, loc: devhook.FuncLocation(fn)}
}

// Enter registers the Owner in ctx as a component built by f and returns its
// owner ID, or 0 when nothing was recorded. Call it before the user function so
// a later rx.DevName inside that function overrides the recorded name.
func Enter(ctx context.Context, f *Fn, key string, hasKey bool) uint64 {
	if !devhook.Enabled || f == nil {
		return 0
	}
	return rxinternal.RecordComponent(ctx, devhook.ComponentMeta{
		Name:   f.loc.Name,
		Kind:   f.kind,
		File:   f.loc.File,
		Line:   f.loc.Line,
		Key:    key,
		HasKey: hasKey,
		Route:  f.route,
	})
}

// Exit marks the root elements of n with the owner ID returned by Enter and
// returns the marked node. A zero id leaves n unchanged.
func Exit(id uint64, n view.Node) view.Node {
	if !devhook.Enabled || id == 0 {
		return n
	}
	return tagRoots(n, id)
}

// Branch wraps fn so each call registers its Owner as a component named after
// user, the function the application wrote. Outside fwdev it returns fn.
func Branch(kind string, user any, fn func(context.Context) view.Node) func(context.Context) view.Node {
	if !devhook.Enabled || fn == nil {
		return fn
	}
	f := New(kind, user)
	if f == nil {
		return fn
	}
	return func(ctx context.Context) view.Node {
		id := Enter(ctx, f, "", false)
		return Exit(id, fn(ctx))
	}
}

// tagRoots returns n with data-fw-owner="id" on each top-level element. It
// copies instead of mutating, because a node an application hoists and reuses
// may be mounted by several owners.
func tagRoots(n view.Node, id uint64) view.Node {
	switch v := n.(type) {
	case *view.ElementNode:
		return tagElement(v, id)
	case *view.FragmentNode:
		items := make([]view.Item, len(v.Items))
		copy(items, v.Items)
		for i, it := range items {
			if el, ok := it.(*view.ElementNode); ok {
				items[i] = tagElement(el, id)
			}
		}
		return &view.FragmentNode{Items: items}
	}
	return n
}

func tagElement(el *view.ElementNode, id uint64) *view.ElementNode {
	if el == nil {
		return el
	}
	attr := view.Attr{Name: OwnerAttr, Value: strconv.FormatUint(id, 10), Set: true}
	items := make([]view.Item, 0, len(el.Items)+1)
	replaced := false
	for _, it := range el.Items {
		if a, ok := it.(view.Attr); ok && a.Name == OwnerAttr {
			if !replaced {
				items = append(items, attr)
				replaced = true
			}
			continue
		}
		items = append(items, it)
	}
	if !replaced {
		items = append(items, attr)
	}
	cp := *el
	cp.Items = items
	return &cp
}
