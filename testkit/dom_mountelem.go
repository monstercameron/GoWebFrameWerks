//go:build !js || !wasm

package testkit

import (
	"context"

	"slices"

	"strings"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func (d *TestDOM) mountElement(ctx context.Context, parent *domNode, el *view.ElementNode) {
	if isScriptOrStyleTag(el.Tag) && insideRawTextScript(parent) {
		return
	}
	node := &domNode{
		kind:    kindElement,
		tag:     strings.ToLower(el.Tag),
		attrs:   make(map[string]string),
		bools:   make(map[string]bool),
		cssVars: make(map[string]string),
		events:  make(map[string][]view.EventHandler),
	}
	node.handle = &headlessHandle{dom: d, el: node}

	var (
		staticStyles []view.StyleItem
		children     []view.Node
		refs         []view.RefBinding
		mountHooks   []view.MountHook
		unmountHooks []view.UnmountHook
	)

	addClass := func(cls string) {
		for _, c := range strings.Fields(cls) {
			if c != "" && !slices.Contains(node.classes, c) {
				node.classes = append(node.classes, c)
			}
		}
	}
	removeClass := func(cls string) {
		for _, c := range strings.Fields(cls) {
			node.classes = slices.DeleteFunc(node.classes, func(x string) bool { return x == c })
		}
	}

	for i, item := range el.Items {
		if item == nil {
			continue
		}
		switch it := item.(type) {
		case view.Attr:
			if isBlockedHarnessAttr(it.Name) {
				continue
			}
			val := it.Value
			if kind := attrKindOf(it.Name); kind != attrKindPlain {
				var keep bool
				if val, keep = sanitizeAttrValue(kind, it.Name, val, it.BypassURLSanitize); !keep {
					continue
				}
			}
			if strings.EqualFold(it.Name, "class") {
				addClass(val)
				continue
			}
			if it.Bool {
				if it.Set {
					node.putBool(it.Name, true)
				}
				continue
			}
			if it.Set {
				node.putAttr(it.Name, val)
				if it.Name == "value" {
					node.value = val
					node.hasValue = true
				}
			}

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
				d.mu.Lock()
				if strings.EqualFold(name, "class") {
					node.classes = nil
					addClass(val)
				} else if val == "" {
					node.dropAttr(name)
				} else {
					node.putAttr(name, val)
					if name == "value" {
						node.value = val
						node.hasValue = true
					}
				}
				d.mu.Unlock()
			})

		case view.DynamicBoolAttr:
			if isBlockedHarnessAttr(it.Name) || it.Eval == nil || laterAttrShadows(el.Items, i, it.Name) {
				continue
			}
			name := it.Name
			eval := it.Eval
			rx.WatchSync(ctx, func(t *rx.Track) {
				on := eval(t)
				d.mu.Lock()
				node.putBool(name, on)
				d.mu.Unlock()
			})

		case view.BindValueItem:
			cp := it
			node.bindVal = &cp
			if cp.Read != nil {
				rx.WatchSync(ctx, func(t *rx.Track) {
					v := cp.Read(t)
					d.mu.Lock()
					node.value = v
					node.hasValue = true
					node.attrs["value"] = v
					d.mu.Unlock()
				})
			}

		case view.BindCheckedItem:
			cp := it
			node.bindChk = &cp
			if cp.Read != nil {
				rx.WatchSync(ctx, func(t *rx.Track) {
					chk := cp.Read(t)
					d.mu.Lock()
					node.checked = chk
					if chk {
						node.bools["checked"] = true
					} else {
						delete(node.bools, "checked")
					}
					d.mu.Unlock()
				})
			}

		case view.BindSelectItem:
			cp := it
			node.bindSel = &cp
			if cp.Read != nil {
				rx.WatchSync(ctx, func(t *rx.Track) {
					v := cp.Read(t)
					d.mu.Lock()
					node.value = v
					node.hasValue = true
					d.mu.Unlock()
				})
			}

		case view.BindFilesItem:
			cp := it
			node.bindFile = &cp

		case view.StyleItem:
			staticStyles = append(staticStyles, it)

		case view.DynamicStyleItem:
			if it.When != nil && it.ClassName != "" {
				cls := it.ClassName
				when := it.When
				rx.WatchSync(ctx, func(t *rx.Track) {
					on := when(t)
					d.mu.Lock()
					if on {
						addClass(cls)
					} else {
						removeClass(cls)
					}
					d.mu.Unlock()
				})
			}

		case view.DynamicCSSVarItem:
			if it.Eval != nil && it.VarName != "" {
				name := it.VarName
				eval := it.Eval
				rx.WatchSync(ctx, func(t *rx.Track) {
					v := eval(t)
					d.mu.Lock()
					node.cssVars[name] = v
					d.mu.Unlock()
				})
			}

		case view.ExternalClassItem:
			if it.ClassName != "" {
				addClass(it.ClassName)
			}

		case view.EventHandler:
			ev := strings.ToLower(it.Event)
			node.events[ev] = append(node.events[ev], d.bindEventHandler(ctx, it))

		case view.RefBinding:
			refs = append(refs, it)

		case view.MountHook:
			mountHooks = append(mountHooks, it)

		case view.UnmountHook:
			unmountHooks = append(unmountHooks, it)

		case view.HeadDirective:
			d.applyHeadDirective(it, ctx)

		case view.GlobalEventHandler:
			d.attachGlobalEvent(ctx, it)

		case view.Node:
			children = append(children, it)
		}
	}

	if len(staticStyles) > 0 {
		if cls, _ := css.MergeSheets(staticStyles...); cls != "" {
			d.mu.Lock()
			if !slices.Contains(node.classes, cls) {
				node.classes = append([]string{cls}, node.classes...)
			}
			d.mu.Unlock()
		}
	}

	d.appendChild(parent, node)

	for _, child := range children {
		d.mountNode(ctx, node, child)
	}

	owner, _ := rx.OwnerFromContext(ctx)
	for _, ref := range refs {
		if ref.Bind != nil {
			rb := ref
			rb.Bind(node.handle)
			if owner != nil {
				owner.OnCleanup(func() {
					rb.Bind(nil)
				})
			}
		}
	}
	for _, uh := range unmountHooks {
		if uh.Fn != nil && owner != nil {
			fn := uh.Fn
			owner.OnCleanup(func() {
				defer func() {
					if rec := recover(); rec != nil {
						owner.ReportError(&app.PanicError{Value: rec})
					}
				}()
				fn(node.handle)
			})
		}
	}
	for _, mh := range mountHooks {
		if mh.Fn != nil {
			fn := mh.Fn
			rx.Effect(ctx, func(effCtx context.Context, _ *rx.Track) {
				fn(effCtx, node.handle)
			})
		}
	}
}
