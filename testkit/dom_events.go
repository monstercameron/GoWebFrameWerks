//go:build !js || !wasm

package testkit

import (
	"context"

	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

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
	d.globalEvents[key] = append(d.globalEvents[key], globalEventEntry{id: id, handler: gh.Handler})
	d.mu.Unlock()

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
