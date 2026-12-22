//go:build fwdev && js && wasm

package app

import (
	"errors"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// devPanicOverlayID names the panel for recovered panics. It is separate from the
// dev client's build-error overlay, so a build error and a runtime panic do not
// replace each other.
const devPanicOverlayID = "fw-dev-runtime-overlay"

// devOverlayCSSID and devOverlayCSSPath match the stylesheet the dev client loads,
// so the panel reuses its classes and adds no second link.
const (
	devOverlayCSSID   = "fw-dev-overlay-css"
	devOverlayCSSPath = "/_fw/dev/overlay.css"
)

// showDevPanicOverlay shows a recovered handler or render panic in the dev
// overlay, with its FW code, a headline and the hint. Other errors stay in the
// console. Production builds compile this file out; see dev_panic_overlay_stub.go.
func showDevPanicOverlay(err error) {
	pe, ok := err.(*PanicError)
	if !ok || pe == nil {
		return
	}
	doc := js.Global().Get("document")
	body := doc.Get("body")
	if !doc.Truthy() || !body.Truthy() {
		return
	}
	ensureDevOverlayCSS(doc)
	if old := doc.Call("getElementById", devPanicOverlayID); old.Truthy() {
		old.Call("remove")
	}
	code, headline, message, hint := devPanicFields(pe)

	backdrop := newDevElement(doc, "div", devPanicOverlayID, "fw-dev-overlay")
	dialog := newDevElement(doc, "div", "", "fw-dev-dialog")
	dialog.Call("setAttribute", "role", "alertdialog")
	dialog.Call("setAttribute", "aria-modal", "true")
	dialog.Call("setAttribute", "aria-labelledby", devPanicOverlayID+"-title")

	header := newDevElement(doc, "div", "", "fw-dev-header")
	title := newDevElement(doc, "h2", devPanicOverlayID+"-title", "fw-dev-title")
	title.Set("textContent", "GoWebFrameWerks Runtime Error")
	dismiss := newDevElement(doc, "button", "", "fw-dev-btn")
	dismiss.Set("type", "button")
	dismiss.Set("textContent", "Dismiss")
	var onDismiss js.Func
	onDismiss = js.FuncOf(func(js.Value, []js.Value) any {
		if el := doc.Call("getElementById", devPanicOverlayID); el.Truthy() {
			el.Call("remove")
		}
		onDismiss.Release()
		return nil
	})
	dismiss.Call("addEventListener", "click", onDismiss)
	actions := newDevElement(doc, "div", "", "fw-dev-actions")
	actions.Call("appendChild", dismiss)
	header.Call("appendChild", title)
	header.Call("appendChild", actions)

	diag := newDevElement(doc, "div", "", "fw-dev-diag")
	loc := newDevElement(doc, "div", "", "fw-dev-diag-loc")
	loc.Set("textContent", "["+code+"] "+headline)
	msg := newDevElement(doc, "pre", "", "fw-dev-diag-msg")
	msg.Set("textContent", message)
	diag.Call("appendChild", loc)
	diag.Call("appendChild", msg)
	if hint != "" {
		h := newDevElement(doc, "div", "", "fw-dev-diag-hint")
		h.Set("textContent", "Hint: "+hint)
		diag.Call("appendChild", h)
	}
	if len(pe.Stack) > 0 {
		trace := newDevElement(doc, "pre", "", "fw-dev-diag-msg")
		trace.Set("textContent", panicTrace(pe.Stack))
		diag.Call("appendChild", trace)
	}
	if pe.Route != "" {
		route := newDevElement(doc, "div", "", "fw-dev-diag-loc")
		route.Set("textContent", "Route: "+pe.Route)
		diag.Call("appendChild", route)
	}

	list := newDevElement(doc, "div", "", "fw-dev-diag-list")
	list.Call("appendChild", diag)
	dialog.Call("appendChild", header)
	dialog.Call("appendChild", list)
	backdrop.Call("appendChild", dialog)
	body.Call("appendChild", backdrop)
}

// devPanicFields returns the code, headline, message and hint for a recovered
// panic. A panic whose value is a coded error keeps that code; any other panic is
// FW-CONC-PANIC. The hint comes from the error itself when it has one, and
// otherwise from the code's catalog entry.
func devPanicFields(pe *PanicError) (code, headline, message, hint string) {
	code = string(errcode.ConcPanic)
	message = "non-error panic value"
	var cause error
	switch v := pe.Value.(type) {
	case error:
		cause = v
		message = v.Error()
	case string:
		message = v
	}
	var ec *errcode.Error
	if errors.As(cause, &ec) {
		code = string(ec.Code)
		hint = ec.Hint
	}
	if spec, ok := errcode.Lookup(errcode.Code(code)); ok {
		headline = spec.Headline
		if hint == "" {
			hint = spec.Remediation
		}
	}
	return code, headline, message, hint
}

// newDevElement creates an element with an optional id and a class name.
func newDevElement(doc js.Value, tag, id, class string) js.Value {
	el := doc.Call("createElement", tag)
	if id != "" {
		el.Set("id", id)
	}
	el.Set("className", class)
	return el
}

// ensureDevOverlayCSS adds the dev overlay stylesheet once.
func ensureDevOverlayCSS(doc js.Value) {
	if doc.Call("getElementById", devOverlayCSSID).Truthy() {
		return
	}
	link := doc.Call("createElement", "link")
	link.Set("id", devOverlayCSSID)
	link.Set("rel", "stylesheet")
	link.Set("href", devOverlayCSSPath)
	if head := doc.Get("head"); head.Truthy() {
		head.Call("appendChild", link)
	}
}
