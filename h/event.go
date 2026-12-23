package h

import (
	"strconv"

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
// select, or a node inside a contenteditable host. Both js/wasm and testkit
// populate it for keyboard events (testkit derives it from the target element,
// or from the focused element for document and window dispatches, and also
// honours an explicit TargetEditable in testkit.EventData). Bare h.NewEvent
// snapshots report whatever TargetEditable the caller supplied.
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

// PointerID returns the unique pointer identifier for pointer events and for
// click, auxclick and contextmenu. It is 0 where the browser does not tell.
func (e Event) PointerID() int { return e.data.PointerID }

// PointerType returns the pointer device type ("mouse", "pen" or "touch") for
// pointer events and for click, auxclick and contextmenu. It is "" where the
// browser does not tell: a click made with the keyboard or by a script, and
// every click in browsers that send a plain MouseEvent, such as older Safari.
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
