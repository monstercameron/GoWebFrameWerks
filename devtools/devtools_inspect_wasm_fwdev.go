//go:build fwdev && js && wasm

package devtools

import (
	"strconv"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

func (s *wasmSession) inspectElement(el js.Value) (res js.Value) {
	defer func() {
		if recover() != nil {
			res = js.Null()
		}
	}()
	if !isJSObject(el) {
		return js.Null()
	}

	cur := el
	for depth := 0; depth < maxInspectDepth && isJSObject(cur); depth++ {
		if isJSObject(s.ownerMap) && isJSWeakMapKey(cur) {
			stored := s.ownerMap.Call("get", cur)
			if isJSObject(stored) {
				meta := jsToOwnerMeta(stored)
				return ownerMetaToJS(s.global, meta, cur)
			}
		}
		if cur.Get("getAttribute").Type() == js.TypeFunction {
			attr := cur.Call("getAttribute", "data-fw-owner")
			if attr.Type() == js.TypeString && attr.String() != "" {
				if id, err := strconv.ParseUint(attr.String(), 10, 64); err == nil {
					if comp, ok := devhook.ComponentByID(id); ok {
						return ownerMetaToJS(s.global, devhook.OwnerMeta{
							ID:       id,
							Name:     comp.Name,
							ParentID: comp.ParentID,
						}, cur)
					}
				}
				return ownerMetaToJS(s.global, devhook.OwnerMeta{
					Name: attr.String(),
				}, cur)
			}
		}
		cur = cur.Get("parentElement")
	}
	return js.Null()
}

func (s *wasmSession) highlightElement(el js.Value) bool {
	defer func() { _ = recover() }()

	if !isJSObject(el) {
		s.clearHighlight()
		return false
	}
	if el.Get("getBoundingClientRect").Type() != js.TypeFunction {
		return false
	}
	return s.highlightRect(el.Call("getBoundingClientRect"))
}

// highlightRect outlines a viewport box that has left, top, width and height.
func (s *wasmSession) highlightRect(rect js.Value) bool {
	doc := s.global.Get("document")
	if !isJSObject(doc) || !isJSObject(rect) {
		return false
	}
	host := doc.Get("body")
	if !isJSObject(host) {
		host = doc.Get("documentElement")
	}
	if !isJSObject(host) {
		return false
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return false
	}
	hl := s.highlightEl
	s.mu.Unlock()

	if !isJSObject(hl) {
		newHL := doc.Call("createElement", "div")
		newHL.Call("setAttribute", "data-fw-devtools-overlay", "true")
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			removeDOMNode(newHL)
			return false
		}
		if isJSObject(s.highlightEl) {
			hl = s.highlightEl
			s.mu.Unlock()
			removeDOMNode(newHL)
		} else {
			s.highlightEl = newHL
			hl = newHL
			s.mu.Unlock()
		}
	}

	applyOverlayRectStyle(hl, rect, "#0ea5e9", "rgba(14, 165, 233, 0.15)", "2147483647", "3px")
	if !isJSObject(hl.Get("parentNode")) {
		host.Call("appendChild", hl)
	}
	return true
}

func (s *wasmSession) clearHighlight() {
	s.mu.Lock()
	hl := s.highlightEl
	s.highlightEl = js.Undefined()
	s.mu.Unlock()
	removeDOMNode(hl)
}

func (s *wasmSession) flashElement(el js.Value, label string) {
	defer func() { _ = recover() }()

	if !isJSObject(el) || el.Get("getBoundingClientRect").Type() != js.TypeFunction {
		return
	}
	doc := s.global.Get("document")
	if !isJSObject(doc) {
		return
	}
	host := doc.Get("body")
	if !isJSObject(host) {
		host = doc.Get("documentElement")
	}
	if !isJSObject(host) {
		return
	}
	rect := el.Call("getBoundingClientRect")
	if !isJSObject(rect) {
		return
	}

	flashEl := doc.Call("createElement", "div")
	flashEl.Call("setAttribute", "data-fw-devtools-flash", "true")
	if label != "" {
		flashEl.Call("setAttribute", "data-fw-devtools-label", label)
	}
	applyOverlayRectStyle(flashEl, rect, "#06b6d4", "rgba(6, 182, 212, 0.12)", "2147483646", "2px")
	host.Call("appendChild", flashEl)

	entry := &flashEntry{el: flashEl}
	entry.fn = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		s.mu.Lock()
		if entry.done {
			s.mu.Unlock()
			return nil
		}
		entry.done = true
		for i, fe := range s.flashes {
			if fe == entry {
				s.flashes = append(s.flashes[:i], s.flashes[i+1:]...)
				break
			}
		}
		s.mu.Unlock()

		removeDOMNode(entry.el)
		entry.fn.Release()
		return nil
	})

	var timerID js.Value
	timerOK := false
	func() {
		defer func() { _ = recover() }()
		timerID = s.global.Call("setTimeout", entry.fn, flashDurationMs)
		timerOK = true
	}()
	if !timerOK {
		removeDOMNode(flashEl)
		entry.fn.Release()
		return
	}

	s.mu.Lock()
	if s.closed || entry.done {
		alreadyDone := entry.done
		entry.done = true
		s.mu.Unlock()
		if !alreadyDone {
			safeCall(s.global, "clearTimeout", timerID)
			removeDOMNode(flashEl)
			entry.fn.Release()
		}
		return
	}
	entry.timerID = timerID
	s.flashes = append(s.flashes, entry)
	s.mu.Unlock()
}

func applyOverlayRectStyle(el, rect js.Value, borderColor, bgColor, zIndex, radius string) {
	style := el.Get("style")
	if !isJSObject(style) || style.Get("setProperty").Type() != js.TypeFunction {
		return
	}
	style.Call("setProperty", "position", "fixed")
	style.Call("setProperty", "pointer-events", "none")
	style.Call("setProperty", "z-index", zIndex)
	style.Call("setProperty", "box-sizing", "border-box")
	style.Call("setProperty", "border", "2px solid "+borderColor)
	style.Call("setProperty", "background", bgColor)
	style.Call("setProperty", "border-radius", radius)
	style.Call("setProperty", "top", strconv.FormatFloat(jsNum(rect.Get("top")), 'f', 2, 64)+"px")
	style.Call("setProperty", "left", strconv.FormatFloat(jsNum(rect.Get("left")), 'f', 2, 64)+"px")
	style.Call("setProperty", "width", strconv.FormatFloat(jsNum(rect.Get("width")), 'f', 2, 64)+"px")
	style.Call("setProperty", "height", strconv.FormatFloat(jsNum(rect.Get("height")), 'f', 2, 64)+"px")
}
