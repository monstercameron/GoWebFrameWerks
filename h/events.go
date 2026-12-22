package h

import (
	"strconv"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// W3C MouseEvent.button values identifying which mouse button triggered the event.
const (
	MouseButtonPrimary   = 0 // Main button (usually left button or un-initialized state)
	MouseButtonAuxiliary = 1 // Auxiliary button (usually wheel/middle button)
	MouseButtonSecondary = 2 // Secondary button (usually right button)
	MouseButtonBack      = 3 // Fourth button (typically browser Back)
	MouseButtonForward   = 4 // Fifth button (typically browser Forward)
)

// W3C MouseEvent.buttons bitmask flags identifying currently depressed mouse buttons.
const (
	MouseButtonsPrimary   = 1  // Primary button (usually left)
	MouseButtonsSecondary = 2  // Secondary button (usually right)
	MouseButtonsAuxiliary = 4  // Auxiliary button (usually middle/wheel)
	MouseButtonsBack      = 8  // Fourth button (typically browser Back)
	MouseButtonsForward   = 16 // Fifth button (typically browser Forward)
)

// Event represents a portable, synchronously-snapshotted browser DOM event.
type Event struct {
	data      view.EventData
	dataset   map[string]string
	matchedEl any // *ElRef; stored as any so apps not using ElRef DCE *ElRef's method table
}

// Data returns the value of the data-<key> attribute on the matched delegated
// element (or event target when available), or "" if absent.
func (e Event) Data(key string) string {
	if key == "" {
		return ""
	}
	if e.dataset != nil {
		if v, ok := e.dataset[key]; ok {
			return v
		}
	}
	if el := e.MatchedEl(); el != nil {
		return el.Data(key)
	}
	if dp, ok := e.data.RawVal.(view.DatasetProvider); ok && dp != nil {
		if ds := dp.EventDataset(); ds != nil {
			return ds[key]
		}
	}
	return ""
}

// DataInt parses Data(key) as a base-10 integer.
func (e Event) DataInt(key string) (int, bool) {
	s := e.Data(key)
	if s == "" {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, false
	}
	return n, true
}

// MatchedEl returns the *ElRef matching the selector in a delegated event
// handler (h.Delegate or h.DelegateDocument), or nil for non-delegated events.
func (e Event) MatchedEl() *ElRef {
	el, _ := e.matchedEl.(*ElRef)
	return el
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

// Open returns the target's open state at event time for toggle events
// (<details> and <dialog>). It is false when HasOpen reports false. The value
// is read when the event is dispatched, so a handler that runs after several
// rapid changes sees the final state, matching the DOM property.
func (e Event) Open() bool { return e.data.Open }

// HasOpen reports whether the target exposes a boolean open property, so Open
// is meaningful. It is false for unrelated events, which lets a handler tell
// a closed disclosure apart from an event that carries no state.
func (e Event) HasOpen() bool { return e.data.HasOpen }

// Key returns the keyboard event's key string.
func (e Event) Key() string { return e.data.Key }

// Code returns the keyboard event's physical key code string.
func (e Event) Code() string { return e.data.Code }

// Repeat reports whether a keyboard key is being held down and auto-repeating.
func (e Event) Repeat() bool { return e.data.Repeat }

// IsComposing reports whether the event fired during an active IME composition session.
func (e Event) IsComposing() bool { return e.data.IsComposing }

// TargetEditable reports whether the event target is an input, textarea or
// select, or a node inside a contenteditable host. It is true only for
// keyboard events on js/wasm; native builds and testkit report it from the
// fixture data they dispatch.
func (e Event) TargetEditable() bool { return e.data.TargetEditable }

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

// IsPrimaryButton reports whether the primary (typically left) mouse button triggered the event.
func (e Event) IsPrimaryButton() bool { return e.data.Button == MouseButtonPrimary }

// IsMiddleButton reports whether the auxiliary (typically middle/wheel) mouse button triggered the event.
func (e Event) IsMiddleButton() bool { return e.data.Button == MouseButtonAuxiliary }

// IsRightButton reports whether the secondary (typically right) mouse button triggered the event.
func (e Event) IsRightButton() bool { return e.data.Button == MouseButtonSecondary }

// HasButton reports whether any button in mask is currently depressed in Buttons().
func (e Event) HasButton(mask int) bool { return e.data.Buttons&mask != 0 }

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

// ScreenX returns the horizontal screen coordinate of a pointer/mouse event.
func (e Event) ScreenX() float64 { return e.data.ScreenX }

// ScreenY returns the vertical screen coordinate of a pointer/mouse event.
func (e Event) ScreenY() float64 { return e.data.ScreenY }

// OffsetX returns the horizontal coordinate relative to the target element's padding edge.
func (e Event) OffsetX() float64 { return e.data.OffsetX }

// OffsetY returns the vertical coordinate relative to the target element's padding edge.
func (e Event) OffsetY() float64 { return e.data.OffsetY }

// MovementX returns the horizontal delta from the previous mousemove/pointermove event.
func (e Event) MovementX() float64 { return e.data.MovementX }

// MovementY returns the vertical delta from the previous mousemove/pointermove event.
func (e Event) MovementY() float64 { return e.data.MovementY }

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
	leadingOnly  bool
	skipEditable bool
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

// SkipEditable makes Shortcut ignore keydown events whose target is editable
// (an input, textarea, select, or a node inside a contenteditable host). An
// ignored event is neither prevented, nor stopped, nor passed to the handler,
// so the key still reaches the field. It has no effect on other handlers.
func SkipEditable() EventOption {
	return eventOptionFn(func(c *eventConfig) { c.skipEditable = true })
}

// Debounce delays invoking fn until d has elapsed since the last event. On
// native builds a delayed Shortcut handler runs on a timer goroutine, not the
// goroutine that delivered the event, so state it shares must be synchronised
// (signals already are).
func Debounce(d time.Duration) EventOption {
	return eventOptionFn(func(c *eventConfig) { c.debounce = d })
}

// Throttle limits invoking fn to at most once per d interval.
func Throttle(d time.Duration) EventOption {
	return eventOptionFn(func(c *eventConfig) { c.throttle = d })
}

// ThrottleLeadingOnly invokes the handler immediately, then drops activations
// until d has elapsed. Unlike Throttle, it never schedules a trailing call.
func ThrottleLeadingOnly(d time.Duration) EventOption {
	return eventOptionFn(func(c *eventConfig) {
		c.throttle = d
		c.leadingOnly = true
	})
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
		Prevent:     cfg.prevent && !cfg.allowDefault,
		Stop:        cfg.stop,
		Passive:     cfg.passive,
		Capture:     cfg.capture,
		Debounce:    cfg.debounce,
		Throttle:    cfg.throttle,
		LeadingOnly: cfg.leadingOnly,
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
