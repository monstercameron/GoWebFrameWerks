//go:build js && wasm

package app

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// attachGate holds the mount hooks of elements that are built while some
// ancestor is still outside the page. A tree is assembled bottom-up: children
// are mounted into a parent that is itself not inserted yet (a template's
// content, or an element created for the purpose). An OnMount hook that ran at
// that moment would see an element with no layout, and a Web Animation it
// started would belong to the inert template document and never play. So every
// hook is queued while a mount is in progress and runs, in order, once the
// outermost mount has inserted its tree.
//
// The gate is per runtime, so concurrent SSR renders and several apps on one
// page stay independent; Wasm runs one goroutine at a time through a mount, so
// it needs no lock.
type attachGate struct {
	depth int
	queue []func()
}

// beginBuild marks the start of a mount that inserts into a parent.
func (rt *wasmRuntime) beginBuild() { rt.attach.depth++ }

// endBuild ends a mount. When it was the outermost one and finished normally,
// the queued hooks run now that the tree is in the page; after a panic the
// queue is dropped, because the owners of the half-built tree are disposed by
// whoever recovers.
func (rt *wasmRuntime) endBuild(ok bool) {
	g := &rt.attach
	g.depth--
	if g.depth > 0 {
		return
	}
	if !ok {
		clear(g.queue)
		g.queue = g.queue[:0]
		return
	}
	// A hook may mount more content, which queues and flushes on its own, and a
	// hook that sets a signal can reach this function again, so take the batch
	// off the gate before running it.
	for len(g.queue) > 0 {
		q := g.queue
		g.queue = nil
		for i, fn := range q {
			q[i] = nil
			fn()
		}
	}
}

// afterAttach runs fn once the tree being mounted is in the page: at once when
// no mount is in progress (the parent is already live), else after the
// outermost mount inserts its tree.
func (rt *wasmRuntime) afterAttach(fn func()) {
	if rt.attach.depth == 0 {
		fn()
		return
	}
	rt.attach.queue = append(rt.attach.queue, fn)
}

// afterAttachMounts queues the mount hooks of one element for afterAttach,
// skipping them when the element's owner is disposed before they run.
func (rt *wasmRuntime) afterAttachMounts(ctx context.Context, owner *rx.Owner, mounts []view.MountHook, run func(context.Context, view.MountHook)) {
	if len(mounts) == 0 {
		return
	}
	rt.afterAttach(func() {
		for _, mh := range mounts {
			if owner != nil && owner.Disposed() {
				return
			}
			run(ctx, mh)
		}
	})
}
