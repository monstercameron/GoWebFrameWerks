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

// Value returns the target element's .value string at event time.
func (e Event) Value() string { return e.data.Value }

// Checked returns the target element's .checked state at event time.
func (e Event) Checked() bool { return e.data.Checked }

// Key returns the keyboard event's key string.
func (e Event) Key() string { return e.data.Key }

// Code returns the keyboard event's physical key code string.
func (e Event) Code() string { return e.data.Code }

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

// ClientX returns the horizontal viewport coordinate of a pointer/mouse event.
func (e Event) ClientX() float64 { return e.data.ClientX }

// ClientY returns the vertical viewport coordinate of a pointer/mouse event.
func (e Event) ClientY() float64 { return e.data.ClientY }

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

// AllowDefault opts out of OnSubmit's default preventDefault() behavior.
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

// OnClick attaches a click event listener.
func OnClick(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("click", fn, false, opts)
}

// OnChange attaches a change event listener.
func OnChange(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("change", fn, false, opts)
}

// OnInput attaches an input event listener.
func OnInput(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("input", fn, false, opts)
}

// OnSubmit attaches a submit event listener that calls preventDefault() by
// default unless AllowDefault() is provided.
func OnSubmit(fn func(Event), opts ...EventOption) Item {
	return buildEventHandler("submit", fn, true, opts)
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
