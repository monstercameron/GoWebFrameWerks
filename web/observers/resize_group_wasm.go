//go:build js && wasm

package observers

import (
	"context"
	"syscall/js"
)

// ResizeGroup watches the size of many elements with one browser
// ResizeObserver, so all changes of a frame arrive together.
type ResizeGroup struct {
	fn     func([]ResizeGroupEntry)
	obs    js.Value
	ids    js.Value // WeakMap from element to ID
	cb     js.Func
	els    map[int]js.Value
	nextID int
	closed bool
}

// ObserveResizeGroup returns an empty ResizeGroup. The browser calls fn after
// layout and before paint, once per frame, with every element whose size
// changed. An element is also reported once after Observe adds it. The group
// stops when ctx ends or its rx.Owner is disposed.
func ObserveResizeGroup(ctx context.Context, fn func(changes []ResizeGroupEntry)) *ResizeGroup {
	g := &ResizeGroup{fn: fn, els: make(map[int]js.Value)}
	ctor := js.Global().Get("ResizeObserver")
	if fn == nil || ctor.Type() != js.TypeFunction {
		g.closed = true
		return g
	}
	g.cb = js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 {
			g.deliver(args[0])
		}
		return nil
	})
	g.ids = js.Global().Get("WeakMap").New()
	g.obs = ctor.New(g.cb)
	registerCleanup(ctx, g.close)
	return g
}

func (g *ResizeGroup) close() {
	if g.closed {
		return
	}
	g.closed = true
	g.obs.Call("disconnect")
	g.cb.Release()
	clear(g.els)
}

func (g *ResizeGroup) deliver(entries js.Value) {
	n := entries.Length()
	changes := make([]ResizeGroupEntry, 0, n)
	for i := range n {
		entry := entries.Index(i)
		id := g.ids.Call("get", entry.Get("target"))
		if id.Type() != js.TypeNumber {
			continue
		}
		// An element can leave the group after its change was queued.
		if _, ok := g.els[id.Int()]; !ok {
			continue
		}
		rect := entry.Get("contentRect")
		changes = append(changes, ResizeGroupEntry{
			ID:   id.Int(),
			Size: SizeEntry{Width: rect.Get("width").Float(), Height: rect.Get("height").Float()},
		})
	}
	if len(changes) > 0 {
		g.fn(changes)
	}
}

// Observe adds el and returns its ID. It accepts the same values as
// ObserveResize, and warns in the console about the others. It returns 0 for
// those, and when el is not mounted, the group has stopped, or the browser has
// no ResizeObserver. Unlike ObserveResize it does not wait for the mount.
func (g *ResizeGroup) Observe(el any) int {
	if g == nil {
		return 0
	}
	jsEl, state := resolveElement(el)
	if state == elementInvalid {
		warnInvalid("ResizeGroup.Observe")
	}
	if state != elementReady || g.closed {
		return 0
	}
	g.nextID++
	id := g.nextID
	g.els[id] = jsEl
	g.ids.Call("set", jsEl, id)
	g.obs.Call("observe", jsEl)
	return id
}

// Unobserve removes the element with the given ID. An unknown ID is ignored.
func (g *ResizeGroup) Unobserve(id int) {
	if g == nil || g.closed {
		return
	}
	if el, ok := g.els[id]; ok {
		delete(g.els, id)
		g.obs.Call("unobserve", el)
	}
}
