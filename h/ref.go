package h

import (
	"context"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// ElRef holds a safe, portable reference to a mounted DOM element.
// Calling methods on a nil or unmounted *ElRef is a safe no-op.
type ElRef struct {
	mu     sync.RWMutex
	handle view.ElementHandle
}

// Bind attaches or clears the backing ElementHandle for this ElRef.
func (r *ElRef) Bind(handle view.ElementHandle) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.handle = handle
	r.mu.Unlock()
}

func (r *ElRef) getHandle() view.ElementHandle {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	h := r.handle
	r.mu.RUnlock()
	return h
}

// Focus moves keyboard focus to the referenced element if mounted.
func (r *ElRef) Focus() {
	if h := r.getHandle(); h != nil {
		h.Focus()
	}
}

// Blur removes keyboard focus from the referenced element if mounted.
func (r *ElRef) Blur() {
	if h := r.getHandle(); h != nil {
		h.Blur()
	}
}

// ScrollIntoView scrolls the referenced element into view if mounted.
func (r *ElRef) ScrollIntoView(opts ScrollOpts) {
	if h := r.getHandle(); h != nil {
		h.ScrollIntoView(opts)
	}
}

// ShowModal opens a <dialog> element as a modal if mounted.
func (r *ElRef) ShowModal() {
	if h := r.getHandle(); h != nil {
		h.ShowModal()
	}
}

// Close closes a <dialog> element if mounted.
func (r *ElRef) Close() {
	if h := r.getHandle(); h != nil {
		h.Close()
	}
}

// Select selects all text inside an <input> or <textarea> element if mounted.
func (r *ElRef) Select() {
	if h := r.getHandle(); h != nil {
		h.Select()
	}
}

// BoundingRect returns the element's bounding client rectangle, or zero Rect if unmounted.
func (r *ElRef) BoundingRect() Rect {
	if h := r.getHandle(); h != nil {
		return h.BoundingRect()
	}
	return Rect{}
}

// IsConnected reports whether the referenced element is currently connected to the DOM.
func (r *ElRef) IsConnected() bool {
	if h := r.getHandle(); h != nil {
		return h.IsConnected()
	}
	return false
}

// Ref binds the mounted element into ref and clears it when the owning scope is disposed.
func Ref(ref *ElRef) Item {
	if ref == nil {
		return nil
	}
	return view.RefBinding{
		Bind: ref.Bind,
	}
}

// OnMount registers fn to run post-mount or post-hydration with the owning scope
// context and a bound *ElRef. The *ElRef is automatically cleared when the owning
// rx.Owner disposes so closures cannot retain detached DOM handles past unmount.
func OnMount(fn func(ctx context.Context, el *ElRef)) Item {
	if fn == nil {
		return nil
	}
	return view.MountHook{
		Fn: func(ctx context.Context, handle view.ElementHandle) {
			ref := &ElRef{}
			ref.Bind(handle)
			if o, ok := rx.OwnerFromContext(ctx); ok && o != nil {
				o.OnCleanup(func() {
					ref.Bind(nil)
				})
			}
			fn(ctx, ref)
		},
	}
}
