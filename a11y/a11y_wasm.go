//go:build js && wasm

package a11y

import (
	"context"
	"sync"
	"sync/atomic"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const focusableSelector = `a[href], area[href], button:not([disabled]), input:not([disabled]):not([type="hidden"]), select:not([disabled]), textarea:not([disabled]), details > summary, [tabindex]:not([tabindex="-1"]), [contenteditable="true"]`

var wasmTrapStack trapStack

type liveRegion struct {
	el       js.Value
	timerSet bool
	timerID  js.Value
	timerFn  js.Func
}

type platformState struct {
	mu        sync.Mutex
	polite    liveRegion
	assertive liveRegion
}

func (p *platformState) dispose() {
	p.mu.Lock()
	defer p.mu.Unlock()
	disposeLiveRegion(&p.polite)
	disposeLiveRegion(&p.assertive)
}

func disposeLiveRegion(r *liveRegion) {
	if r.timerSet {
		js.Global().Call("clearTimeout", r.timerID)
		r.timerFn.Release()
		r.timerSet = false
		r.timerID = js.Value{}
	}
	if !r.el.IsUndefined() && !r.el.IsNull() {
		r.el.Call("remove")
		r.el = js.Value{}
	}
}

func getDocument() (js.Value, bool) {
	doc := js.Global().Get("document")
	if doc.IsUndefined() || doc.IsNull() {
		return js.Value{}, false
	}
	return doc, true
}

func ensureLiveRegion(doc js.Value, r *liveRegion, politeness Politeness) (js.Value, bool) {
	if !r.el.IsUndefined() && !r.el.IsNull() && r.el.Get("isConnected").Bool() {
		return r.el, true
	}
	body := doc.Get("body")
	if body.IsUndefined() || body.IsNull() {
		return js.Value{}, false
	}

	live := "polite"
	role := "status"
	if politeness == Assertive {
		live = "assertive"
		role = "alert"
	}

	el := doc.Call("createElement", "div")
	el.Call("setAttribute", "aria-live", live)
	el.Call("setAttribute", "role", role)
	el.Call("setAttribute", "aria-atomic", "true")
	el.Call("setAttribute", "data-fw-a11y-live", live)

	st := el.Get("style")
	st.Set("position", "absolute")
	st.Set("width", "1px")
	st.Set("height", "1px")
	st.Set("padding", "0")
	st.Set("margin", "-1px")
	st.Set("overflow", "hidden")
	st.Set("clip", "rect(0, 0, 0, 0)")
	st.Set("whiteSpace", "nowrap")
	st.Set("border", "0")

	body.Call("appendChild", el)
	r.el = el
	return el, true
}

func platformAnnounce(ctx context.Context, msg string, politeness Politeness) {
	doc, ok := getDocument()
	if !ok {
		return
	}
	s := getState(ctx)
	if s == nil {
		return
	}

	s.platform.mu.Lock()
	defer s.platform.mu.Unlock()

	reg := &s.platform.polite
	if politeness == Assertive {
		reg = &s.platform.assertive
	}

	el, ok := ensureLiveRegion(doc, reg, politeness)
	if !ok {
		return
	}

	if reg.timerSet {
		js.Global().Call("clearTimeout", reg.timerID)
		reg.timerFn.Release()
		reg.timerSet = false
		reg.timerID = js.Value{}
	}

	// Clear first and populate on a fresh macrotask so screen readers
	// re-announce even identical consecutive messages.
	el.Set("textContent", "")
	var fn js.Func
	fn = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		el.Set("textContent", msg)
		s.platform.mu.Lock()
		if reg.timerSet {
			reg.timerFn.Release()
			reg.timerSet = false
			reg.timerID = js.Value{}
		}
		s.platform.mu.Unlock()
		return nil
	})
	reg.timerFn = fn
	reg.timerSet = true
	reg.timerID = js.Global().Call("setTimeout", fn, 16)
}

func platformFocusTrap(ctx context.Context, ref *h.ElRef, opts FocusTrapOpts) func() {
	doc, ok := getDocument()
	if !ok || ref == nil {
		return func() {}
	}
	el, ok := ref.JS()
	if !ok || el.IsUndefined() || el.IsNull() {
		return func() {}
	}

	var prevActive js.Value
	if opts.RestoreFocus {
		prevActive = doc.Get("activeElement")
	}

	var inerted []js.Value
	if opts.InertBackground {
		body := doc.Get("body")
		if !body.IsUndefined() && !body.IsNull() {
			children := body.Get("children")
			n := children.Get("length").Int()
			for i := 0; i < n; i++ {
				sib := children.Index(i)
				if sib.Equal(el) || sib.Call("contains", el).Bool() {
					continue
				}
				if sib.Call("hasAttribute", "data-fw-a11y-live").Bool() {
					continue
				}
				if !sib.Get("inert").Bool() {
					sib.Set("inert", true)
					inerted = append(inerted, sib)
				}
			}
		}
	}

	tryFocusInitial := func() bool {
		if opts.InitialFocus == nil {
			return false
		}
		target, ok := opts.InitialFocus.JS()
		if !ok || target.IsUndefined() || target.IsNull() {
			return false
		}
		if !target.Get("isConnected").Bool() {
			return false
		}
		if !target.Equal(el) && !el.Call("contains", target).Bool() {
			return false
		}
		if target.Get("disabled").Bool() {
			return false
		}
		if target.Get("focus").Type() != js.TypeFunction {
			return false
		}
		target.Call("focus")
		return true
	}

	focusedInitial := tryFocusInitial()
	if !focusedInitial {
		focusables := queryFocusables(el)
		if len(focusables) > 0 {
			focusables[0].Call("focus")
		} else {
			if !el.Call("hasAttribute", "tabindex").Bool() {
				el.Call("setAttribute", "tabindex", "-1")
			}
			el.Call("focus")
		}
	}

	trapEntry := wasmTrapStack.push()
	var released atomic.Bool
	if opts.InitialFocus != nil && !focusedInitial {
		rx.AfterCommit(ctx, func() {
			if released.Load() {
				return
			}
			tryFocusInitial()
		})
	}

	keydownFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 {
			return nil
		}
		ev := args[0]
		key := ev.Get("key").String()
		if key == "Escape" {
			if ev.Get("defaultPrevented").Bool() || !wasmTrapStack.isTop(trapEntry) {
				return nil
			}
			if opts.OnEscape != nil {
				ev.Call("preventDefault")
				ev.Call("stopImmediatePropagation")
				opts.OnEscape()
			}
			return nil
		}
		if key != "Tab" {
			return nil
		}
		if !wasmTrapStack.isTop(trapEntry) {
			return nil
		}

		items := queryFocusables(el)
		if len(items) == 0 {
			ev.Call("preventDefault")
			el.Call("focus")
			return nil
		}

		first := items[0]
		last := items[len(items)-1]
		active := doc.Get("activeElement")
		shift := ev.Get("shiftKey").Bool()

		if shift {
			if active.Equal(first) || active.Equal(el) || !el.Call("contains", active).Bool() {
				ev.Call("preventDefault")
				last.Call("focus")
			}
			return nil
		}
		if active.Equal(last) || !el.Call("contains", active).Bool() {
			ev.Call("preventDefault")
			first.Call("focus")
		}
		return nil
	})
	doc.Call("addEventListener", "keydown", keydownFn)

	var once sync.Once
	release := func() {
		once.Do(func() {
			released.Store(true)
			wasmTrapStack.remove(trapEntry)
			doc.Call("removeEventListener", "keydown", keydownFn)
			keydownFn.Release()
			for _, sib := range inerted {
				if !sib.IsUndefined() && !sib.IsNull() {
					sib.Set("inert", false)
				}
			}
			if opts.RestoreFocus && !prevActive.IsUndefined() && !prevActive.IsNull() {
				if prevActive.Get("isConnected").Bool() && prevActive.Get("focus").Type() == js.TypeFunction {
					prevActive.Call("focus")
				}
			}
			// Drop JS DOM references immediately so closures cannot pin detached nodes.
			inerted = nil
			prevActive = js.Undefined()
			el = js.Undefined()
			trapEntry = nil
		})
	}

	if o, ok := rx.OwnerFromContext(ctx); ok {
		o.OnCleanup(release)
	}
	return release
}

func queryFocusables(root js.Value) []js.Value {
	list := root.Call("querySelectorAll", focusableSelector)
	n := list.Get("length").Int()
	if n == 0 {
		return nil
	}
	out := make([]js.Value, 0, n)
	for i := 0; i < n; i++ {
		node := list.Index(i)
		if ti := node.Get("tabIndex"); ti.Type() == js.TypeNumber && ti.Int() < 0 {
			continue
		}
		if raw := node.Call("getAttribute", "tabindex"); raw.Type() == js.TypeString && raw.String() == "-1" {
			continue
		}
		if node.Call("getClientRects").Get("length").Int() > 0 {
			out = append(out, node)
		}
	}
	return out
}

func platformMoveFocusOnRoute(ctx context.Context, targetSelector string) {
	doc, ok := getDocument()
	if !ok {
		return
	}
	var el js.Value
	if targetSelector != "" {
		el = doc.Call("querySelector", targetSelector)
	}
	if el.IsUndefined() || el.IsNull() {
		el = doc.Call("querySelector", "main, [role='main'], h1")
	}
	if !el.IsUndefined() && !el.IsNull() {
		if !el.Call("hasAttribute", "tabindex").Bool() {
			el.Call("setAttribute", "tabindex", "-1")
		}
		el.Call("focus")
	}
	if title := doc.Get("title").String(); title != "" {
		Announce(ctx, title, Polite)
	}
}
