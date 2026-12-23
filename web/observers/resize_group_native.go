//go:build !js || !wasm

package observers

import (
	"context"
	"sync"
)

// ResizeGroup watches the size of many elements with one browser
// ResizeObserver, so all changes of a frame arrive together. Off the browser it
// reports what Mocks.TriggerResize sends.
type ResizeGroup struct {
	mocks  *Mocks
	fn     func([]ResizeGroupEntry)
	mu     sync.Mutex
	els    map[int]any
	nextID int
	closed bool
}

// ObserveResizeGroup returns an empty ResizeGroup. The browser calls fn after
// layout and before paint, once per frame, with every element whose size
// changed. An element is also reported once after Observe adds it. The group
// stops when ctx ends or its rx.Owner is disposed.
func ObserveResizeGroup(ctx context.Context, fn func(changes []ResizeGroupEntry)) *ResizeGroup {
	g := &ResizeGroup{mocks: mocksFromContext(ctx), fn: fn, els: make(map[int]any), closed: fn == nil}
	if g.closed {
		return g
	}
	g.mocks.mu.Lock()
	if g.mocks.resizeGroups == nil {
		g.mocks.resizeGroups = make(map[*ResizeGroup]struct{})
	}
	g.mocks.resizeGroups[g] = struct{}{}
	g.mocks.mu.Unlock()
	registerCleanup(ctx, g.close)
	return g
}

func (g *ResizeGroup) close() {
	g.mocks.mu.Lock()
	delete(g.mocks.resizeGroups, g)
	g.mocks.mu.Unlock()
	g.mu.Lock()
	g.closed = true
	clear(g.els)
	g.mu.Unlock()
}

// Observe adds el and returns its ID. It accepts the same values as
// ObserveResize, and refuses the others in the same way. In the browser it also
// returns 0 when el is not mounted or there is no ResizeObserver. It returns 0
// when the group has stopped.
func (g *ResizeGroup) Observe(el any) int {
	if g == nil || !observable("ResizeGroup.Observe", el) {
		return 0
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return 0
	}
	g.nextID++
	g.els[g.nextID] = el
	return g.nextID
}

// Unobserve removes the element with the given ID. An unknown ID is ignored.
func (g *ResizeGroup) Unobserve(id int) {
	if g == nil {
		return
	}
	g.mu.Lock()
	delete(g.els, id)
	g.mu.Unlock()
}

func (g *ResizeGroup) trigger(el any, size SizeEntry) {
	g.mu.Lock()
	var changes []ResizeGroupEntry
	for id, observed := range g.els {
		if observed == el {
			changes = append(changes, ResizeGroupEntry{ID: id, Size: size})
		}
	}
	g.mu.Unlock()
	if len(changes) > 0 {
		g.fn(changes)
	}
}
