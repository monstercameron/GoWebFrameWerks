//go:build !js || !wasm

package testkit

import (
	"fmt"

	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/app"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

type hydrator struct {
	dom             *TestDOM
	docRoot         *domNode
	idx             *ssrIndex
	scopePrefix     string
	nextChildIdx    int
	nextAwaitIdx    int
	inRawText       bool
	recoverMismatch bool
	warns           []string
}

func (hy *hydrator) fork(scope string) *hydrator {
	return &hydrator{
		dom:             hy.dom,
		docRoot:         hy.docRoot,
		idx:             hy.idx,
		scopePrefix:     scope,
		inRawText:       hy.inRawText,
		recoverMismatch: hy.recoverMismatch,
		warns:           hy.warns,
	}
}

func (hy *hydrator) mergeWarns(sub *hydrator) {
	if sub != nil && len(sub.warns) > len(hy.warns) {
		hy.warns = sub.warns
	}
}

func (hy *hydrator) nextScope() string {
	idx := hy.nextChildIdx
	hy.nextChildIdx++
	if hy.scopePrefix == "" {
		return strconv.Itoa(idx)
	}
	return hy.scopePrefix + "." + strconv.Itoa(idx)
}

func (hy *hydrator) mismatch(msg string) {
	hy.warns = append(hy.warns, fmt.Sprintf("[%s] %s", errcode.HydrateMismatch, msg))
}

func newCursorBetween(openM, closeM *domNode) *childCursor {
	p := openM.parent
	if p == nil {
		return nil
	}
	for i, c := range p.children {
		if c == openM {
			return &childCursor{parent: p, pos: i + 1}
		}
	}
	return newCursor(p)
}

func newCursorAfter(openM *domNode) *childCursor {
	p := openM.parent
	if p == nil {
		return nil
	}
	for i, c := range p.children {
		if c == openM {
			return &childCursor{parent: p, pos: i + 1}
		}
	}
	return newCursor(p)
}

func isRCDATAOrRAWTEXTTag(tag string) bool {
	switch strings.ToLower(tag) {
	case "textarea", "title", "option", "style", "script":
		return true
	default:
		return false
	}
}

func containsBindTextOrInt(node view.Node) bool {
	switch n := node.(type) {
	case *view.BindTextNode:
		return n != nil
	case *view.BindIntNode:
		return n != nil
	case *view.FragmentNode:
		if n == nil {
			return false
		}
		for _, item := range n.Items {
			if child, ok := item.(view.Node); ok && containsBindTextOrInt(child) {
				return true
			}
		}
	}
	return false
}

func isDynamicElement(el *view.ElementNode) bool {
	isRaw := isRCDATAOrRAWTEXTTag(el.Tag)
	for _, item := range el.Items {
		switch it := item.(type) {
		case view.DynamicAttr, view.DynamicBoolAttr,
			view.BindValueItem, view.BindCheckedItem, view.BindSelectItem,
			view.BindFilesItem, view.EventHandler, view.RefBinding,
			view.MountHook, view.UnmountHook, view.DynamicStyleItem, view.DynamicCSSVarItem:
			return true
		case view.Node:
			if isRaw && containsBindTextOrInt(it) {
				return true
			}
		}
	}
	return false
}

func hasHydrationBoundaryMarker(el *view.ElementNode) bool {
	if el == nil {
		return false
	}
	marked := false
	for _, item := range el.Items {
		if item == nil {
			continue
		}
		switch it := item.(type) {
		case view.Attr:
			if it.Set && len(it.Name) == 14 {
				if (it.Name == app.RenderStaticAttr && it.Value == "1") ||
					(it.Name == app.IslandAttrName && app.IsValidIslandName(it.Value)) {
					marked = true
				}
			}
		case view.StyleItem, view.ExternalClassItem, view.Node:
			// Static metadata or child node (skipped when marked).
		default:
			// DynamicAttr, DynamicBoolAttr, Bind*, EventHandler,
			// GlobalEventHandler, RefBinding, MountHook, DynamicStyleItem,
			// DynamicCSSVarItem, HeadDirective.
			return false
		}
	}
	return marked
}

func containsBindOrControl(node view.Node) bool {
	switch n := node.(type) {
	case *view.BindTextNode:
		return n != nil
	case *view.BindIntNode:
		return n != nil
	case *view.CondNode:
		return n != nil
	case *view.SwitchNode:
		return n != nil
	case *view.ForNode:
		return n != nil
	case *view.ErrorBoundaryNode:
		return n != nil
	case *view.SuspenseNode:
		return n != nil
	case *view.AwaitNode:
		return n != nil
	case *view.FragmentNode:
		if n == nil {
			return false
		}
		for _, item := range n.Items {
			if child, ok := item.(view.Node); ok && containsBindOrControl(child) {
				return true
			}
		}
	}
	return false
}

func (hy *hydrator) advanceSkippedScopes(node view.Node) {
	hy.advanceSkippedScopesRaw(node, hy.inRawText)
}

func (hy *hydrator) advanceSkippedScopesRaw(node view.Node, inRawText bool) {
	if node == nil {
		return
	}
	switch n := node.(type) {
	case *view.BindTextNode:
		if n != nil && !inRawText {
			hy.nextChildIdx++
		}
	case *view.BindIntNode:
		if n != nil && !inRawText {
			hy.nextChildIdx++
		}
	case *view.CondNode:
		if n != nil {
			hy.nextChildIdx++
		}
	case *view.SwitchNode:
		if n != nil && !n.Outlet {
			hy.nextChildIdx++
		}
	case *view.ForNode:
		if n != nil {
			hy.nextChildIdx++
		}
	case *view.ErrorBoundaryNode:
		if n != nil {
			hy.nextChildIdx++
		}
	case *view.SuspenseNode:
		if n != nil {
			hy.nextChildIdx++
		}
	case *view.PortalNode:
		if n != nil {
			hy.nextChildIdx++
		}
	case *view.AwaitNode:
		if n != nil && n.Poll != nil {
			hy.nextAwaitIdx++
		}
	case *view.FragmentNode:
		if n == nil {
			return
		}
		for _, item := range n.Items {
			if child, ok := item.(view.Node); ok {
				hy.advanceSkippedScopesRaw(child, inRawText)
			}
		}
	case *view.ElementNode:
		if n == nil || n.Tag == "" {
			return
		}
		isRaw := isRCDATAOrRAWTEXTTag(n.Tag)
		isDynamic := false
		for _, item := range n.Items {
			if item == nil {
				continue
			}
			switch it := item.(type) {
			case view.DynamicAttr, view.DynamicBoolAttr,
				view.BindValueItem, view.BindCheckedItem, view.BindSelectItem,
				view.BindFilesItem, view.EventHandler, view.RefBinding,
				view.MountHook, view.UnmountHook, view.DynamicStyleItem, view.DynamicCSSVarItem:
				isDynamic = true
			case view.Node:
				if isRaw && !isDynamic && containsBindOrControl(it) {
					isDynamic = true
				}
			}
			if isDynamic {
				break
			}
		}
		if isDynamic {
			hy.nextChildIdx++
		}
		if isVoidHTMLTag(n.Tag) {
			return
		}
		childRaw := inRawText || isRaw
		for _, item := range n.Items {
			if child, ok := item.(view.Node); ok {
				hy.advanceSkippedScopesRaw(child, childRaw)
			}
		}
	}
}
