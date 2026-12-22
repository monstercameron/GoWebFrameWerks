package h

import (
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// On attaches a typed event listener for the named DOM event.
func On(name string, fn func(Event), opts ...EventOption) Item {
	return buildEventHandler(name, fn, false, opts)
}

// OnDocument attaches a typed event listener to the browser document (ideal
// for global keyboard shortcuts such as Ctrl+S or Escape regardless of focus).
// The listener is automatically removed when the enclosing element's reactive
// Owner disposes.
func OnDocument(name string, fn func(Event), opts ...EventOption) Item {
	raw := buildEventHandler(name, fn, false, opts)
	eh, ok := raw.(view.EventHandler)
	if !ok {
		return nil
	}
	return view.GlobalEventHandler{Target: "document", Handler: eh}
}

// OnWindow attaches a typed event listener to the browser window (such as
// resize, focus, blur, or keydown). The listener is automatically removed when
// the enclosing element's reactive Owner disposes.
func OnWindow(name string, fn func(Event), opts ...EventOption) Item {
	raw := buildEventHandler(name, fn, false, opts)
	eh, ok := raw.(view.EventHandler)
	if !ok {
		return nil
	}
	return view.GlobalEventHandler{Target: "window", Handler: eh}
}

// OnChange attaches a change event listener.
func OnChange(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("change", fn, false, opts)
}

// OnInput attaches an input event listener.
func OnInput(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("input", fn, false, opts)
}

// OnKeyDown attaches a keydown event listener.
func OnKeyDown(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("keydown", fn, false, opts)
}

// OnKeyUp attaches a keyup event listener.
func OnKeyUp(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("keyup", fn, false, opts)
}

// Focus and composition event helpers.

// OnFocus attaches a non-bubbling focus event listener.
func OnFocus(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("focus", fn, false, opts)
}

// OnBlur attaches a non-bubbling blur event listener.
func OnBlur(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("blur", fn, false, opts)
}

// OnFocusIn attaches a bubbling focusin event listener.
func OnFocusIn(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("focusin", fn, false, opts)
}

// OnFocusOut attaches a bubbling focusout event listener.
func OnFocusOut(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("focusout", fn, false, opts)
}

// OnCompositionStart attaches an IME compositionstart event listener.
func OnCompositionStart(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("compositionstart", fn, false, opts)
}

// OnCompositionUpdate attaches an IME compositionupdate event listener.
func OnCompositionUpdate(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("compositionupdate", fn, false, opts)
}

// OnCompositionEnd attaches an IME compositionend event listener.
func OnCompositionEnd(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("compositionend", fn, false, opts)
}

// OnPointerDown attaches a pointerdown event listener.
func OnPointerDown(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("pointerdown", fn, false, opts)
}

// OnPointerMove attaches a pointermove event listener.
func OnPointerMove(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("pointermove", fn, false, opts)
}

// OnPointerUp attaches a pointerup event listener.
func OnPointerUp(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("pointerup", fn, false, opts)
}

// OnClose attaches a close event listener (e.g. for <dialog>).
func OnClose(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("close", fn, false, opts)
}

// OnDrop attaches a drop event listener.
func OnDrop(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("drop", fn, false, opts)
}

// OnPaste attaches a paste event listener.
func OnPaste(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("paste", fn, false, opts)
}

// OnLoad attaches a load event listener. An element that the server rendered
// can load before Wasm has hydrated it, and the browser does not fire load
// again: see app.BootReplayScript to have that load delivered.
func OnLoad(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("load", fn, false, opts)
}

// OnError attaches an error event listener.
func OnError(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("error", fn, false, opts)
}

// Mouse event helpers.

// OnClick attaches a click event listener.
func OnClick(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("click", fn, false, opts)
}

// OnDblClick attaches a dblclick event listener.
func OnDblClick(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("dblclick", fn, false, opts)
}

// OnAuxClick attaches an auxclick event listener (middle, right, back, or forward clicks).
func OnAuxClick(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("auxclick", fn, false, opts)
}

// OnContextMenu attaches a contextmenu event listener without suppressing the
// native browser context menu by default. Use OnRightClick to automatically
// call preventDefault() synchronously.
func OnContextMenu(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("contextmenu", fn, false, opts)
}

// OnRightClick attaches a contextmenu event listener that calls preventDefault()
// synchronously to suppress the native browser context menu unless AllowDefault()
// is passed.
func OnRightClick(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("contextmenu", fn, true, opts)
}

// OnMiddleClick attaches an auxclick event listener that invokes fn only when
// the middle/auxiliary mouse button (MouseButtonAuxiliary) triggered the event.
// It calls e.PreventDefault() for middle clicks unless AllowDefault() is passed.
func OnMiddleClick(fn func(Event), opts ...EventOption) Item {
	if fn == nil {
		return nil
	}
	var cfg eventConfig
	for _, opt := range opts {
		if opt != nil {
			opt.applyEvent(&cfg)
		}
	}
	autoPrevent := !cfg.allowDefault
	return buildEventHandler("auxclick", func(e Event) {
		if !e.IsMiddleButton() {
			return
		}
		if autoPrevent {
			e.PreventDefault()
			e.data.DefaultPrevented = true
		}
		fn(e)
	}, false, opts)
}

// OnMouseDown attaches a mousedown event listener.
func OnMouseDown(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("mousedown", fn, false, opts)
}

// OnMouseUp attaches a mouseup event listener.
func OnMouseUp(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("mouseup", fn, false, opts)
}

// OnMouseMove attaches a mousemove event listener.
func OnMouseMove(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("mousemove", fn, false, opts)
}

// OnMouseEnter attaches a non-bubbling mouseenter event listener.
func OnMouseEnter(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("mouseenter", fn, false, opts)
}

// OnMouseLeave attaches a non-bubbling mouseleave event listener.
func OnMouseLeave(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("mouseleave", fn, false, opts)
}

// OnMouseOver attaches a bubbling mouseover event listener.
func OnMouseOver(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("mouseover", fn, false, opts)
}

// OnMouseOut attaches a bubbling mouseout event listener.
func OnMouseOut(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("mouseout", fn, false, opts)
}

// Pointer and wheel event helpers.

// OnPointerCancel attaches a pointercancel event listener.
func OnPointerCancel(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("pointercancel", fn, false, opts)
}

// OnPointerEnter attaches a non-bubbling pointerenter event listener.
func OnPointerEnter(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("pointerenter", fn, false, opts)
}

// OnPointerLeave attaches a non-bubbling pointerleave event listener.
func OnPointerLeave(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("pointerleave", fn, false, opts)
}

// OnPointerOver attaches a bubbling pointerover event listener.
func OnPointerOver(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("pointerover", fn, false, opts)
}

// OnPointerOut attaches a bubbling pointerout event listener.
func OnPointerOut(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("pointerout", fn, false, opts)
}

// OnGotPointerCapture attaches a gotpointercapture event listener.
func OnGotPointerCapture(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("gotpointercapture", fn, false, opts)
}

// OnLostPointerCapture attaches a lostpointercapture event listener.
func OnLostPointerCapture(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("lostpointercapture", fn, false, opts)
}

// OnWheel attaches a wheel event listener.
func OnWheel(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("wheel", fn, false, opts)
}

// Touch event helpers.

// OnTouchStart attaches a touchstart event listener.
func OnTouchStart(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("touchstart", fn, false, opts)
}

// OnTouchMove attaches a touchmove event listener.
func OnTouchMove(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("touchmove", fn, false, opts)
}

// OnTouchEnd attaches a touchend event listener.
func OnTouchEnd(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("touchend", fn, false, opts)
}

// OnTouchCancel attaches a touchcancel event listener.
func OnTouchCancel(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("touchcancel", fn, false, opts)
}

// Drag and drop event helpers.

// OnDrag attaches a drag event listener.
func OnDrag(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("drag", fn, false, opts)
}

// OnDragStart attaches a dragstart event listener.
func OnDragStart(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("dragstart", fn, false, opts)
}

// OnDragOver attaches a dragover event listener.
func OnDragOver(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("dragover", fn, false, opts)
}

// OnDragEnter attaches a dragenter event listener.
func OnDragEnter(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("dragenter", fn, false, opts)
}

// OnDragLeave attaches a dragleave event listener.
func OnDragLeave(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("dragleave", fn, false, opts)
}

// OnDragEnd attaches a dragend event listener.
func OnDragEnd(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("dragend", fn, false, opts)
}

// Clipboard event helpers.

// OnCopy attaches a copy event listener.
func OnCopy(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("copy", fn, false, opts)
}

// OnCut attaches a cut event listener.
func OnCut(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("cut", fn, false, opts)
}

// Form and input event helpers.

// OnSubmit attaches a submit event listener that calls preventDefault()
// synchronously by default unless AllowDefault() is passed.
func OnSubmit(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("submit", fn, true, opts)
}

// OnFormData attaches a formdata event listener.
func OnFormData(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("formdata", fn, false, opts)
}

// OnBeforeInput attaches a beforeinput event listener.
func OnBeforeInput(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("beforeinput", fn, false, opts)
}

// OnInvalid attaches an invalid event listener.
func OnInvalid(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("invalid", fn, false, opts)
}

// OnReset attaches a reset event listener.
func OnReset(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("reset", fn, false, opts)
}

// OnSelect attaches a select event listener.
func OnSelect(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("select", fn, false, opts)
}

// OnSelectionChange attaches a selectionchange event listener.
func OnSelectionChange(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("selectionchange", fn, false, opts)
}

// Scroll, motion, resource, and interactive HTML event helpers.

// OnScroll attaches a scroll event listener.
func OnScroll(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("scroll", fn, false, opts)
}

// OnScrollEnd attaches a scrollend event listener.
func OnScrollEnd(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("scrollend", fn, false, opts)
}

// OnResize attaches a resize event listener.
func OnResize(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("resize", fn, false, opts)
}

// OnTransitionStart attaches a transitionstart event listener.
func OnTransitionStart(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("transitionstart", fn, false, opts)
}

// OnTransitionRun attaches a transitionrun event listener.
func OnTransitionRun(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("transitionrun", fn, false, opts)
}

// OnTransitionEnd attaches a transitionend event listener.
func OnTransitionEnd(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("transitionend", fn, false, opts)
}

// OnTransitionCancel attaches a transitioncancel event listener.
func OnTransitionCancel(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("transitioncancel", fn, false, opts)
}

// OnAnimationStart attaches an animationstart event listener.
func OnAnimationStart(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("animationstart", fn, false, opts)
}

// OnAnimationIteration attaches an animationiteration event listener.
func OnAnimationIteration(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("animationiteration", fn, false, opts)
}

// OnAnimationEnd attaches an animationend event listener.
func OnAnimationEnd(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("animationend", fn, false, opts)
}

// OnAnimationCancel attaches an animationcancel event listener.
func OnAnimationCancel(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("animationcancel", fn, false, opts)
}

// OnBeforeToggle attaches a beforetoggle event listener (e.g. for popovers).
func OnBeforeToggle(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("beforetoggle", fn, false, opts)
}

// OnToggle attaches a toggle event listener (e.g. for <details> or popovers).
func OnToggle(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("toggle", fn, false, opts)
}

// OnCancel attaches a cancel event listener (e.g. for <dialog>).
func OnCancel(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("cancel", fn, false, opts)
}

// OnAbort attaches an abort event listener.
func OnAbort(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("abort", fn, false, opts)
}

// OnLoadStart attaches a loadstart event listener.
func OnLoadStart(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("loadstart", fn, false, opts)
}

// OnLoadEnd attaches a loadend event listener.
func OnLoadEnd(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("loadend", fn, false, opts)
}

// OnProgress attaches a progress event listener.
func OnProgress(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("progress", fn, false, opts)
}

// HTML media (<audio>/<video>) event helpers.

// OnPlay attaches a play event listener.
func OnPlay(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("play", fn, false, opts)
}

// OnPause attaches a pause event listener.
func OnPause(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("pause", fn, false, opts)
}

// OnEnded attaches an ended event listener.
func OnEnded(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("ended", fn, false, opts)
}

// OnPlaying attaches a playing event listener.
func OnPlaying(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("playing", fn, false, opts)
}

// OnWaiting attaches a waiting event listener.
func OnWaiting(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("waiting", fn, false, opts)
}

// OnSeeking attaches a seeking event listener.
func OnSeeking(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("seeking", fn, false, opts)
}

// OnSeeked attaches a seeked event listener.
func OnSeeked(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("seeked", fn, false, opts)
}

// OnTimeUpdate attaches a timeupdate event listener.
func OnTimeUpdate(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("timeupdate", fn, false, opts)
}

// OnDurationChange attaches a durationchange event listener.
func OnDurationChange(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("durationchange", fn, false, opts)
}

// OnLoadedMetadata attaches a loadedmetadata event listener.
func OnLoadedMetadata(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("loadedmetadata", fn, false, opts)
}

// OnLoadedData attaches a loadeddata event listener.
func OnLoadedData(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("loadeddata", fn, false, opts)
}

// OnCanPlay attaches a canplay event listener.
func OnCanPlay(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("canplay", fn, false, opts)
}

// OnCanPlayThrough attaches a canplaythrough event listener.
func OnCanPlayThrough(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("canplaythrough", fn, false, opts)
}

// OnRateChange attaches a ratechange event listener.
func OnRateChange(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("ratechange", fn, false, opts)
}

// OnVolumeChange attaches a volumechange event listener.
func OnVolumeChange(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("volumechange", fn, false, opts)
}

// OnStalled attaches a stalled event listener.
func OnStalled(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("stalled", fn, false, opts)
}

// OnSuspend attaches a suspend event listener.
func OnSuspend(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("suspend", fn, false, opts)
}

// OnEmptied attaches an emptied event listener.
func OnEmptied(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("emptied", fn, false, opts)
}
