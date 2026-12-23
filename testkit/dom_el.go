//go:build !js || !wasm

package testkit

import (
	"slices"

	"strings"

	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
)

// TestEl wraps a queried headless DOM element for assertions and interactions.
type TestEl struct {
	t    testing.TB
	dom  *TestDOM
	node *domNode
	desc string
	// again repeats the query that found node, under dom.mu, and drawings is the
	// number of drawings by other goroutines at the time; see refresh.
	again    func() *domNode
	drawings uint64
}

// refresh waits until no other goroutine is drawing the page. When one drew it
// since the query and took the element out, refresh repeats the query. A test
// cannot know of such a drawing: in a browser it is over before anybody can
// look, so a query and the press that follows see the same page. An element
// that the test itself had removed stays removed.
func (e *TestEl) refresh() {
	if e == nil || e.dom == nil || e.node == nil {
		return
	}
	e.dom.settle()
	if e.again == nil || e.dom.foreignDrawings() == e.drawings {
		return
	}
	e.dom.mu.RLock()
	defer e.dom.mu.RUnlock()
	for n := e.node; n != nil; n = n.parent {
		if n == e.dom.root {
			return
		}
	}
	if n := e.again(); n != nil {
		e.node = n
	}
}

func (e *TestEl) mustExist(op string) {
	e.t.Helper()
	if e == nil || e.node == nil {
		if e != nil && e.t != nil {
			e.t.Fatalf("testkit: %s on missing element (%s)", op, e.desc)
		}
	}
	e.refresh()
}

// Exists reports whether the queried element was found in the DOM.
func (e *TestEl) Exists() bool {
	return e != nil && e.node != nil
}

// Text returns the element's text content.
func (e *TestEl) Text() string {
	if !e.Exists() {
		return ""
	}
	e.dom.mu.RLock()
	defer e.dom.mu.RUnlock()
	return nodeText(e.node)
}

// Attr returns the named attribute value and whether it is present.
func (e *TestEl) Attr(name string) (string, bool) {
	if !e.Exists() {
		return "", false
	}
	e.dom.mu.RLock()
	defer e.dom.mu.RUnlock()
	if strings.EqualFold(name, "class") {
		if len(e.node.classes) == 0 {
			return "", false
		}
		return strings.Join(e.node.classes, " "), true
	}
	if k, ok := foldKey(e.node.attrs, name); ok {
		return e.node.attrs[k], true
	}
	if k, ok := foldKey(e.node.bools, name); ok && e.node.bools[k] {
		return "", true
	}
	return "", false
}

// HasClass reports whether the element has CSS class cls.
func (e *TestEl) HasClass(cls string) bool {
	if !e.Exists() {
		return false
	}
	e.dom.mu.RLock()
	defer e.dom.mu.RUnlock()
	return slices.Contains(e.node.classes, cls)
}

// Value returns the current value of an input, textarea, or select element.
func (e *TestEl) Value() string {
	if !e.Exists() {
		return ""
	}
	e.dom.mu.RLock()
	defer e.dom.mu.RUnlock()
	if e.node.hasValue {
		return e.node.value
	}
	return e.node.attrs["value"]
}

// Checked returns the current checked state of a checkbox or radio input.
func (e *TestEl) Checked() bool {
	if !e.Exists() {
		return false
	}
	e.dom.mu.RLock()
	defer e.dom.mu.RUnlock()
	return e.node.checked || e.node.bools["checked"]
}

// CSSVar returns the value of a bound CSS custom property (e.g. "--bar-w")
// on the element and whether it is present.
func (e *TestEl) CSSVar(name string) (string, bool) {
	if !e.Exists() {
		return "", false
	}
	e.dom.mu.RLock()
	defer e.dom.mu.RUnlock()
	v, ok := e.node.cssVars[name]
	return v, ok
}

func isNonBubblingEvent(name string) bool {
	switch name {
	case "mouseenter", "mouseleave", "pointerenter", "pointerleave",
		"focus", "blur",
		"close", "cancel", "invalid", "scroll", "scrollend", "resize", "selectionchange",
		"load", "error", "abort", "loadstart", "loadend", "progress",
		"toggle", "beforetoggle",
		"play", "pause", "ended", "playing", "waiting", "seeking", "seeked",
		"timeupdate", "durationchange", "loadedmetadata", "loadeddata",
		"canplay", "canplaythrough", "ratechange", "volumechange",
		"stalled", "suspend", "emptied":
		return true
	default:
		return false
	}
}

func mouseButtonsMask(button int) int {
	switch button {
	case h.MouseButtonPrimary:
		return h.MouseButtonsPrimary
	case h.MouseButtonAuxiliary:
		return h.MouseButtonsAuxiliary
	case h.MouseButtonSecondary:
		return h.MouseButtonsSecondary
	case h.MouseButtonBack:
		return h.MouseButtonsBack
	case h.MouseButtonForward:
		return h.MouseButtonsForward
	default:
		return 0
	}
}

// isKeyboardEvent reports whether the lower-cased DOM event name belongs to
// the keyboard event family, matching SnapshotEventData in internal/wasmel.
func isKeyboardEvent(name string) bool {
	return strings.HasPrefix(name, "key")
}

// editableNodeLocked reports whether n is an editable keyboard-event target,
// matching editableEventTarget in internal/wasmel/handle_wasm.go: true for
// <input>, <textarea>, and <select>, else the effective isContentEditable
// inherited from ancestors until an ancestor sets contenteditable="false".
// "", "true", and "plaintext-only" (any ASCII case) turn editability on; an
// invalid value inherits. The caller holds dom.mu.
func editableNodeLocked(n *domNode) bool {
	if n == nil || n.kind != kindElement {
		return false
	}
	if strings.EqualFold(n.tag, "input") || strings.EqualFold(n.tag, "textarea") || strings.EqualFold(n.tag, "select") {
		return true
	}
	for cur := n; cur != nil; cur = cur.parent {
		if cur.kind != kindElement {
			continue
		}
		if k, ok := foldKey(cur.attrs, "contenteditable"); ok {
			v := cur.attrs[k]
			if v == "" || strings.EqualFold(v, "true") || strings.EqualFold(v, "plaintext-only") {
				return true
			}
			if strings.EqualFold(v, "false") {
				return false
			}
			continue
		}
		if k, ok := foldKey(cur.bools, "contenteditable"); ok && cur.bools[k] {
			return true
		}
	}
	return false
}

func (e *TestEl) dispatchEvent(name string, data view.EventData) (prevented bool) {
	name = strings.ToLower(name)
	if data.Type == "" {
		data.Type = name
	}

	var stopped bool
	data.PreventFn = func() {
		prevented = true
		data.DefaultPrevented = true
	}
	data.StopFn = func() {
		stopped = true
	}
	data.DropEffectFn = e.dom.setDropEffect
	if data.DataTypes == "" {
		data.DataTypes = impliedDataTypes(data)
	}

	e.dom.mu.RLock()
	var chain []*domNode
	for cur := e.node; cur != nil; cur = cur.parent {
		if cur.kind == kindElement {
			chain = append(chain, cur)
		}
	}
	// Mirror the browser: a toggle event carries the target's open property,
	// which the headless DOM keeps as the open boolean attribute.
	if len(chain) > 0 && name == "toggle" && !data.HasOpen {
		data.HasOpen = true
		data.Open = chain[0].bools["open"]
	}
	// Mirror the browser: keyboard events report whether the target is an
	// editable control or inherits contenteditable.
	if len(chain) > 0 && isKeyboardEvent(name) && !data.TargetEditable {
		data.TargetEditable = editableNodeLocked(chain[0])
	}
	e.dom.mu.RUnlock()

	if len(chain) == 0 {
		return false
	}
	switch raw := data.RawVal.(type) {
	case nil:
		data.RawVal = testkitEventTarget{dom: e.dom, el: chain[0]}
	case transferFiles:
		data.RawVal = testkitEventTarget{dom: e.dom, el: chain[0], files: raw}
	}

	invokeNode := func(target *domNode, captureOnly, bubbleOnly bool) {
		e.dom.mu.RLock()
		handlers := append([]view.EventHandler(nil), target.events[name]...)
		e.dom.mu.RUnlock()

		for _, hnd := range handlers {
			if captureOnly && !hnd.Capture {
				continue
			}
			if bubbleOnly && hnd.Capture {
				continue
			}
			if hnd.Fn == nil {
				continue // the client attaches nothing for a handler without a function
			}
			if hnd.Prevent {
				prevented = true
				data.DefaultPrevented = true
			}
			if hnd.Stop {
				stopped = true
			}
			if hnd.Fn != nil {
				hnd.Fn(data)
			}
		}
	}

	// Capture phase: ancestors from root down to target's parent.
	for i := len(chain) - 1; i >= 1 && !stopped; i-- {
		invokeNode(chain[i], true, false)
	}

	// Target phase: all handlers attached directly to the target element.
	if !stopped {
		invokeNode(chain[0], false, false)
	}

	// Bubble phase: ancestors from target's parent up to root (only for bubbling events).
	if !stopped && !isNonBubblingEvent(name) {
		for i := 1; i < len(chain) && !stopped; i++ {
			invokeNode(chain[i], false, true)
		}
		if !stopped && e.dom.root != nil {
			invokeNode(e.dom.root, false, true)
		}
	}

	return prevented
}

// DispatchEvent dispatches an arbitrary DOM event on the element with the
// provided snapshot data, flushes reactive updates, and reports whether
// PreventDefault was invoked.
func (e *TestEl) DispatchEvent(name string, data view.EventData) bool {
	e.t.Helper()
	e.mustExist("DispatchEvent")

	prevented := e.dispatchEvent(name, data)
	e.dom.Flush()
	return prevented
}

// Click dispatches a click event on the element and flushes reactive updates.
// It follows the browser's activation behaviour: a checkbox or radio changes
// state before the handlers run (reverted if the click is prevented), a click
// inside an enabled <label> activates its control, and a click that activates a
// submit button submits the owning form when validation passes.
func (e *TestEl) Click() {
	e.t.Helper()
	e.mustExist("Click")

	e.dom.mu.RLock()
	kind := checkableKind(e.node)
	disabled := disabledLocked(e.node)
	chkBind := e.node.bindChk
	submitter := submitButtonOf(e.node)
	var form, labelCtrl *domNode
	if submitter != nil && !disabledLocked(submitter) {
		form = e.dom.ownerFormLocked(submitter)
	}
	labelCtrl = e.dom.labelTargetLocked(e.node)
	e.dom.mu.RUnlock()

	if disabled {
		return
	}

	var (
		restore     func()
		changed     bool
		siblingBind []*view.BindCheckedItem
	)
	if kind != "" {
		e.dom.mu.Lock()
		restore, changed = e.dom.preActivateLocked(e.node, kind)
		if kind == "radio" && changed {
			siblingBind = e.dom.radioSiblingBindsLocked(e.node)
		}
		e.dom.mu.Unlock()
	}
	var checkedNow bool
	if kind != "" {
		e.dom.mu.RLock()
		checkedNow = isCheckedLocked(e.node)
		e.dom.mu.RUnlock()
	}

	prevented := e.dispatchEvent("click", view.EventData{
		Type:    "click",
		Button:  h.MouseButtonPrimary,
		Detail:  1,
		Checked: checkedNow,
	})

	if kind != "" {
		if prevented {
			restore()
		} else if changed {
			if chkBind != nil && chkBind.Write != nil {
				chkBind.Write(checkedNow)
			}
			for _, sib := range siblingBind {
				sib.Write(false)
			}
			e.dispatchEvent("change", view.EventData{Checked: checkedNow})
		}
	}

	if labelCtrl != nil && !prevented {
		(&TestEl{t: e.t, dom: e.dom, node: labelCtrl, desc: "label control"}).Click()
	}

	if form != nil && !prevented {
		e.dom.submitForm(form, submitter)
	}

	e.dom.Flush()
}

// RightClick dispatches a bubbling contextmenu event with Button=2 and Buttons=2,
// flushes reactive updates, and reports whether the default context menu was prevented.
func (e *TestEl) RightClick() bool {
	e.t.Helper()
	e.mustExist("RightClick")

	prevented := e.dispatchEvent("contextmenu", view.EventData{
		Type:    "contextmenu",
		Button:  h.MouseButtonSecondary,
		Buttons: h.MouseButtonsSecondary,
	})
	e.dom.Flush()
	return prevented
}

// RightClickAt dispatches a bubbling contextmenu event at the specified viewport
// coordinates with Button=2 and Buttons=2, flushes reactive updates, and reports
// whether the default context menu was prevented.
func (e *TestEl) RightClickAt(clientX, clientY float64) bool {
	e.t.Helper()
	e.mustExist("RightClickAt")

	prevented := e.dispatchEvent("contextmenu", view.EventData{
		Type:    "contextmenu",
		Button:  h.MouseButtonSecondary,
		Buttons: h.MouseButtonsSecondary,
		ClientX: clientX,
		ClientY: clientY,
		PageX:   clientX,
		PageY:   clientY,
		OffsetX: clientX,
		OffsetY: clientY,
		ScreenX: clientX,
		ScreenY: clientY,
	})
	e.dom.Flush()
	return prevented
}

// DblClick dispatches a bubbling dblclick event with Detail=2, flushes reactive
// updates, and reports whether PreventDefault was invoked.
func (e *TestEl) DblClick() bool {
	e.t.Helper()
	e.mustExist("DblClick")

	prevented := e.dispatchEvent("dblclick", view.EventData{
		Type:   "dblclick",
		Button: h.MouseButtonPrimary,
		Detail: 2,
	})
	e.dom.Flush()
	return prevented
}

// MiddleClick dispatches a bubbling auxclick event with Button=1 (auxiliary/middle
// button), flushes reactive updates, and reports whether PreventDefault was invoked.
func (e *TestEl) MiddleClick() bool {
	e.t.Helper()
	e.mustExist("MiddleClick")

	prevented := e.dispatchEvent("auxclick", view.EventData{
		Type:    "auxclick",
		Button:  h.MouseButtonAuxiliary,
		Buttons: h.MouseButtonsAuxiliary,
		Detail:  1,
	})
	e.dom.Flush()
	return prevented
}

// MouseDown dispatches a bubbling mousedown event for the given W3C button index,
// flushes reactive updates, and reports whether PreventDefault was invoked.
func (e *TestEl) MouseDown(button int) bool {
	e.t.Helper()
	e.mustExist("MouseDown")

	prevented := e.dispatchEvent("mousedown", view.EventData{
		Type:    "mousedown",
		Button:  button,
		Buttons: mouseButtonsMask(button),
		Detail:  1,
	})
	e.dom.Flush()
	return prevented
}

// MouseUp dispatches a bubbling mouseup event for the given W3C button index,
// flushes reactive updates, and reports whether PreventDefault was invoked.
func (e *TestEl) MouseUp(button int) bool {
	e.t.Helper()
	e.mustExist("MouseUp")

	prevented := e.dispatchEvent("mouseup", view.EventData{
		Type:   "mouseup",
		Button: button,
		Detail: 1,
	})
	e.dom.Flush()
	return prevented
}

// MouseMove dispatches a bubbling mousemove event at (x, y), flushes reactive
// updates, and reports whether PreventDefault was invoked.
func (e *TestEl) MouseMove(x, y float64) bool {
	e.t.Helper()
	e.mustExist("MouseMove")

	prevented := e.dispatchEvent("mousemove", view.EventData{
		Type:    "mousemove",
		ClientX: x,
		ClientY: y,
		PageX:   x,
		PageY:   y,
		OffsetX: x,
		OffsetY: y,
		ScreenX: x,
		ScreenY: y,
	})
	e.dom.Flush()
	return prevented
}

// MouseEnter dispatches a non-bubbling mouseenter event on the element, flushes
// reactive updates, and reports whether PreventDefault was invoked.
func (e *TestEl) MouseEnter() bool {
	e.t.Helper()
	e.mustExist("MouseEnter")

	prevented := e.dispatchEvent("mouseenter", view.EventData{Type: "mouseenter"})
	e.dom.Flush()
	return prevented
}

// MouseLeave dispatches a non-bubbling mouseleave event on the element, flushes
// reactive updates, and reports whether PreventDefault was invoked.
func (e *TestEl) MouseLeave() bool {
	e.t.Helper()
	e.mustExist("MouseLeave")

	prevented := e.dispatchEvent("mouseleave", view.EventData{Type: "mouseleave"})
	e.dom.Flush()
	return prevented
}

// MouseOver dispatches a bubbling mouseover event on the element, flushes
// reactive updates, and reports whether PreventDefault was invoked.
func (e *TestEl) MouseOver() bool {
	e.t.Helper()
	e.mustExist("MouseOver")

	prevented := e.dispatchEvent("mouseover", view.EventData{Type: "mouseover"})
	e.dom.Flush()
	return prevented
}

// MouseOut dispatches a bubbling mouseout event on the element, flushes
// reactive updates, and reports whether PreventDefault was invoked.
func (e *TestEl) MouseOut() bool {
	e.t.Helper()
	e.mustExist("MouseOut")

	prevented := e.dispatchEvent("mouseout", view.EventData{Type: "mouseout"})
	e.dom.Flush()
	return prevented
}

// Input updates the element's value, invokes BindValueItem.Write if present,
// dispatches an input event, and flushes reactive updates.
func (e *TestEl) Input(val string) {
	e.t.Helper()
	e.mustExist("Input")

	e.dom.mu.Lock()
	e.node.value = val
	e.node.hasValue = true
	e.node.selSet = false
	e.node.attrs["value"] = val
	bv := e.node.bindVal
	e.dom.mu.Unlock()

	if bv != nil && bv.Write != nil {
		bv.Write(val)
	}
	e.dispatchEvent("input", view.EventData{Value: val})
	e.dom.Flush()
}

// Change updates the element's value, invokes BindValueItem/BindSelectItem
// Write if present, dispatches a change event, and flushes reactive updates.
func (e *TestEl) Change(val string) {
	e.t.Helper()
	e.mustExist("Change")

	e.dom.mu.Lock()
	e.node.value = val
	e.node.hasValue = true
	e.node.selSet = false
	e.node.attrs["value"] = val
	bv := e.node.bindVal
	bs := e.node.bindSel
	e.dom.mu.Unlock()

	if bv != nil && bv.Write != nil {
		bv.Write(val)
	}
	if bs != nil && bs.Write != nil {
		bs.Write(val)
	}
	e.dispatchEvent("change", view.EventData{Value: val})
	e.dom.Flush()
}

// SelectFiles simulates the user choosing files in a file input. It hands the
// selection to the BindFiles listener, then dispatches a change event whose
// FilesCount is len(files), so both listeners see the same selection in the
// same order as the browser delivers them. Calling it with no files clears the
// selection. A disabled input ignores the selection, as the browser does.
// Files should come from device.NewMemoryFile.
func (e *TestEl) SelectFiles(files ...device.File) {
	e.t.Helper()
	e.mustExist("SelectFiles")

	e.dom.mu.RLock()
	disabled := disabledLocked(e.node)
	bf := e.node.bindFile
	e.dom.mu.RUnlock()
	if disabled {
		return
	}

	selection := make([]device.File, len(files))
	copy(selection, files)
	if bf != nil && bf.OnFiles != nil {
		bf.OnFiles(selection)
	}
	e.dispatchEvent("change", view.EventData{FilesCount: len(selection), RawVal: transferFiles(selection)})
	e.dom.Flush()
}

// Check sets the checkbox/radio checked state, invokes BindCheckedItem.Write,
// dispatches a change event, and flushes reactive updates.
func (e *TestEl) Check(checked bool) {
	e.t.Helper()
	e.mustExist("Check")

	e.dom.mu.Lock()
	e.node.checked = checked
	if checked {
		e.node.bools["checked"] = true
	} else {
		delete(e.node.bools, "checked")
	}
	bc := e.node.bindChk
	var siblingBind []*view.BindCheckedItem
	if checked && checkableKind(e.node) == "radio" {
		// Selecting a radio unchecks its group, as the browser does.
		for _, m := range e.dom.radioGroupLocked(e.node) {
			setCheckedLocked(m, false)
		}
		siblingBind = e.dom.radioSiblingBindsLocked(e.node)
	}
	e.dom.mu.Unlock()

	if bc != nil && bc.Write != nil {
		bc.Write(checked)
	}
	for _, sib := range siblingBind {
		sib.Write(false)
	}
	e.dispatchEvent("change", view.EventData{Checked: checked})
	e.dom.Flush()
}

// Submit submits the element's enclosing form, as requestSubmit does: constraint
// validation runs first (required, pattern, type and the other constraints the browser
// checks), and an invalid control blocks the submit event and gets an invalid event
// instead. Outside a form, Submit dispatches the submit event on the element itself. It
// flushes reactive updates.
func (e *TestEl) Submit() {
	e.t.Helper()
	e.mustExist("Submit")

	var form *domNode
	e.dom.mu.RLock()
	for p := e.node; p != nil; p = p.parent {
		if p.kind == kindElement && p.tag == "form" {
			form = p
			break
		}
	}
	e.dom.mu.RUnlock()

	if form != nil {
		e.dom.submitForm(form, nil)
	} else {
		e.dispatchEvent("submit", view.EventData{})
	}
	e.dom.Flush()
}

// KeyDown dispatches a keydown event with key and flushes reactive updates.
func (e *TestEl) KeyDown(key string) {
	e.t.Helper()
	e.mustExist("KeyDown")

	e.dispatchEvent("keydown", view.EventData{Key: key})
	e.dom.Flush()
}
