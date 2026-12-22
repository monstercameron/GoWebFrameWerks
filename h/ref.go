package h

import (
	"context"
	"strconv"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// ElRef holds a safe, portable reference to a mounted DOM element.
// Calling methods on a nil or unmounted *ElRef is a safe no-op.
type ElRef struct {
	mu       sync.RWMutex
	handle   view.ElementHandle
	captured map[int]view.PointerCaptureHandle
}

// Bind attaches or clears the backing ElementHandle for this ElRef.
func (r *ElRef) Bind(handle view.ElementHandle) {
	if r == nil {
		return
	}
	r.mu.Lock()
	var captured map[int]view.PointerCaptureHandle
	if handle == nil {
		captured = r.captured
		r.captured = nil
	}
	r.handle = handle
	r.mu.Unlock()
	for id, pc := range captured {
		pc.ReleasePointerCapture(id)
	}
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

// ScrollTop returns the element's own vertical scroll offset, or zero when unavailable.
func (r *ElRef) ScrollTop() float64 {
	if h := r.scrollHandle(); h != nil {
		return h.ScrollTop()
	}
	return 0
}

// ClientHeight returns the element's visible content height, or zero when unavailable.
func (r *ElRef) ClientHeight() float64 {
	if h := r.scrollHandle(); h != nil {
		return h.ClientHeight()
	}
	return 0
}

// ScrollHeight returns the element's total scrollable content height, or zero when unavailable.
func (r *ElRef) ScrollHeight() float64 {
	if h := r.scrollHandle(); h != nil {
		return h.ScrollHeight()
	}
	return 0
}

// SetScrollTop sets this element's own vertical scroll offset without scrolling ancestors.
func (r *ElRef) SetScrollTop(top float64) {
	if h := r.scrollHandle(); h != nil {
		h.SetScrollTop(top)
	}
}

func (r *ElRef) scrollHandle() view.ScrollHandle {
	h := r.getHandle()
	sh, _ := h.(view.ScrollHandle)
	return sh
}

// ShowModal opens a <dialog> element as a modal if mounted. It does nothing on
// any other element.
func (r *ElRef) ShowModal() {
	if h := r.getHandle(); h != nil {
		h.ShowModal()
	}
}

// Close closes a <dialog> element if mounted. It does nothing on any other
// element.
func (r *ElRef) Close() {
	if h := r.getHandle(); h != nil {
		h.Close()
	}
}

// Select selects all text inside an <input> or <textarea> element if mounted.
// It does nothing on any other element, such as a contenteditable <div>.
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

// SetPointerCapture asks the browser to route later pointer events for pointerID
// to the referenced element, so a drag keeps reporting after the pointer leaves
// it. It reports whether capture was granted. It returns false when r is nil or
// unbound, the element is detached, the platform has no pointer capture, or
// pointerID is not an active pointer. Capture is also lost when the element is
// removed; OnLostPointerCapture reports that loss.
func (r *ElRef) SetPointerCapture(pointerID int) bool {
	if pc := r.pointerCaptureHandle(); pc != nil {
		if !pc.SetPointerCapture(pointerID) {
			return false
		}
		r.mu.Lock()
		bound := r.handle != nil
		if bound {
			if r.captured == nil {
				r.captured = make(map[int]view.PointerCaptureHandle)
			}
			r.captured[pointerID] = pc
		}
		r.mu.Unlock()
		if !bound {
			pc.ReleasePointerCapture(pointerID)
			return false
		}
		return true
	}
	return false
}

// ReleasePointerCapture releases capture for pointerID if the referenced element
// holds it. It is nil-safe and unmounted-safe; releasing capture that is not held
// is a no-op.
func (r *ElRef) ReleasePointerCapture(pointerID int) {
	if pc := r.pointerCaptureHandle(); pc != nil {
		pc.ReleasePointerCapture(pointerID)
		if r != nil {
			r.mu.Lock()
			delete(r.captured, pointerID)
			r.mu.Unlock()
		}
	}
}

// HasPointerCapture reports whether the referenced element currently captures
// pointerID. It returns false when r is nil, unbound or detached.
func (r *ElRef) HasPointerCapture(pointerID int) bool {
	if pc := r.pointerCaptureHandle(); pc != nil {
		return pc.HasPointerCapture(pointerID)
	}
	return false
}

func (r *ElRef) pointerCaptureHandle() view.PointerCaptureHandle {
	h := r.getHandle()
	if h == nil {
		return nil
	}
	pc, _ := h.(view.PointerCaptureHandle)
	return pc
}

func (r *ElRef) queryHandle() view.DOMQueryHandle {
	h := r.getHandle()
	if h == nil {
		return nil
	}
	qh, _ := h.(view.DOMQueryHandle)
	return qh
}

func newElRef(handle view.ElementHandle) *ElRef {
	if handle == nil {
		return nil
	}
	ref := &ElRef{}
	ref.Bind(handle)
	return ref
}

// AddClass adds one or more CSS classes to the referenced element if mounted.
// It is nil-safe, unmounted-safe, and returns r for fluent chaining.
func (r *ElRef) AddClass(classes ...string) *ElRef {
	if qh := r.queryHandle(); qh != nil && len(classes) > 0 {
		qh.AddClass(classes...)
	}
	return r
}

// RemoveClass removes one or more CSS classes from the referenced element if mounted.
// It is nil-safe, unmounted-safe, and returns r for fluent chaining.
func (r *ElRef) RemoveClass(classes ...string) *ElRef {
	if qh := r.queryHandle(); qh != nil && len(classes) > 0 {
		qh.RemoveClass(classes...)
	}
	return r
}

// ToggleClass toggles a single CSS class on the referenced element if mounted.
// It is nil-safe, unmounted-safe, and returns r for fluent chaining.
func (r *ElRef) ToggleClass(class string) *ElRef {
	if qh := r.queryHandle(); qh != nil && class != "" {
		qh.ToggleClass(class)
	}
	return r
}

// HasClass reports whether the referenced element has CSS class.
func (r *ElRef) HasClass(class string) bool {
	if qh := r.queryHandle(); qh != nil && class != "" {
		return qh.HasClass(class)
	}
	return false
}

// Data returns the value of the data-<key> attribute on the referenced element,
// or "" if unmounted or absent.
func (r *ElRef) Data(key string) string {
	if qh := r.queryHandle(); qh != nil && key != "" {
		v, _ := qh.GetAttr("data-" + key)
		return v
	}
	return ""
}

// DataInt parses the data-<key> attribute as a base-10 integer.
func (r *ElRef) DataInt(key string) (int, bool) {
	s := r.Data(key)
	if s == "" {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, false
	}
	return n, true
}

// SetData sets the data-<key> attribute to value on the referenced element if mounted.
// It is nil-safe, unmounted-safe, and returns r for fluent chaining.
func (r *ElRef) SetData(key, value string) *ElRef {
	if qh := r.queryHandle(); qh != nil && key != "" {
		qh.SetAttr("data-"+key, value)
	}
	return r
}

// Closest returns a bound *ElRef for the nearest ancestor (including this element)
// matching selector, or nil if unmounted or not found.
func (r *ElRef) Closest(selector string) *ElRef {
	if qh := r.queryHandle(); qh != nil && selector != "" {
		return newElRef(qh.Closest(selector))
	}
	return nil
}

// Find returns a bound *ElRef for the first descendant matching selector,
// or nil if unmounted or not found.
func (r *ElRef) Find(selector string) *ElRef {
	if qh := r.queryHandle(); qh != nil && selector != "" {
		return newElRef(qh.Find(selector))
	}
	return nil
}

// FindAll returns bound *ElRef handles for all descendants matching selector,
// or nil if unmounted or no elements match.
func (r *ElRef) FindAll(selector string) []*ElRef {
	if qh := r.queryHandle(); qh != nil && selector != "" {
		handles := qh.FindAll(selector)
		if len(handles) == 0 {
			return nil
		}
		out := make([]*ElRef, len(handles))
		for i, h := range handles {
			out[i] = newElRef(h)
		}
		return out
	}
	return nil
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

// OnUnmount registers fn to run just before the element is detached from the DOM,
// while the element handle is still live and connected (and before any h.Ref on
// the element is unbound). The *ElRef passed to fn is cleared automatically when
// fn returns.
func OnUnmount(fn func(el *ElRef)) Item {
	if fn == nil {
		return nil
	}
	return view.UnmountHook{
		Fn: func(handle view.ElementHandle) {
			ref := &ElRef{}
			ref.Bind(handle)
			defer ref.Bind(nil)
			fn(ref)
		},
	}
}
