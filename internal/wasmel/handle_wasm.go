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

// New wraps el in a Handle.
func New(el js.Value) Handle {
	return Handle{el: el}
}

var (
	_ view.ElementHandle  = Handle{}
	_ view.DOMQueryHandle = Handle{}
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
		return Handle{el: doc}.AddDelegatedListener(event, selector, fn)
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

func jsString(v js.Value) string {
	if v.Type() == js.TypeString {
		return v.String()
	}
	return ""
}

func jsBool(v js.Value) bool {
	if v.Type() == js.TypeBoolean {
		return v.Bool()
	}
	return false
}

func jsInt(v js.Value) int {
	if v.Type() == js.TypeNumber {
		return v.Int()
	}
	return 0
}

func jsFloat(v js.Value) float64 {
	if v.Type() == js.TypeNumber {
		return v.Float()
	}
	return 0
}

func (h Handle) Focus() {
	if !jsNil(h.el) {
		h.el.Call("focus")
	}
}

func (h Handle) Blur() {
	if !jsNil(h.el) {
		h.el.Call("blur")
	}
}

func (h Handle) ScrollIntoView(opts view.ScrollOpts) {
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

func (h Handle) ShowModal() {
	if !jsNil(h.el) {
		h.el.Call("showModal")
	}
}

func (h Handle) Close() {
	if !jsNil(h.el) {
		h.el.Call("close")
	}
}

func (h Handle) Select() {
	if !jsNil(h.el) {
		h.el.Call("select")
	}
}

func (h Handle) BoundingRect() view.Rect {
	if jsNil(h.el) {
		return view.Rect{}
	}
	r := h.el.Call("getBoundingClientRect")
	return view.Rect{
		Top:    jsFloat(r.Get("top")),
		Left:   jsFloat(r.Get("left")),
		Right:  jsFloat(r.Get("right")),
		Bottom: jsFloat(r.Get("bottom")),
		Width:  jsFloat(r.Get("width")),
		Height: jsFloat(r.Get("height")),
	}
}

func (h Handle) IsConnected() bool {
	if jsNil(h.el) {
		return false
	}
	return jsBool(h.el.Get("isConnected"))
}

func (h Handle) RawJS() (any, bool) {
	if jsNil(h.el) {
		return nil, false
	}
	return h.el, true
}

func (h Handle) AddClass(classes ...string) {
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

func (h Handle) RemoveClass(classes ...string) {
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

func (h Handle) ToggleClass(class string) {
	if jsNil(h.el) || class == "" {
		return
	}
	cl := safeGetJS(h.el, "classList")
	if !jsNil(cl) {
		cl.Call("toggle", class)
	}
}

func (h Handle) HasClass(class string) bool {
	if jsNil(h.el) || class == "" {
		return false
	}
	cl := safeGetJS(h.el, "classList")
	if jsNil(cl) {
		return false
	}
	return jsBool(cl.Call("contains", class))
}

func (h Handle) GetAttr(name string) (string, bool) {
	if jsNil(h.el) || name == "" {
		return "", false
	}
	hasFn := safeGetJS(h.el, "hasAttribute")
	if hasFn.Type() == js.TypeFunction && !jsBool(h.el.Call("hasAttribute", name)) {
		return "", false
	}
	v := h.el.Call("getAttribute", name)
	if jsNil(v) {
		return "", false
	}
	return jsString(v), true
}

func (h Handle) SetAttr(name, value string) {
	if jsNil(h.el) || name == "" {
		return
	}
	h.el.Call("setAttribute", name, value)
}

func (h Handle) Dataset() map[string]string {
	if jsNil(h.el) {
		return nil
	}
	attrs := safeGetJS(h.el, "attributes")
	if jsNil(attrs) {
		return nil
	}
	n := jsInt(attrs.Get("length"))
	if n == 0 {
		return nil
	}
	var out map[string]string
	for i := 0; i < n; i++ {
		attr := attrs.Index(i)
		if jsNil(attr) {
			continue
		}
		name := jsString(attr.Get("name"))
		if strings.HasPrefix(name, "data-") {
			if out == nil {
				out = make(map[string]string, 4)
			}
			out[strings.TrimPrefix(name, "data-")] = jsString(attr.Get("value"))
		}
	}
	return out
}

func (h Handle) Closest(selector string) view.ElementHandle {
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
	return Handle{el: matched}
}

func (h Handle) Matches(selector string) bool {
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
		res = jsBool(h.el.Call("matches", selector))
	}()
	return res
}

func (h Handle) Find(selector string) view.ElementHandle {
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
	return Handle{el: matched}
}

func (h Handle) FindAll(selector string) []view.ElementHandle {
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
	n := jsInt(list.Get("length"))
	if n == 0 {
		return nil
	}
	out := make([]view.ElementHandle, 0, n)
	for i := 0; i < n; i++ {
		el := list.Index(i)
		if !jsNil(el) {
			out = append(out, Handle{el: el})
		}
	}
	return out
}

func (h Handle) AddListener(event string, fn func(view.EventData), capture bool) func() {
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

func (h Handle) AddDelegatedListener(event, selector string, fn func(view.EventData, view.ElementHandle)) func() {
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
				if !jsBool(container.Call("contains", matched)) {
					return nil
				}
			}
		}
		stopped := false
		data := SnapshotEventData(ev, matched, &stopped)
		fn(data, Handle{el: matched})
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

// SnapshotEventData captures browser DOM Event properties into view.EventData.
func SnapshotEventData(ev, target js.Value, stopped *bool) view.EventData {
	evType := jsString(ev.Get("type"))
	d := view.EventData{
		Type:             evType,
		Value:            jsString(target.Get("value")),
		Checked:          jsBool(target.Get("checked")),
		Key:              jsString(ev.Get("key")),
		Code:             jsString(ev.Get("code")),
		CtrlKey:          jsBool(ev.Get("ctrlKey")),
		MetaKey:          jsBool(ev.Get("metaKey")),
		ShiftKey:         jsBool(ev.Get("shiftKey")),
		AltKey:           jsBool(ev.Get("altKey")),
		Button:           jsInt(ev.Get("button")),
		ClientX:          jsFloat(ev.Get("clientX")),
		ClientY:          jsFloat(ev.Get("clientY")),
		DefaultPrevented: jsBool(ev.Get("defaultPrevented")),
		RawVal:           ev,
	}

	// Populate specialized properties strictly by event family so common
	// keyboard/input events avoid extra JS interop crossings.
	switch {
	case evType == "click" || evType == "dblclick" || evType == "auxclick" || evType == "contextmenu" ||
		strings.HasPrefix(evType, "mouse"):
		snapshotMouseFields(&d, ev)

	case strings.HasPrefix(evType, "pointer") || evType == "gotpointercapture" || evType == "lostpointercapture":
		snapshotMouseFields(&d, ev)
		d.PointerID = jsInt(ev.Get("pointerId"))
		d.PointerType = jsString(ev.Get("pointerType"))
		d.Pressure = jsFloat(ev.Get("pressure"))

	case evType == "wheel":
		snapshotMouseFields(&d, ev)
		d.DeltaX = jsFloat(ev.Get("deltaX"))
		d.DeltaY = jsFloat(ev.Get("deltaY"))
		d.DeltaZ = jsFloat(ev.Get("deltaZ"))
		d.DeltaMode = jsInt(ev.Get("deltaMode"))

	case strings.HasPrefix(evType, "key"):
		d.Repeat = jsBool(ev.Get("repeat"))
		d.IsComposing = jsBool(ev.Get("isComposing"))

	case evType == "input" || evType == "beforeinput" || strings.HasPrefix(evType, "composition"):
		d.IsComposing = jsBool(ev.Get("isComposing"))

	case evType == "change":
		d.FilesCount = jsFilesCount(target.Get("files"))

	case strings.HasPrefix(evType, "touch"):
		if touches := ev.Get("touches"); !touches.IsUndefined() && !touches.IsNull() {
			d.TouchCount = jsInt(touches.Get("length"))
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
		d.ScrollTop = jsFloat(top)
		d.ScrollLeft = jsFloat(left)

	case strings.HasPrefix(evType, "transition"):
		d.PropertyName = jsString(ev.Get("propertyName"))

	case strings.HasPrefix(evType, "animation"):
		d.AnimationName = jsString(ev.Get("animationName"))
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
	d.Buttons = jsInt(ev.Get("buttons"))
	d.Detail = jsInt(ev.Get("detail"))
	d.PageX = jsFloat(ev.Get("pageX"))
	d.PageY = jsFloat(ev.Get("pageY"))
	d.ScreenX = jsFloat(ev.Get("screenX"))
	d.ScreenY = jsFloat(ev.Get("screenY"))
	d.OffsetX = jsFloat(ev.Get("offsetX"))
	d.OffsetY = jsFloat(ev.Get("offsetY"))
	d.MovementX = jsFloat(ev.Get("movementX"))
	d.MovementY = jsFloat(ev.Get("movementY"))
}

func jsPlainTextData(transfer js.Value) string {
	if transfer.Get("getData").Type() != js.TypeFunction {
		return ""
	}
	return jsString(transfer.Call("getData", "text/plain"))
}

func jsFilesCount(files js.Value) int {
	if files.IsUndefined() || files.IsNull() {
		return 0
	}
	return jsInt(files.Get("length"))
}
