package h

import (
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// Event represents a portable, synchronously-snapshotted browser DOM event.
type Event struct {
	data view.EventData
}

// NewEvent wraps a view.EventData snapshot into a portable h.Event.
func NewEvent(data view.EventData) Event {
	return Event{data: data}
}

// Type returns the DOM event type string (e.g. "click", "keydown", "wheel").
func (e Event) Type() string { return e.data.Type }

// Value returns the target element's .value string at event time.
func (e Event) Value() string { return e.data.Value }

// Checked returns the target element's .checked state at event time.
func (e Event) Checked() bool { return e.data.Checked }

// Key returns the keyboard event's key string.
func (e Event) Key() string { return e.data.Key }

// Code returns the keyboard event's physical key code string.
func (e Event) Code() string { return e.data.Code }

// Repeat reports whether a keyboard key is being held down and auto-repeating.
func (e Event) Repeat() bool { return e.data.Repeat }

// IsComposing reports whether the event fired during an active IME composition session.
func (e Event) IsComposing() bool { return e.data.IsComposing }

// CtrlKey reports whether the Control key was pressed.
func (e Event) CtrlKey() bool { return e.data.CtrlKey }

// MetaKey reports whether the Meta/Command key was pressed.
func (e Event) MetaKey() bool { return e.data.MetaKey }

// ShiftKey reports whether the Shift key was pressed.
func (e Event) ShiftKey() bool { return e.data.ShiftKey }

// AltKey reports whether the Alt/Option key was pressed.
func (e Event) AltKey() bool { return e.data.AltKey }

// Button returns the pointer/mouse button index.
func (e Event) Button() int { return e.data.Button }

// Buttons returns the bitmask of currently depressed mouse/pointer buttons.
func (e Event) Buttons() int { return e.data.Buttons }

// Detail returns the UI event detail count (e.g. click count).
func (e Event) Detail() int { return e.data.Detail }

// ClientX returns the horizontal viewport coordinate of a pointer/mouse event.
func (e Event) ClientX() float64 { return e.data.ClientX }

// ClientY returns the vertical viewport coordinate of a pointer/mouse event.
func (e Event) ClientY() float64 { return e.data.ClientY }

// PageX returns the horizontal document coordinate of a pointer/mouse event.
func (e Event) PageX() float64 { return e.data.PageX }

// PageY returns the vertical document coordinate of a pointer/mouse event.
func (e Event) PageY() float64 { return e.data.PageY }

// PointerID returns the unique pointer identifier for pointer events.
func (e Event) PointerID() int { return e.data.PointerID }

// PointerType returns the pointer device type (e.g. "mouse", "pen", "touch").
func (e Event) PointerType() string { return e.data.PointerType }

// Pressure returns the normalized pointer pressure in [0, 1].
func (e Event) Pressure() float64 { return e.data.Pressure }

// DeltaX returns the horizontal wheel scroll delta.
func (e Event) DeltaX() float64 { return e.data.DeltaX }

// DeltaY returns the vertical wheel scroll delta.
func (e Event) DeltaY() float64 { return e.data.DeltaY }

// DeltaZ returns the Z-axis wheel scroll delta.
func (e Event) DeltaZ() float64 { return e.data.DeltaZ }

// DeltaMode returns the unit mode of wheel deltas (0=pixel, 1=line, 2=page).
func (e Event) DeltaMode() int { return e.data.DeltaMode }

// TouchCount returns the number of active touch points on touch events.
func (e Event) TouchCount() int { return e.data.TouchCount }

// DataText returns the plain-text snapshot from clipboardData or dataTransfer.
func (e Event) DataText() string { return e.data.DataText }

// FilesCount returns the number of files in dataTransfer.files, clipboardData.files, or target.files.
func (e Event) FilesCount() int { return e.data.FilesCount }

// ScrollTop returns the vertical scroll offset of the scrolled target.
func (e Event) ScrollTop() float64 { return e.data.ScrollTop }

// ScrollLeft returns the horizontal scroll offset of the scrolled target.
func (e Event) ScrollLeft() float64 { return e.data.ScrollLeft }

// PropertyName returns the CSS property name for transition events.
func (e Event) PropertyName() string { return e.data.PropertyName }

// AnimationName returns the CSS animation name for animation events.
func (e Event) AnimationName() string { return e.data.AnimationName }

// DefaultPrevented reports whether PreventDefault was already invoked on this event.
func (e Event) DefaultPrevented() bool { return e.data.DefaultPrevented }

// PreventDefault cancels the browser's default action for this event.
func (e Event) PreventDefault() {
	if e.data.PreventFn != nil {
		e.data.PreventFn()
	}
}

// StopPropagation stops the event from bubbling further up the DOM tree.
func (e Event) StopPropagation() {
	if e.data.StopFn != nil {
		e.data.StopFn()
	}
}

// EventOption configures DOM event listener behavior.
type EventOption interface {
	applyEvent(*eventConfig)
}

type eventOptionFn func(*eventConfig)

func (f eventOptionFn) applyEvent(c *eventConfig) { f(c) }

type eventConfig struct {
	prevent      bool
	allowDefault bool
	stop         bool
	passive      bool
	capture      bool
	debounce     time.Duration
	throttle     time.Duration
}

// Prevent calls preventDefault() synchronously in the native event tick.
func Prevent() EventOption {
	return eventOptionFn(func(c *eventConfig) { c.prevent = true })
}

// AllowDefault opts out of default preventDefault() behavior on event handlers.
func AllowDefault() EventOption {
	return eventOptionFn(func(c *eventConfig) { c.allowDefault = true })
}

// Stop calls stopPropagation() synchronously in the native event tick.
func Stop() EventOption {
	return eventOptionFn(func(c *eventConfig) { c.stop = true })
}

// Debounce delays invoking fn until d has elapsed since the last event.
func Debounce(d time.Duration) EventOption {
	return eventOptionFn(func(c *eventConfig) { c.debounce = d })
}

// Throttle limits invoking fn to at most once per d interval.
func Throttle(d time.Duration) EventOption {
	return eventOptionFn(func(c *eventConfig) { c.throttle = d })
}

// Passive marks the event listener as passive.
func Passive() EventOption {
	return eventOptionFn(func(c *eventConfig) { c.passive = true })
}

// Capture attaches the event listener in the capture phase.
func Capture() EventOption {
	return eventOptionFn(func(c *eventConfig) { c.capture = true })
}

func buildEventHandler(name string, fn func(Event), defaultPrevent bool, opts []EventOption) Item {
	if fn == nil || name == "" {
		return nil
	}
	cfg := eventConfig{prevent: defaultPrevent}
	for _, opt := range opts {
		if opt != nil {
			opt.applyEvent(&cfg)
		}
	}
	return view.EventHandler{
		Event: name,
		Fn: func(d view.EventData) {
			fn(Event{data: d})
		},
		Prevent:  cfg.prevent && !cfg.allowDefault,
		Stop:     cfg.stop,
		Passive:  cfg.passive,
		Capture:  cfg.capture,
		Debounce: cfg.debounce,
		Throttle: cfg.throttle,
	}
}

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

// OnFocus attaches a focus event listener.
func OnFocus(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("focus", fn, false, opts)
}

// OnBlur attaches a blur event listener.
func OnBlur(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("blur", fn, false, opts)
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

// OnLoad attaches a load event listener.
func OnLoad(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("load", fn, false, opts)
}

// OnError attaches an error event listener.
func OnError(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("error", fn, false, opts)
}

// Mouse event helpers.

// OnDblClick attaches a dblclick event listener.
func OnDblClick(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("dblclick", fn, false, opts)
}

// OnContextMenu attaches a contextmenu event listener.
func OnContextMenu(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("contextmenu", fn, false, opts)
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

// OnMouseEnter attaches a mouseenter event listener.
func OnMouseEnter(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("mouseenter", fn, false, opts)
}

// OnMouseLeave attaches a mouseleave event listener.
func OnMouseLeave(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("mouseleave", fn, false, opts)
}

// Pointer and wheel event helpers.

// OnPointerCancel attaches a pointercancel event listener.
func OnPointerCancel(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("pointercancel", fn, false, opts)
}

// OnPointerEnter attaches a pointerenter event listener.
func OnPointerEnter(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("pointerenter", fn, false, opts)
}

// OnPointerLeave attaches a pointerleave event listener.
func OnPointerLeave(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("pointerleave", fn, false, opts)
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

// Scroll, motion, and interactive HTML event helpers.

// OnScroll attaches a scroll event listener.
func OnScroll(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("scroll", fn, false, opts)
}

// OnScrollEnd attaches a scrollend event listener.
func OnScrollEnd(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("scrollend", fn, false, opts)
}

// OnTransitionEnd attaches a transitionend event listener.
func OnTransitionEnd(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("transitionend", fn, false, opts)
}

// OnAnimationEnd attaches an animationend event listener.
func OnAnimationEnd(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("animationend", fn, false, opts)
}

// OnToggle attaches a toggle event listener (e.g. for <details> or popovers).
func OnToggle(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("toggle", fn, false, opts)
}

// OnCancel attaches a cancel event listener (e.g. for <dialog>).
func OnCancel(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("cancel", fn, false, opts)
}
