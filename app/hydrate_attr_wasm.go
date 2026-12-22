//go:build js && wasm

package app

import (
	"context"
	"strings"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/internal/wasmel"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

// isBlockedAttrHydrate reports whether a dynamic attribute is never applied
// during hydration: event handlers, srcdoc, and style (inline styles violate the
// strict CSP and SSR omits them). The style check is one length compare for
// every other name.
func isBlockedAttrHydrate(name string) bool {
	if isValidAttrASCII(name) {
		return isBlockedAttrFast(name) || isStyleAttrFast(name)
	}
	return sanitize.IsBlockedAttr(name) || strings.EqualFold(name, "style")
}

// attrKindHydrate classifies a dynamic attribute for value sanitisation,
// matching the SSR and client-mount classification. Names that fail the ASCII
// precheck fall back to the general sanitize.IsURLAttr.
func attrKindHydrate(name string) attrKind {
	if isValidAttrASCII(name) {
		return attrKindOf(name)
	}
	if sanitize.IsURLAttr(name) {
		return attrKindURL
	}
	return attrKindPlain
}

func watchWithOwnerOrCtx(ctx context.Context, owner *rx.Owner, fn func(*rx.Track)) {
	if owner != nil {
		rxinternal.WatchWithOwner(owner, fn)
		return
	}
	rx.WatchSync(ctx, fn)
}

// lazyHydrateElem provides either an already-resolved js.Value element (hydrateElement)
// or lazily resolves a batchElemRef on first mutation (scanDynamicElementFull).
type lazyHydrateElem struct {
	el  js.Value
	ref batchElemRef
}

func (l *lazyHydrateElem) get() js.Value {
	if jsNil(l.el) {
		if l.ref.batch != nil {
			l.el = l.ref.resolve()
		}
	}
	return l.el
}

type hydrateElemItems struct {
	staticStyles   []view.StyleItem
	extClasses     []string
	staticClass    string
	hasStaticCls   bool
	dynClassItem   *view.DynamicAttr
	dynStyles      []view.DynamicStyleItem
	dynVars        []view.DynamicCSSVarItem
	dynAttrs       []view.DynamicAttr
	dynBools       []view.DynamicBoolAttr
	handlers       []view.EventHandler
	bindVals       []view.BindValueItem
	bindChks       []view.BindCheckedItem
	bindSels       []view.BindSelectItem
	bindFiles      []view.BindFilesItem
	refs           []view.RefBinding
	mounts         []view.MountHook
	unmounts       []view.UnmountHook
	headDirectives []view.HeadDirective
	globalHandlers []view.GlobalEventHandler
}

//go:noinline
func collectHydrateElemItems(el *view.ElementNode, isRawTag bool, scanChildren bool) (items hydrateElemItems, isDynamic, hasAnyChild bool, lastDynItem int) {
	lastDynItem = -1
	for i, item := range el.Items {
		if item == nil {
			continue
		}
		switch it := item.(type) {
		case view.Attr:
			if isClassAttrFast(it.Name) && it.Set && it.Value != "" {
				if items.hasStaticCls {
					items.staticClass += " " + it.Value
				} else {
					items.staticClass = it.Value
					items.hasStaticCls = true
				}
			}
		case view.DynamicAttr:
			isDynamic = true
			if isBlockedAttrHydrate(it.Name) || attrShadowed(el.Items, i, it.Name) {
				continue
			}
			if isClassAttrFast(it.Name) {
				cp := it
				items.dynClassItem = &cp
			} else {
				items.dynAttrs = append(items.dynAttrs, it)
			}
		case view.DynamicBoolAttr:
			isDynamic = true
			if !isBlockedAttrHydrate(it.Name) && !attrShadowed(el.Items, i, it.Name) {
				items.dynBools = append(items.dynBools, it)
			}
		case view.BindValueItem:
			isDynamic = true
			items.bindVals = append(items.bindVals, it)
		case view.BindCheckedItem:
			isDynamic = true
			items.bindChks = append(items.bindChks, it)
		case view.BindSelectItem:
			isDynamic = true
			items.bindSels = append(items.bindSels, it)
		case view.BindFilesItem:
			isDynamic = true
			items.bindFiles = append(items.bindFiles, it)
		case view.EventHandler:
			isDynamic = true
			items.handlers = append(items.handlers, it)
		case view.RefBinding:
			isDynamic = true
			items.refs = append(items.refs, it)
		case view.MountHook:
			isDynamic = true
			items.mounts = append(items.mounts, it)
		case view.UnmountHook:
			isDynamic = true
			items.unmounts = append(items.unmounts, it)
		case view.StyleItem:
			items.staticStyles = append(items.staticStyles, it)
		case view.ExternalClassItem:
			if it.ClassName != "" {
				items.extClasses = append(items.extClasses, it.ClassName)
			}
		case view.DynamicStyleItem:
			isDynamic = true
			items.dynStyles = append(items.dynStyles, it)
		case view.DynamicCSSVarItem:
			isDynamic = true
			items.dynVars = append(items.dynVars, it)
		case view.HeadDirective:
			items.headDirectives = append(items.headDirectives, it)
		case view.GlobalEventHandler:
			items.globalHandlers = append(items.globalHandlers, it)
		case view.Node:
			if scanChildren {
				hasAnyChild = true
				if isRawTag {
					if !isDynamic && containsBindTextOrInt(it) {
						isDynamic = true
					}
					lastDynItem = i
				} else if !isStaticSubtree(it, 0) {
					lastDynItem = i
				}
			}
		}
	}
	return items, isDynamic, hasAnyChild, lastDynItem
}

func hydrateBaseClassStr(rt *wasmRuntime, sess *hydrateSession, items *hydrateElemItems, needAlways bool) string {
	var styleCls string
	if len(items.staticStyles) > 0 {
		if sess != nil {
			styleCls = sess.ensureStaticStyles(items.staticStyles)
		} else {
			var entries []view.StyleRuleEntry
			styleCls, entries = css.MergeSheets(items.staticStyles...)
			rt.css.ensureEntries(entries)
		}
	}
	if !needAlways && items.dynClassItem == nil {
		return ""
	}
	if styleCls == "" && len(items.extClasses) == 0 {
		return items.staticClass
	}
	baseClasses := make([]string, 0, len(items.extClasses)+2)
	if styleCls != "" {
		baseClasses = append(baseClasses, styleCls)
	}
	baseClasses = append(baseClasses, items.extClasses...)
	if items.hasStaticCls {
		baseClasses = append(baseClasses, items.staticClass)
	}
	return strings.Join(baseClasses, " ")
}

//go:noinline
func bindElemDynProperties(ctx context.Context, owner *rx.Owner, rt *wasmRuntime, sess *hydrateSession, target *lazyHydrateElem, items *hydrateElemItems, skipInitial bool) {
	baseClassStr := hydrateBaseClassStr(rt, sess, items, !skipInitial)
	if !skipInitial && items.dynClassItem == nil && baseClassStr != "" {
		setElementClass(target.get(), baseClassStr)
	}

	var whenFlags []bool
	var whenClasses []string
	if (items.dynClassItem != nil || !skipInitial) && len(items.dynStyles) > 0 {
		whenFlags = make([]bool, len(items.dynStyles))
		whenClasses = make([]string, len(items.dynStyles))
	}
	for idx, ds := range items.dynStyles {
		i := idx
		if sess != nil {
			sess.ensureWhenStyle(ds.ClassName, idx, ds.Entries)
		} else {
			rt.css.ensureEntries(css.WithWhenSublayer(ds.Entries, idx))
		}
		cls := ds.ClassName
		if whenClasses != nil {
			whenClasses[i] = cls
		}
		whenFn := ds.When
		first := true
		last := false
		var cl js.Value
		watchWithOwnerOrCtx(ctx, owner, func(t *rx.Track) {
			on := false
			if whenFn != nil {
				on = whenFn(t)
			}
			if first {
				first = false
				last = on
				if whenFlags != nil {
					whenFlags[i] = on
				}
				if !skipInitial && items.dynClassItem == nil && on && cls != "" {
					elJS := target.get()
					if !jsNil(elJS) {
						cl = elJS.Get("classList")
						cl.Call("toggle", cls, true)
					}
				}
				return
			}
			if on == last {
				return
			}
			last = on
			if whenFlags != nil {
				whenFlags[i] = on
			}
			if cls != "" {
				elJS := target.get()
				if !jsNil(elJS) {
					if cl.IsUndefined() {
						cl = elJS.Get("classList")
					}
					cl.Call("toggle", cls, on)
					if devhook.Enabled {
						notifyDevDOMUpdate(elJS, "class")
					}
				}
			}
		})
	}

	if items.dynClassItem != nil {
		evalFn := items.dynClassItem.Eval
		first := true
		last := ""
		watchWithOwnerOrCtx(ctx, owner, func(t *rx.Track) {
			next := ""
			if evalFn != nil {
				next = evalFn(t)
			}
			wasFirst := first
			if first {
				first = false
				last = next
				if skipInitial {
					return
				}
			} else if next == last {
				return
			}
			last = next
			elJS := target.get()
			if jsNil(elJS) {
				return
			}
			combined := joinNonEmpty(baseClassStr, next)
			for i, on := range whenFlags {
				if on && whenClasses[i] != "" {
					combined = joinNonEmpty(combined, whenClasses[i])
				}
			}
			if combined == "" {
				elJS.Call("removeAttribute", "class")
			} else {
				setElementClass(elJS, combined)
			}
			if devhook.Enabled && !wasFirst {
				notifyDevDOMUpdate(elJS, "class")
			}
		})
	}

	for _, da := range items.dynAttrs {
		attrName := da.Name
		keepEmpty := da.KeepEmpty
		evalFn := da.Eval
		kind := attrKindHydrate(attrName)
		first := true
		last := ""
		watchWithOwnerOrCtx(ctx, owner, func(t *rx.Track) {
			next := ""
			if evalFn != nil {
				next = evalFn(t)
			}
			if kind != attrKindPlain && next != "" {
				next, _ = sanitizeAttrValue(kind, next, false)
			}
			wasFirst := first
			if first {
				first = false
				last = next
				if skipInitial && hydrateAttrMatches(target.get(), attrName, next) {
					return
				}
			} else if next == last {
				return
			}
			last = next
			elJS := target.get()
			if jsNil(elJS) {
				return
			}
			if next == "" && !keepEmpty {
				elJS.Call("removeAttribute", attrName)
			} else {
				elJS.Call("setAttribute", attrName, next)
			}
			if devhook.Enabled && !wasFirst {
				notifyDevDOMUpdate(elJS, "attr:"+attrName)
			}
		})
	}

	for _, db := range items.dynBools {
		attrName := db.Name
		evalFn := db.Eval
		first := true
		last := false
		watchWithOwnerOrCtx(ctx, owner, func(t *rx.Track) {
			on := false
			if evalFn != nil {
				on = evalFn(t)
			}
			wasFirst := first
			if first {
				first = false
				last = on
				if skipInitial {
					if el := target.get(); jsNil(el) || el.Call("hasAttribute", attrName).Bool() == on {
						return
					}
				}
			} else if on == last {
				return
			}
			last = on
			elJS := target.get()
			if jsNil(elJS) {
				return
			}
			setBoolDOMAttr(elJS, attrName, on)
			if devhook.Enabled && !wasFirst {
				notifyDevDOMUpdate(elJS, "attr:"+attrName)
			}
		})
	}

	if len(items.dynVars) > 0 {
		var styleObj js.Value
		for _, dv := range items.dynVars {
			varName := dv.VarName
			evalFn := dv.Eval
			first := true
			last := ""
			watchWithOwnerOrCtx(ctx, owner, func(t *rx.Track) {
				next := ""
				if evalFn != nil {
					next = evalFn(t)
				}
				wasFirst := first
				if first {
					first = false
					last = next
					if skipInitial {
						return
					}
				} else if next == last {
					return
				}
				last = next
				elJS := target.get()
				if jsNil(elJS) {
					return
				}
				if styleObj.IsUndefined() {
					styleObj = elJS.Get("style")
				}
				styleObj.Call("setProperty", varName, next)
				if devhook.Enabled && !wasFirst {
					notifyDevDOMUpdate(elJS, "cssvar:"+varName)
				}
			})
		}
	}
}

func attachRefsAndMounts(ctx context.Context, owner *rx.Owner, domEl js.Value, tag string, refs []view.RefBinding, mounts []view.MountHook) {
	for _, rb := range refs {
		rb.Bind(wasmel.New(domEl))
		if owner != nil {
			r := rb
			owner.OnCleanup(func() {
				r.Bind(nil)
			})
		}
	}
	for _, mh := range mounts {
		mh.Fn(ctx, wasmel.New(domEl))
	}
	if devhook.Enabled {
		registerDevOwnerDOM(owner, domEl, tag)
	}
}

// hydrateAttrMatches reports whether the server-rendered attribute already holds
// want. It runs once per bound attribute on the first hydration pass, so a
// server value that differs from the client value is patched, not left stale.
func hydrateAttrMatches(el js.Value, name, want string) bool {
	if jsNil(el) {
		return true
	}
	cur := el.Call("getAttribute", name)
	if cur.IsNull() || cur.IsUndefined() {
		return want == ""
	}
	return cur.String() == want
}

//go:noinline
func hydrateAttachFormAndEvents(ctx context.Context, rt *wasmRuntime, domEl js.Value, items *hydrateElemItems) {
	if jsNil(domEl) {
		return
	}
	for _, h := range items.handlers {
		rt.events.attachHandler(ctx, domEl, h)
	}
	// Adopt live user input values BEFORE starting initial BindValue/BindChecked effects.
	for _, bv := range items.bindVals {
		cur := jsString(domEl.Get("value"))
		def := jsString(domEl.Get("defaultValue"))
		adopted := cur != def
		if adopted && bv.Write != nil {
			bv.Write(cur)
		}
		bindValueDirect(ctx, rt, domEl, bv, adopted)
	}
	for _, bc := range items.bindChks {
		cur := jsBool(domEl.Get("checked"))
		def := jsBool(domEl.Get("defaultChecked"))
		adopted := cur != def
		if adopted && bc.Write != nil {
			bc.Write(cur)
		}
		bindCheckedDirect(ctx, rt, domEl, bc, adopted)
	}
	for _, bf := range items.bindFiles {
		if bf.OnFiles != nil {
			onFiles := bf.OnFiles
			rt.events.attachBindChange(ctx, domEl, func(target js.Value) {
				onFiles(target.Get("files"))
			})
		}
	}
}

//go:noinline
func hydrateAttachPostChildren(ctx context.Context, rt *wasmRuntime, domEl js.Value, tag string, items *hydrateElemItems) {
	if jsNil(domEl) {
		return
	}
	owner, _ := rx.OwnerFromContext(ctx)
	for _, bs := range items.bindSels {
		adopted := isSelectDirty(domEl)
		if adopted && bs.Write != nil {
			bs.Write(jsString(domEl.Get("value")))
		}
		bindSelectDirect(ctx, rt, domEl, bs, adopted)
	}
	attachRefsAndMounts(ctx, owner, domEl, tag, items.refs, items.mounts)
	for _, uh := range items.unmounts {
		registerUnmountHook(ctx, rt, owner, domEl, uh)
	}
}

func containsBindTextOrInt(node view.Node) bool {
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
			if child, ok := item.(view.Node); ok && containsBindTextOrInt(child) {
				return true
			}
		}
	}
	return false
}
