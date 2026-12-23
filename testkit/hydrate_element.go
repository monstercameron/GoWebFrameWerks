//go:build !js || !wasm

package testkit

import (
	"context"

	"fmt"

	"strings"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func (h *hydrator) hydrateElement(ctx context.Context, parent *domNode, cur *childCursor, el *view.ElementNode) {
	wantTag := strings.ToLower(el.Tag)
	// SSR omits a script/style nested in a script/style, so there is no DOM
	// node to adopt; skipping it keeps the cursor aligned with the server HTML.
	if isScriptOrStyleTag(wantTag) && insideRawTextScript(parent) {
		return
	}
	if hasHydrationBoundaryMarker(el) {
		node := cur.nextElement(wantTag)
		if node == nil {
			h.mismatch(fmt.Sprintf("static element <%s> missing or mismatched", wantTag))
			if h.recoverMismatch {
				h.dom.mountNode(ctx, parent, el)
			}
			return
		}
		h.advanceSkippedScopes(el)
		return
	}
	dynamic := isDynamicElement(el)

	var node *domNode
	if dynamic {
		elScope := h.nextScope()
		node = h.idx.elements[elScope]
		if node == nil || node.tag != wantTag {
			h.mismatch(fmt.Sprintf("element mismatch at scope %s (want <%s>)", elScope, wantTag))
			cur.advancePast(node)
			if h.recoverMismatch {
				h.recoverElement(ctx, parent, node, el)
			}
			return
		}
		cur.advancePast(node)
	} else {
		node = cur.nextElement(wantTag)
		if node == nil {
			h.mismatch(fmt.Sprintf("static element <%s> missing or mismatched", wantTag))
			if h.recoverMismatch {
				h.dom.mountNode(ctx, parent, el)
			}
			return
		}
	}

	var (
		children     []view.Node
		refs         []view.RefBinding
		mountHooks   []view.MountHook
		unmountHooks []view.UnmountHook
	)

	for i, item := range el.Items {
		if item == nil {
			continue
		}
		switch it := item.(type) {
		case view.DynamicAttr:
			if isBlockedHarnessAttr(it.Name) || it.Eval == nil || laterAttrShadows(el.Items, i, it.Name) {
				continue
			}
			name := it.Name
			eval := it.Eval
			kind := attrKindOf(name)
			rx.WatchSync(ctx, func(t *rx.Track) {
				val := eval(t)
				if kind != attrKindPlain {
					val, _ = sanitizeAttrValue(kind, name, val, false)
				}
				h.dom.mu.Lock()
				if strings.EqualFold(name, "class") {
					node.classes = nil
					for _, c := range strings.Fields(val) {
						if c != "" && !containsStr(node.classes, c) {
							node.classes = append(node.classes, c)
						}
					}
				} else if val == "" {
					node.dropAttr(name)
					if name == "value" {
						node.value = ""
						node.hasValue = false
					}
				} else {
					node.putAttr(name, val)
					if name == "value" {
						node.value = val
						node.hasValue = true
					}
				}
				h.dom.mu.Unlock()
			})

		case view.DynamicBoolAttr:
			if isBlockedHarnessAttr(it.Name) || it.Eval == nil || laterAttrShadows(el.Items, i, it.Name) {
				continue
			}
			name := it.Name
			eval := it.Eval
			rx.WatchSync(ctx, func(t *rx.Track) {
				on := eval(t)
				h.dom.mu.Lock()
				node.putBool(name, on)
				h.dom.mu.Unlock()
			})

		case view.BindValueItem:
			cp := it
			node.bindVal = &cp
			if cp.Read != nil {
				rx.WatchSync(ctx, func(t *rx.Track) {
					v := cp.Read(t)
					h.dom.mu.Lock()
					node.value = v
					node.hasValue = true
					node.attrs["value"] = v
					h.dom.mu.Unlock()
				})
			}

		case view.BindCheckedItem:
			cp := it
			node.bindChk = &cp
			if cp.Read != nil {
				rx.WatchSync(ctx, func(t *rx.Track) {
					chk := cp.Read(t)
					h.dom.mu.Lock()
					node.checked = chk
					if chk {
						node.bools["checked"] = true
					} else {
						delete(node.bools, "checked")
					}
					h.dom.mu.Unlock()
				})
			}

		case view.BindSelectItem:
			cp := it
			node.bindSel = &cp
			if cp.Read != nil {
				rx.WatchSync(ctx, func(t *rx.Track) {
					v := cp.Read(t)
					h.dom.mu.Lock()
					node.value = v
					node.hasValue = true
					h.dom.mu.Unlock()
				})
			}

		case view.BindFilesItem:
			cp := it
			node.bindFile = &cp

		case view.DynamicStyleItem:
			if it.When != nil && it.ClassName != "" {
				cls := it.ClassName
				when := it.When
				rx.WatchSync(ctx, func(t *rx.Track) {
					on := when(t)
					h.dom.mu.Lock()
					if on {
						if !containsStr(node.classes, cls) {
							node.classes = append(node.classes, cls)
						}
					} else {
						node.classes = removeStr(node.classes, cls)
					}
					h.dom.mu.Unlock()
				})
			}

		case view.DynamicCSSVarItem:
			if it.Eval != nil && it.VarName != "" {
				name := it.VarName
				eval := it.Eval
				rx.WatchSync(ctx, func(t *rx.Track) {
					v := eval(t)
					h.dom.mu.Lock()
					node.cssVars[name] = v
					h.dom.mu.Unlock()
				})
			}

		case view.EventHandler:
			ev := strings.ToLower(it.Event)
			node.events[ev] = append(node.events[ev], h.dom.bindEventHandler(ctx, it))

		case view.RefBinding:
			refs = append(refs, it)

		case view.MountHook:
			mountHooks = append(mountHooks, it)

		case view.UnmountHook:
			unmountHooks = append(unmountHooks, it)

		case view.HeadDirective:
			h.dom.applyHeadDirective(it, ctx)

		case view.GlobalEventHandler:
			h.dom.attachGlobalEvent(ctx, it)

		case view.Node:
			children = append(children, it)
		}
	}

	prevRaw := h.inRawText
	if isRCDATAOrRAWTEXTTag(el.Tag) {
		h.inRawText = true
	}
	childCur := newCursor(node)
	for _, child := range children {
		h.hydrateNode(ctx, node, childCur, child)
	}
	h.inRawText = prevRaw

	for _, ref := range refs {
		if ref.Bind != nil {
			if node.handle == nil {
				node.handle = &headlessHandle{dom: h.dom, el: node}
			}
			ref.Bind(node.handle)
		}
	}
	// Unmount hooks run once, when the owner that adopted the element is
	// disposed or its branch is removed, as for elements the client mounts.
	owner, _ := rx.OwnerFromContext(ctx)
	for _, uh := range unmountHooks {
		if uh.Fn != nil && owner != nil {
			if node.handle == nil {
				node.handle = &headlessHandle{dom: h.dom, el: node}
			}
			fn := uh.Fn
			handle := node.handle
			owner.OnCleanup(func() {
				defer func() {
					if rec := recover(); rec != nil {
						owner.ReportError(&app.PanicError{Value: rec})
					}
				}()
				fn(handle)
			})
		}
	}
	for _, mh := range mountHooks {
		if mh.Fn != nil {
			if node.handle == nil {
				node.handle = &headlessHandle{dom: h.dom, el: node}
			}
			fn := mh.Fn
			handle := node.handle
			rx.Effect(ctx, func(effCtx context.Context, _ *rx.Track) {
				fn(effCtx, handle)
			})
		}
	}
}

func (h *hydrator) recoverElement(ctx context.Context, parent, badNode *domNode, el *view.ElementNode) {
	anchor := newAnchorNode()
	h.dom.mountNode(ctx, anchor, el)

	targetParent := parent
	if badNode != nil && badNode.parent != nil {
		targetParent = badNode.parent
	}
	if targetParent == nil {
		return
	}

	h.dom.mu.Lock()
	defer h.dom.mu.Unlock()
	if badNode != nil {
		for i, c := range targetParent.children {
			if c == badNode {
				anchor.parent = targetParent
				targetParent.children[i] = anchor
				badNode.parent = nil
				return
			}
		}
	}
	anchor.parent = targetParent
	targetParent.children = append(targetParent.children, anchor)
}

func containsStr(s []string, target string) bool {
	for _, x := range s {
		if x == target {
			return true
		}
	}
	return false
}

func removeStr(s []string, target string) []string {
	out := s[:0]
	for _, x := range s {
		if x != target {
			out = append(out, x)
		}
	}
	return out
}
