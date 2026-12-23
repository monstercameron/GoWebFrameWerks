//go:build js && wasm

package a11y

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const focusableSelector = `a[href], area[href], button:not([disabled]), input:not([disabled]):not([type="hidden"]), select:not([disabled]), textarea:not([disabled]), audio[controls], video[controls], details > summary, [tabindex]:not([tabindex="-1"]), [contenteditable="true"]`

var (
	wasmTrapStack  trapStack
	wasmInertRefs  = inertRefCounter[js.Value]{equal: func(a, b js.Value) bool { return a.Equal(b) }}
	wasmScrollLock scrollLockCounter
)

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

	state := getState(ctx)
	// roots are the trapped element and its other parts that are in the page now.
	roots := func() []js.Value {
		out := []js.Value{el}
		for _, r := range state.partRefs(opts.Also) {
			part, ok := r.JS()
			if !ok || part.IsUndefined() || part.IsNull() || !part.Get("isConnected").Truthy() || holdsEither(out, part) {
				continue
			}
			out = append(out, part)
		}
		return out
	}

	var inerted []js.Value
	stopWatch := func() {}
	if opts.InertBackground {
		inerted = acquireInertBackground(doc, roots())
		stopWatch = state.watchTrapParts(func() {
			// Take the new background before giving the old one back, so that
			// what is in both never flickers.
			prev := inerted
			inerted = acquireInertBackground(doc, roots())
			releaseInertBackground(prev)
		})
	}

	scrollLocked := false
	if opts.LockScroll {
		scrollLocked = acquireScrollLock(doc)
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
		// Only form controls have disabled; it is undefined on a div, a link
		// or an SVG element.
		if d := target.Get("disabled"); d.Type() == js.TypeBoolean && d.Bool() {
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

		active := doc.Get("activeElement")
		// A script can dispatch a plain Event that has a key but no shiftKey.
		if handleTrapTab(roots(), active, ev.Get("shiftKey").Truthy()) {
			ev.Call("preventDefault")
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
			stopWatch()
			releaseInertBackground(inerted)
			if scrollLocked {
				releaseScrollLock()
				scrollLocked = false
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

// holdsEither reports whether el contains, or lies in, one of roots.
func holdsEither(roots []js.Value, el js.Value) bool {
	for _, r := range roots {
		if r.Call("contains", el).Bool() || el.Call("contains", r).Bool() {
			return true
		}
	}
	return false
}

// handleTrapTab moves the focus for a Tab press at the edge of one of roots, or
// outside of all of them, and reports whether it did. Within a root the browser
// moves the focus by itself.
func handleTrapTab(roots []js.Value, active js.Value, back bool) bool {
	stops := make([][]js.Value, len(roots))
	counts := make([]int, len(roots))
	at := -1
	for i, root := range roots {
		stops[i] = queryFocusables(root)
		counts[i] = len(stops[i])
		if at < 0 && root.Call("contains", active).Bool() {
			at = i
		}
	}
	if at >= 0 && counts[at] > 0 {
		edge := stops[at][counts[at]-1]
		if back {
			edge = stops[at][0]
		}
		if !active.Equal(edge) && !(back && active.Equal(roots[at])) {
			return false
		}
	}
	next := nextTrapStop(counts, at, back)
	if next < 0 {
		roots[0].Call("focus")
		return true
	}
	target := stops[next][0]
	if back {
		target = stops[next][counts[next]-1]
	}
	target.Call("focus")
	return true
}

func shouldSkipInertSibling(sib js.Value) bool {
	if sib.IsUndefined() || sib.IsNull() {
		return true
	}
	if tn := sib.Get("tagName"); tn.Type() == js.TypeString {
		switch strings.ToLower(tn.String()) {
		case "script", "style", "link":
			return true
		}
	}
	if sib.Call("hasAttribute", "data-fw-a11y-live").Bool() || sib.Call("hasAttribute", OverlayRootAttr).Bool() {
		return true
	}
	return false
}

func readInertSnapshot(sib js.Value) inertSnapshot {
	var snap inertSnapshot
	if v := sib.Get("inert"); v.Type() == js.TypeBoolean {
		snap.wasInert = v.Bool()
	}
	if sib.Call("hasAttribute", "aria-hidden").Bool() {
		snap.hadAriaHidden = true
		if raw := sib.Call("getAttribute", "aria-hidden"); raw.Type() == js.TypeString {
			snap.ariaHidden = raw.String()
		}
	}
	return snap
}

// acquireInertBackground makes everything in the page inert but roots, their
// ancestors and what shouldSkipInertSibling names. It does nothing when roots[0],
// the trapped element, is not in the body.
func acquireInertBackground(doc js.Value, roots []js.Value) []js.Value {
	body := doc.Get("body")
	if body.IsUndefined() || body.IsNull() || roots[0].Equal(body) || !body.Call("contains", roots[0]).Bool() {
		return nil
	}
	var inerted []js.Value
	var walk func(parent js.Value)
	walk = func(parent js.Value) {
		children := parent.Get("children")
		n := children.Get("length").Int()
		for i := range n {
			child := children.Index(i)
			isRoot, holdsRoot := false, false
			for _, r := range roots {
				if r.Equal(child) {
					isRoot = true
				} else if child.Call("contains", r).Bool() {
					holdsRoot = true
				}
			}
			switch {
			case isRoot:
			case holdsRoot:
				walk(child)
			case !shouldSkipInertSibling(child):
				if _, first := wasmInertRefs.acquire(child, readInertSnapshot); first {
					child.Set("inert", true)
					child.Call("setAttribute", "aria-hidden", "true")
				}
				inerted = append(inerted, child)
			}
		}
	}
	walk(body)
	return inerted
}

func releaseInertBackground(inerted []js.Value) {
	for _, sib := range inerted {
		if sib.IsUndefined() || sib.IsNull() {
			continue
		}
		snap, restore := wasmInertRefs.release(sib)
		if !restore {
			continue
		}
		sib.Set("inert", snap.wasInert)
		if snap.hadAriaHidden {
			sib.Call("setAttribute", "aria-hidden", snap.ariaHidden)
		} else {
			sib.Call("removeAttribute", "aria-hidden")
		}
	}
}

func acquireScrollLock(doc js.Value) bool {
	body := doc.Get("body")
	docEl := doc.Get("documentElement")
	hasBody := !body.IsUndefined() && !body.IsNull()
	hasDocEl := !docEl.IsUndefined() && !docEl.IsNull()
	if !hasBody && !hasDocEl {
		return false
	}
	if _, first := wasmScrollLock.acquire(func() scrollLockSnapshot {
		var snap scrollLockSnapshot
		if hasBody {
			if st := body.Get("style"); !st.IsUndefined() && !st.IsNull() {
				if ov := st.Get("overflow"); ov.Type() == js.TypeString {
					snap.bodyOverflow = ov.String()
				}
			}
		}
		if hasDocEl {
			if st := docEl.Get("style"); !st.IsUndefined() && !st.IsNull() {
				if ov := st.Get("overflow"); ov.Type() == js.TypeString {
					snap.docOverflow = ov.String()
				}
			}
		}
		return snap
	}); first {
		if hasBody {
			if st := body.Get("style"); !st.IsUndefined() && !st.IsNull() {
				st.Set("overflow", "hidden")
			}
		}
		if hasDocEl {
			if st := docEl.Get("style"); !st.IsUndefined() && !st.IsNull() {
				st.Set("overflow", "hidden")
			}
		}
	}
	return true
}

func releaseScrollLock() {
	snap, restore := wasmScrollLock.release()
	if !restore {
		return
	}
	doc, ok := getDocument()
	if !ok {
		return
	}
	if body := doc.Get("body"); !body.IsUndefined() && !body.IsNull() {
		if st := body.Get("style"); !st.IsUndefined() && !st.IsNull() {
			st.Set("overflow", snap.bodyOverflow)
		}
	}
	if docEl := doc.Get("documentElement"); !docEl.IsUndefined() && !docEl.IsNull() {
		if st := docEl.Get("style"); !st.IsUndefined() && !st.IsNull() {
			st.Set("overflow", snap.docOverflow)
		}
	}
}

func isInertOrHidden(node js.Value) bool {
	if node.IsUndefined() || node.IsNull() {
		return true
	}
	if node.Call("hasAttribute", "hidden").Bool() {
		return true
	}
	if closest := node.Get("closest"); closest.Type() == js.TypeFunction {
		if inert := node.Call("closest", "[inert]"); !inert.IsUndefined() && !inert.IsNull() {
			return true
		}
	}
	if node.Call("getClientRects").Get("length").Int() == 0 {
		return true
	}
	return isComputedHidden(node)
}

func isComputedHidden(node js.Value) (hidden bool) {
	defer func() {
		if recover() != nil {
			hidden = false
		}
	}()
	win := js.Global()
	if win.Get("getComputedStyle").Type() != js.TypeFunction {
		return false
	}
	style := win.Call("getComputedStyle", node)
	if style.IsUndefined() || style.IsNull() {
		return false
	}
	if d := style.Get("display"); d.Type() == js.TypeString && d.String() == "none" {
		return true
	}
	if v := style.Get("visibility"); v.Type() == js.TypeString {
		s := v.String()
		return s == "hidden" || s == "collapse"
	}
	return false
}

func isElementFocusable(el js.Value) bool {
	if el.IsUndefined() || el.IsNull() {
		return false
	}
	if el.Get("focus").Type() != js.TypeFunction {
		return false
	}
	if d := el.Get("disabled"); d.Type() == js.TypeBoolean && d.Bool() {
		return false
	}
	if isInertOrHidden(el) {
		return false
	}
	if matches := el.Get("matches"); matches.Type() == js.TypeFunction && el.Call("matches", focusableSelector).Bool() {
		if ti := el.Get("tabIndex"); ti.Type() == js.TypeNumber && ti.Int() < 0 {
			return false
		}
		if raw := el.Call("getAttribute", "tabindex"); raw.Type() == js.TypeString && raw.String() == "-1" {
			return false
		}
		return true
	}
	if el.Call("hasAttribute", "tabindex").Bool() {
		return true
	}
	return false
}

func platformFocusFirst(ref *h.ElRef) bool {
	if ref == nil {
		return false
	}
	el, ok := ref.JS()
	if !ok || el.IsUndefined() || el.IsNull() {
		return false
	}
	if c := el.Get("isConnected"); c.Type() == js.TypeBoolean && !c.Bool() {
		return false
	}
	if focusables := queryFocusables(el); len(focusables) > 0 {
		if focusables[0].Get("focus").Type() == js.TypeFunction {
			focusables[0].Call("focus")
			return true
		}
	}
	if isElementFocusable(el) {
		el.Call("focus")
		return true
	}
	return false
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
		if isInertOrHidden(node) {
			continue
		}
		out = append(out, node)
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
	if title := documentTitle(doc); title != "" {
		Announce(ctx, title, Polite)
	}
}

// documentTitle returns document.title, or "" when it is not a string.
// js.Value.String yields "<undefined>" for a missing title, which would be
// announced to screen readers as text.
func documentTitle(doc js.Value) string {
	t := doc.Get("title")
	if t.Type() != js.TypeString {
		return ""
	}
	return t.String()
}
