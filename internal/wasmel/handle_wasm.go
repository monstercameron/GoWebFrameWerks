//go:build js && wasm

package wasmel

import (
	"strings"
	"sync"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// Handle implements view.ElementHandle and view.DOMQueryHandle over a browser
// js.Value element without requiring any package init registration.
type Handle struct {
	el js.Value
}

// New wraps el in a *Handle.
func New(el js.Value) *Handle {
	return &Handle{el: el}
}

var (
	_ view.ElementHandle        = (*Handle)(nil)
	_ view.DOMQueryHandle       = (*Handle)(nil)
	_ view.PointerCaptureHandle = (*Handle)(nil)
)

// DocumentDelegator returns a view.DocumentDelegator backed by the browser
// document. Called lazily from h.DelegateDocument so apps that never call
// h.DelegateDocument can dead-code-eliminate document delegation completely.
func DocumentDelegator() view.DocumentDelegator {
	return func(event, selector string, fn func(view.EventData, view.ElementHandle)) func() {
		doc := safeGetJS(js.Global(), "document")
		if jsNil(doc) {
			return func() {}
		}
		return (&Handle{el: doc}).AddDelegatedListener(event, selector, fn)
	}
}

func jsNil(v js.Value) bool {
	return v.IsUndefined() || v.IsNull()
}

func safeGetJS(obj js.Value, prop string) (val js.Value) {
	defer func() {
		if recover() != nil {
			val = js.Undefined()
		}
	}()
	if jsNil(obj) {
		return js.Undefined()
	}
	return obj.Get(prop)
}

// JSString returns v as a Go string when v is a JS string, or "".
func JSString(v js.Value) string {
	if v.Type() == js.TypeString {
		return v.String()
	}
	return ""
}

// JSBool returns v as a Go bool when v is a JS boolean, or false.
func JSBool(v js.Value) bool {
	if v.Type() == js.TypeBoolean {
		return v.Bool()
	}
	return false
}

// JSInt returns v as a Go int when v is a JS number, or 0.
func JSInt(v js.Value) int {
	if v.Type() == js.TypeNumber {
		return v.Int()
	}
	return 0
}

// JSFloat returns v as a Go float64 when v is a JS number, or 0.
func JSFloat(v js.Value) float64 {
	if v.Type() == js.TypeNumber {
		return v.Float()
	}
	return 0
}

// callIfPresent calls a method that only some elements have, such as select,
// and does nothing on an element without it. js.Value.Call would panic there.
func (h *Handle) callIfPresent(method string) {
	if safeGetJS(h.el, method).Type() == js.TypeFunction {
		h.el.Call(method)
	}
}

// Focus moves keyboard focus to the element.
func (h *Handle) Focus() { h.callIfPresent("focus") }

// Blur removes keyboard focus from the element.
func (h *Handle) Blur() { h.callIfPresent("blur") }

// ScrollIntoView scrolls the element into view using opts.
func (h *Handle) ScrollIntoView(opts view.ScrollOpts) {
	if jsNil(h.el) {
		return
	}
	if opts.Behavior == "" && opts.Block == "" && opts.Inline == "" {
		h.el.Call("scrollIntoView")
		return
	}
	o := js.Global().Get("Object").New()
	if opts.Behavior != "" {
		o.Set("behavior", opts.Behavior)
	}
	if opts.Block != "" {
		o.Set("block", opts.Block)
	}
	if opts.Inline != "" {
		o.Set("inline", opts.Inline)
	}
	h.el.Call("scrollIntoView", o)
}

// ScrollTop returns the element's own vertical scroll offset.
func (h *Handle) ScrollTop() float64 { return JSFloat(safeGetJS(h.el, "scrollTop")) }

// ClientHeight returns the element's visible content height.
func (h *Handle) ClientHeight() float64 { return JSFloat(safeGetJS(h.el, "clientHeight")) }

// ScrollHeight returns the element's total scrollable content height.
func (h *Handle) ScrollHeight() float64 { return JSFloat(safeGetJS(h.el, "scrollHeight")) }

// SetScrollTop changes only this element's vertical scroll offset.
func (h *Handle) SetScrollTop(top float64) {
	if !jsNil(h.el) {
		h.el.Set("scrollTop", top)
	}
}

// ShowModal opens the element as a modal dialog.
func (h *Handle) ShowModal() { h.callIfPresent("showModal") }

// Close closes the element as a dialog.
func (h *Handle) Close() { h.callIfPresent("close") }

// Select selects the element text.
func (h *Handle) Select() { h.callIfPresent("select") }

// BoundingRect returns the bounding client rectangle of the element.
func (h *Handle) BoundingRect() view.Rect {
	if jsNil(h.el) {
		return view.Rect{}
	}
	r := h.el.Call("getBoundingClientRect")
	return view.Rect{
		Top:    JSFloat(r.Get("top")),
		Left:   JSFloat(r.Get("left")),
		Right:  JSFloat(r.Get("right")),
		Bottom: JSFloat(r.Get("bottom")),
		Width:  JSFloat(r.Get("width")),
		Height: JSFloat(r.Get("height")),
	}
}

// IsConnected reports whether the element is attached to the document.
func (h *Handle) IsConnected() bool {
	if jsNil(h.el) {
		return false
	}
	return JSBool(h.el.Get("isConnected"))
}

// RawJS returns the underlying JavaScript value and true, or nil and false when it is unavailable.
func (h *Handle) RawJS() (any, bool) {
	if jsNil(h.el) {
		return nil, false
	}
	return h.el, true
}

// SetPointerCapture calls setPointerCapture on a connected element. The browser
// throws when pointerID is not an active pointer; that is reported as false.
func (h *Handle) SetPointerCapture(pointerID int) (ok bool) {
	if !h.capturable() {
		return false
	}
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	h.el.Call("setPointerCapture", pointerID)
	return true
}

// ReleasePointerCapture releases capture only when this element holds it, because
// the browser throws for a pointer that is not captured by the element.
func (h *Handle) ReleasePointerCapture(pointerID int) {
	if !h.HasPointerCapture(pointerID) {
		return
	}
	defer func() { _ = recover() }() // Pointer may end between the check and the call.
	h.el.Call("releasePointerCapture", pointerID)
}

// HasPointerCapture reports whether this element captures pointerID.
func (h *Handle) HasPointerCapture(pointerID int) bool {
	if !h.capturable() {
		return false
	}
	return JSBool(h.el.Call("hasPointerCapture", pointerID))
}

// capturable reports whether h wraps a connected element that can take capture.
func (h *Handle) capturable() bool {
	return !jsNil(h.el) && JSBool(h.el.Get("isConnected"))
}

// AddClass adds the given CSS classes to the element.
func (h *Handle) AddClass(classes ...string) {
	if jsNil(h.el) || len(classes) == 0 {
		return
	}
	cl := safeGetJS(h.el, "classList")
	if jsNil(cl) {
		return
	}
	for _, raw := range classes {
		for _, c := range strings.Fields(raw) {
			if c != "" {
				cl.Call("add", c)
			}
		}
	}
}

// RemoveClass removes the given CSS classes from the element.
func (h *Handle) RemoveClass(classes ...string) {
	if jsNil(h.el) || len(classes) == 0 {
		return
	}
	cl := safeGetJS(h.el, "classList")
	if jsNil(cl) {
		return
	}
	for _, raw := range classes {
		for _, c := range strings.Fields(raw) {
			if c != "" {
				cl.Call("remove", c)
			}
		}
	}
}

// ToggleClass toggles class on the element.
func (h *Handle) ToggleClass(class string) {
	if jsNil(h.el) || class == "" {
		return
	}
	cl := safeGetJS(h.el, "classList")
	if !jsNil(cl) {
		cl.Call("toggle", class)
	}
}

// HasClass reports whether the element has class.
func (h *Handle) HasClass(class string) bool {
	if jsNil(h.el) || class == "" {
		return false
	}
	cl := safeGetJS(h.el, "classList")
	if jsNil(cl) {
		return false
	}
	return JSBool(cl.Call("contains", class))
}

// GetAttr returns the value of attribute name and whether it is set.
func (h *Handle) GetAttr(name string) (string, bool) {
	if jsNil(h.el) || name == "" {
		return "", false
	}
	hasFn := safeGetJS(h.el, "hasAttribute")
	if hasFn.Type() == js.TypeFunction && !JSBool(h.el.Call("hasAttribute", name)) {
		return "", false
	}
	v := h.el.Call("getAttribute", name)
	if jsNil(v) {
		return "", false
	}
	return JSString(v), true
}

// SetAttr sets attribute name to value.
func (h *Handle) SetAttr(name, value string) {
	if jsNil(h.el) || name == "" {
		return
	}
	h.el.Call("setAttribute", name, value)
}

// Dataset returns the element dataset as a map.
func (h *Handle) Dataset() map[string]string {
	if jsNil(h.el) {
		return nil
	}
	attrs := safeGetJS(h.el, "attributes")
	if jsNil(attrs) {
		return nil
	}
	n := JSInt(attrs.Get("length"))
	if n == 0 {
		return nil
	}
	var out map[string]string
	for i := 0; i < n; i++ {
		attr := attrs.Index(i)
		if jsNil(attr) {
			continue
		}
		name := JSString(attr.Get("name"))
		if strings.HasPrefix(name, "data-") {
			if out == nil {
				out = make(map[string]string, 4)
			}
			out[strings.TrimPrefix(name, "data-")] = JSString(attr.Get("value"))
		}
	}
	return out
}

// Closest returns the nearest ancestor matching selector, or nil.
func (h *Handle) Closest(selector string) view.ElementHandle {
	if jsNil(h.el) || selector == "" {
		return nil
	}
	var matched js.Value
	ok := false
	func() {
		defer func() {
			if recover() != nil {
				ok = false
			}
		}()
		matched = h.el.Call("closest", selector)
		ok = !jsNil(matched)
	}()
	if !ok {
		return nil
	}
	return &Handle{el: matched}
}

// Matches reports whether the element matches selector.
func (h *Handle) Matches(selector string) bool {
	if jsNil(h.el) || selector == "" {
		return false
	}
	res := false
	func() {
		defer func() {
			if recover() != nil {
				res = false
			}
		}()
		res = JSBool(h.el.Call("matches", selector))
	}()
	return res
}

// Find returns the first descendant matching selector, or nil.
func (h *Handle) Find(selector string) view.ElementHandle {
	if jsNil(h.el) || selector == "" {
		return nil
	}
	var matched js.Value
	ok := false
	func() {
		defer func() {
			if recover() != nil {
				ok = false
			}
		}()
		matched = h.el.Call("querySelector", selector)
		ok = !jsNil(matched)
	}()
	if !ok {
		return nil
	}
	return &Handle{el: matched}
}

// FindAll returns every descendant matching selector.
func (h *Handle) FindAll(selector string) []view.ElementHandle {
	if jsNil(h.el) || selector == "" {
		return nil
	}
	var list js.Value
	ok := false
	func() {
		defer func() {
			if recover() != nil {
				ok = false
			}
		}()
		list = h.el.Call("querySelectorAll", selector)
		ok = !jsNil(list)
	}()
	if !ok {
		return nil
	}
	n := JSInt(list.Get("length"))
	if n == 0 {
		return nil
	}
	out := make([]view.ElementHandle, 0, n)
	for i := 0; i < n; i++ {
		el := list.Index(i)
		if !jsNil(el) {
			out = append(out, &Handle{el: el})
		}
	}
	return out
}

// AddListener attaches fn to event on the element and returns a func that removes it.
func (h *Handle) AddListener(event string, fn func(view.EventData), capture bool) func() {
	if jsNil(h.el) || event == "" || fn == nil {
		return func() {}
	}
	var once sync.Once
	cb := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 {
			return nil
		}
		ev := args[0]
		target := safeGetJS(ev, "target")
		if jsNil(target) {
			target = h.el
		}
		stopped := false
		fn(SnapshotEventData(ev, target, &stopped))
		return nil
	})
	h.el.Call("addEventListener", event, cb, capture)
	return func() {
		once.Do(func() {
			defer func() { _ = recover() }()
			h.el.Call("removeEventListener", event, cb, capture)
			cb.Release()
		})
	}
}

// AddDelegatedListener attaches fn to event for descendants matching selector and returns a func that removes it.
func (h *Handle) AddDelegatedListener(event, selector string, fn func(view.EventData, view.ElementHandle)) func() {
	if jsNil(h.el) || event == "" || selector == "" || fn == nil {
		return func() {}
	}
	var once sync.Once
	container := h.el
	cb := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 {
			return nil
		}
		ev := args[0]
		target := safeGetJS(ev, "target")
		if jsNil(target) {
			return nil
		}
		if nt := safeGetJS(target, "nodeType"); nt.Type() == js.TypeNumber && nt.Int() != 1 {
			target = safeGetJS(target, "parentElement")
			if jsNil(target) {
				return nil
			}
		}
		var matched js.Value
		found := false
		func() {
			defer func() {
				if recover() != nil {
					found = false
				}
			}()
			closestFn := target.Get("closest")
			if closestFn.Type() != js.TypeFunction {
				return
			}
			matched = target.Call("closest", selector)
			found = !jsNil(matched)
		}()
		if !found {
			return nil
		}
		if !container.Equal(matched) {
			if containsFn := safeGetJS(container, "contains"); containsFn.Type() == js.TypeFunction {
				if !JSBool(container.Call("contains", matched)) {
					return nil
				}
			}
		}
		stopped := false
		data := SnapshotEventData(ev, matched, &stopped)
		fn(data, &Handle{el: matched})
		return nil
	})
	container.Call("addEventListener", event, cb, false)
	return func() {
		once.Do(func() {
			defer func() { _ = recover() }()
			container.Call("removeEventListener", event, cb, false)
			cb.Release()
		})
	}
}

// editableEventTarget reports whether the event's own target is editable. The
// real target is read from ev so document-level listeners, whose target
// argument is the document, still see the focused field. isContentEditable is
// the browser's effective value, so descendants of a contenteditable host count.
func editableEventTarget(ev, fallback js.Value) bool {
	t := safeGetJS(ev, "target")
	if jsNil(t) {
		t = fallback
	}
	if jsNil(t) {
		return false
	}
	switch strings.ToUpper(JSString(safeGetJS(t, "tagName"))) {
	case "INPUT", "TEXTAREA", "SELECT":
		return true
	}
	return JSBool(safeGetJS(t, "isContentEditable"))
}

// SnapshotEventData captures browser DOM Event properties into view.EventData.
func SnapshotEventData(ev, target js.Value, stopped *bool) view.EventData {
	evType := JSString(ev.Get("type"))
	d := view.EventData{
		Type:             evType,
		Value:            JSString(target.Get("value")),
		Checked:          JSBool(target.Get("checked")),
		Key:              JSString(ev.Get("key")),
		Code:             JSString(ev.Get("code")),
		CtrlKey:          JSBool(ev.Get("ctrlKey")),
		MetaKey:          JSBool(ev.Get("metaKey")),
		ShiftKey:         JSBool(ev.Get("shiftKey")),
		AltKey:           JSBool(ev.Get("altKey")),
		Button:           JSInt(ev.Get("button")),
		ClientX:          JSFloat(ev.Get("clientX")),
		ClientY:          JSFloat(ev.Get("clientY")),
		DefaultPrevented: JSBool(ev.Get("defaultPrevented")),
		RawVal:           ev,
	}

	// Populate specialized properties strictly by event family so common
	// keyboard/input events avoid extra JS interop crossings.
	switch {
	case evType == "click" || evType == "dblclick" || evType == "auxclick" || evType == "contextmenu" ||
		strings.HasPrefix(evType, "mouse"):
		snapshotMouseFields(&d, ev)
		if evType == "click" || evType == "auxclick" || evType == "contextmenu" {
			// These are PointerEvents. A browser that still sends a MouseEvent has
			// neither field, which reads as 0 and "".
			d.PointerID = JSInt(ev.Get("pointerId"))
			d.PointerType = JSString(ev.Get("pointerType"))
		}

	case strings.HasPrefix(evType, "pointer") || evType == "gotpointercapture" || evType == "lostpointercapture":
		snapshotMouseFields(&d, ev)
		d.PointerID = JSInt(ev.Get("pointerId"))
		d.PointerType = JSString(ev.Get("pointerType"))
		d.Pressure = JSFloat(ev.Get("pressure"))

	case evType == "wheel":
		snapshotMouseFields(&d, ev)
		d.DeltaX = JSFloat(ev.Get("deltaX"))
		d.DeltaY = JSFloat(ev.Get("deltaY"))
		d.DeltaZ = JSFloat(ev.Get("deltaZ"))
		d.DeltaMode = JSInt(ev.Get("deltaMode"))

	case strings.HasPrefix(evType, "key"):
		d.Repeat = JSBool(ev.Get("repeat"))
		d.IsComposing = JSBool(ev.Get("isComposing"))
		d.TargetEditable = editableEventTarget(ev, target)

	case evType == "input" || evType == "beforeinput" || strings.HasPrefix(evType, "composition"):
		d.IsComposing = JSBool(ev.Get("isComposing"))

	case evType == "change":
		d.FilesCount = jsFilesCount(target.Get("files"))

	case strings.HasPrefix(evType, "touch"):
		if touches := ev.Get("touches"); !touches.IsUndefined() && !touches.IsNull() {
			d.TouchCount = JSInt(touches.Get("length"))
		}

	case evType == "paste" || evType == "copy" || evType == "cut":
		if cd := ev.Get("clipboardData"); !cd.IsUndefined() && !cd.IsNull() {
			d.DataText = jsPlainTextData(cd)
			d.FilesCount = jsFilesCount(cd.Get("files"))
		}

	case evType == "drop" || strings.HasPrefix(evType, "drag"):
		snapshotMouseFields(&d, ev)
		if dt := ev.Get("dataTransfer"); !dt.IsUndefined() && !dt.IsNull() {
			d.DataText = jsPlainTextData(dt)
			d.FilesCount = jsFilesCount(dt.Get("files"))
		}

	case evType == "scroll" || evType == "scrollend":
		top := target.Get("scrollTop")
		left := target.Get("scrollLeft")
		if top.Type() != js.TypeNumber && left.Type() != js.TypeNumber {
			if se := target.Get("scrollingElement"); !se.IsUndefined() && !se.IsNull() {
				top = se.Get("scrollTop")
				left = se.Get("scrollLeft")
			}
		}
		d.ScrollTop = JSFloat(top)
		d.ScrollLeft = JSFloat(left)

	case evType == "toggle":
		// <details> and <dialog> expose a boolean open property; reading it at
		// dispatch time gives the final state even after rapid changes.
		if open := target.Get("open"); open.Type() == js.TypeBoolean {
			d.HasOpen = true
			d.Open = open.Bool()
		}

	case strings.HasPrefix(evType, "transition"):
		d.PropertyName = JSString(ev.Get("propertyName"))

	case strings.HasPrefix(evType, "animation"):
		d.AnimationName = JSString(ev.Get("animationName"))
	}

	d.PreventFn = func() {
		if !ev.IsUndefined() && !ev.IsNull() {
			ev.Call("preventDefault")
		}
	}
	d.StopFn = func() {
		*stopped = true
		if !ev.IsUndefined() && !ev.IsNull() {
			ev.Call("stopPropagation")
		}
	}
	return d
}

func snapshotMouseFields(d *view.EventData, ev js.Value) {
	d.Buttons = JSInt(ev.Get("buttons"))
	d.Detail = JSInt(ev.Get("detail"))
	d.PageX = JSFloat(ev.Get("pageX"))
	d.PageY = JSFloat(ev.Get("pageY"))
	d.ScreenX = JSFloat(ev.Get("screenX"))
	d.ScreenY = JSFloat(ev.Get("screenY"))
	d.OffsetX = JSFloat(ev.Get("offsetX"))
	d.OffsetY = JSFloat(ev.Get("offsetY"))
	d.MovementX = JSFloat(ev.Get("movementX"))
	d.MovementY = JSFloat(ev.Get("movementY"))
}

func jsPlainTextData(transfer js.Value) string {
	if transfer.Get("getData").Type() != js.TypeFunction {
		return ""
	}
	return JSString(transfer.Call("getData", "text/plain"))
}

func jsFilesCount(files js.Value) int {
	if files.IsUndefined() || files.IsNull() {
		return 0
	}
	return JSInt(files.Get("length"))
}
