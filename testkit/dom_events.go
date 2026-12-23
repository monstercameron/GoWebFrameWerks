//go:build !js || !wasm

package testkit

import (
	"context"

	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/routerbridge"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// mountFragmentItem handles an item of an h.Fragment that is not a node. It
// reports whether it did; the caller mounts or hydrates nodes itself. An item
// that needs an element has none here and is logged, as a development build of
// the client does.
func (d *TestDOM) mountFragmentItem(ctx context.Context, item view.Item) bool {
	switch it := item.(type) {
	case view.HeadDirective:
		d.applyHeadDirective(it, ctx)
		return true
	case view.GlobalEventHandler:
		d.attachGlobalEvent(ctx, it)
		return true
	}
	if what := view.FragmentDrops(item); what != "" {
		d.t.Logf("testkit: an h.Fragment has no element, so %s in it has no effect", what)
		return true
	}
	return false
}

func (d *TestDOM) attachGlobalEvent(ctx context.Context, gh view.GlobalEventHandler) {
	if gh.Handler.Event == "" || gh.Handler.Fn == nil {
		return
	}
	key := gh.Target + ":" + strings.ToLower(gh.Handler.Event)
	id := d.nextID.Add(1)
	d.mu.Lock()
	if d.globalEvents == nil {
		d.globalEvents = make(map[string][]globalEventEntry)
	}
	handler := gh.Handler
	if isActive := routerbridge.ActiveGuard(ctx); isActive != nil && handler.Fn != nil {
		origFn := handler.Fn
		handler.Fn = func(data view.EventData) {
			if !isActive() {
				return
			}
			origFn(data)
		}
	}
	d.globalEvents[key] = append(d.globalEvents[key], globalEventEntry{id: id, handler: handler})
	d.mu.Unlock()
	if gh.OnAttach != nil {
		gh.OnAttach(ctx)
	}

	if o, ok := rx.OwnerFromContext(ctx); ok && o != nil {
		o.OnCleanup(func() {
			d.mu.Lock()
			list := d.globalEvents[key]
			for i := range list {
				if list[i].id == id {
					d.globalEvents[key] = append(list[:i], list[i+1:]...)
					break
				}
			}
			d.mu.Unlock()
		})
	}
}

// DispatchDocumentEvent dispatches a document-level event registered via
// h.OnDocument and flushes reactive updates.
func (d *TestDOM) DispatchDocumentEvent(name string, data view.EventData) bool {
	return d.dispatchGlobalEvent("document", name, data)
}

// DispatchWindowEvent dispatches a window-level event registered via
// h.OnWindow and flushes reactive updates.
func (d *TestDOM) DispatchWindowEvent(name string, data view.EventData) bool {
	return d.dispatchGlobalEvent("window", name, data)
}

func (d *TestDOM) dispatchGlobalEvent(target, name string, data view.EventData) bool {
	var prevented, stopped bool
	name = strings.ToLower(name)
	data.Type = name
	data.PreventFn = func() {
		prevented = true
		data.DefaultPrevented = true
	}
	data.StopFn = func() {
		stopped = true
	}
	data.DropEffectFn = d.setDropEffect
	if data.DataTypes == "" {
		data.DataTypes = impliedDataTypes(data)
	}
	d.settle()
	key := target + ":" + name
	d.mu.RLock()
	if isKeyboardEvent(name) && !data.TargetEditable && d.focused != nil && connectedLocked(d.focused, d.root) {
		data.TargetEditable = editableNodeLocked(d.focused)
	}
	entries := append([]globalEventEntry(nil), d.globalEvents[key]...)
	d.mu.RUnlock()
	for _, ent := range entries {
		if ent.handler.Fn == nil {
			continue // the client attaches nothing for a handler without a function
		}
		if ent.handler.Prevent {
			prevented = true
			data.DefaultPrevented = true
		}
		if ent.handler.Stop {
			stopped = true
		}
		if ent.handler.Fn != nil {
			ent.handler.Fn(data)
		}
		if stopped {
			break
		}
	}
	d.Flush()
	return prevented
}

// FocusedID returns the id attribute of the currently focused element in
// TestDOM, or "" if no element is focused.
func (d *TestDOM) FocusedID() string {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.focused == nil {
		return ""
	}
	return d.focused.attrs["id"]
}
