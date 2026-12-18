package h_test

import (
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func TestEventSnapshotAccessorsComplete(t *testing.T) {
	prevented := false
	stopped := false

	raw := view.EventData{
		Type:             "pointerdown",
		Value:            "hello world",
		Checked:          true,
		Key:              "Enter",
		Code:             "Enter",
		Repeat:           true,
		IsComposing:      true,
		CtrlKey:          true,
		MetaKey:          true,
		ShiftKey:         true,
		AltKey:           true,
		Button:           2,
		Buttons:          3,
		Detail:           2,
		ClientX:          120.5,
		ClientY:          240.25,
		PageX:            512.75,
		PageY:            1024.5,
		PointerID:        7,
		PointerType:      "pen",
		Pressure:         0.65,
		DeltaX:           -12.5,
		DeltaY:           48.0,
		DeltaZ:           1.5,
		DeltaMode:        1,
		TouchCount:       3,
		DataText:         "pasted text",
		FilesCount:       4,
		ScrollTop:        320.5,
		ScrollLeft:       18.25,
		PropertyName:     "opacity",
		AnimationName:    "fade-in",
		DefaultPrevented: true,
		PreventFn:        func() { prevented = true },
		StopFn:           func() { stopped = true },
	}

	ev := h.NewEvent(raw)

	if got := ev.Type(); got != "pointerdown" {
		t.Fatalf("Type() = %q, want %q", got, "pointerdown")
	}
	if got := ev.Value(); got != "hello world" {
		t.Fatalf("Value() = %q, want %q", got, "hello world")
	}
	if !ev.Checked() {
		t.Fatal("Checked() = false, want true")
	}
	if got := ev.Key(); got != "Enter" {
		t.Fatalf("Key() = %q, want %q", got, "Enter")
	}
	if got := ev.Code(); got != "Enter" {
		t.Fatalf("Code() = %q, want %q", got, "Enter")
	}
	if !ev.Repeat() {
		t.Fatal("Repeat() = false, want true")
	}
	if !ev.IsComposing() {
		t.Fatal("IsComposing() = false, want true")
	}
	if !ev.CtrlKey() || !ev.MetaKey() || !ev.ShiftKey() || !ev.AltKey() {
		t.Fatalf("modifier keys = (ctrl=%v, meta=%v, shift=%v, alt=%v), want all true",
			ev.CtrlKey(), ev.MetaKey(), ev.ShiftKey(), ev.AltKey())
	}
	if got := ev.Button(); got != 2 {
		t.Fatalf("Button() = %d, want 2", got)
	}
	if got := ev.Buttons(); got != 3 {
		t.Fatalf("Buttons() = %d, want 3", got)
	}
	if got := ev.Detail(); got != 2 {
		t.Fatalf("Detail() = %d, want 2", got)
	}
	if got := ev.ClientX(); got != 120.5 {
		t.Fatalf("ClientX() = %v, want 120.5", got)
	}
	if got := ev.ClientY(); got != 240.25 {
		t.Fatalf("ClientY() = %v, want 240.25", got)
	}
	if got := ev.PageX(); got != 512.75 {
		t.Fatalf("PageX() = %v, want 512.75", got)
	}
	if got := ev.PageY(); got != 1024.5 {
		t.Fatalf("PageY() = %v, want 1024.5", got)
	}
	if got := ev.PointerID(); got != 7 {
		t.Fatalf("PointerID() = %d, want 7", got)
	}
	if got := ev.PointerType(); got != "pen" {
		t.Fatalf("PointerType() = %q, want %q", got, "pen")
	}
	if got := ev.Pressure(); got != 0.65 {
		t.Fatalf("Pressure() = %v, want 0.65", got)
	}
	if got := ev.DeltaX(); got != -12.5 {
		t.Fatalf("DeltaX() = %v, want -12.5", got)
	}
	if got := ev.DeltaY(); got != 48.0 {
		t.Fatalf("DeltaY() = %v, want 48.0", got)
	}
	if got := ev.DeltaZ(); got != 1.5 {
		t.Fatalf("DeltaZ() = %v, want 1.5", got)
	}
	if got := ev.DeltaMode(); got != 1 {
		t.Fatalf("DeltaMode() = %d, want 1", got)
	}
	if got := ev.TouchCount(); got != 3 {
		t.Fatalf("TouchCount() = %d, want 3", got)
	}
	if got := ev.DataText(); got != "pasted text" {
		t.Fatalf("DataText() = %q, want %q", got, "pasted text")
	}
	if got := ev.FilesCount(); got != 4 {
		t.Fatalf("FilesCount() = %d, want 4", got)
	}
	if got := ev.ScrollTop(); got != 320.5 {
		t.Fatalf("ScrollTop() = %v, want 320.5", got)
	}
	if got := ev.ScrollLeft(); got != 18.25 {
		t.Fatalf("ScrollLeft() = %v, want 18.25", got)
	}
	if got := ev.PropertyName(); got != "opacity" {
		t.Fatalf("PropertyName() = %q, want %q", got, "opacity")
	}
	if got := ev.AnimationName(); got != "fade-in" {
		t.Fatalf("AnimationName() = %q, want %q", got, "fade-in")
	}
	if !ev.DefaultPrevented() {
		t.Fatal("DefaultPrevented() = false, want true")
	}

	ev.PreventDefault()
	ev.StopPropagation()
	if !prevented {
		t.Fatal("PreventDefault() did not invoke PreventFn")
	}
	if !stopped {
		t.Fatal("StopPropagation() did not invoke StopFn")
	}

	// Zero-value Event must return safe zero defaults and never panic on nil callbacks.
	var zero h.Event
	zero.PreventDefault()
	zero.StopPropagation()
	if zero.Type() != "" || zero.Repeat() || zero.IsComposing() ||
		zero.Buttons() != 0 || zero.Detail() != 0 ||
		zero.PageX() != 0 || zero.PageY() != 0 ||
		zero.PointerID() != 0 || zero.PointerType() != "" || zero.Pressure() != 0 ||
		zero.DeltaX() != 0 || zero.DeltaY() != 0 || zero.DeltaZ() != 0 || zero.DeltaMode() != 0 ||
		zero.TouchCount() != 0 || zero.DataText() != "" || zero.FilesCount() != 0 ||
		zero.ScrollTop() != 0 || zero.ScrollLeft() != 0 ||
		zero.PropertyName() != "" || zero.AnimationName() != "" {
		t.Fatalf("zero Event returned non-zero snapshot value: %+v", zero)
	}
}

func TestAllEventHelpersCoverage(t *testing.T) {
	type helperSpec struct {
		name      string
		wantEvent string
		build     func(fn func(h.Event), opts ...h.EventOption) h.Item
	}

	helpers := []helperSpec{
		// Core / existing helpers
		{"OnChange", "change", h.OnChange},
		{"OnInput", "input", h.OnInput},
		{"OnKeyDown", "keydown", h.OnKeyDown},
		{"OnKeyUp", "keyup", h.OnKeyUp},
		{"OnFocus", "focus", h.OnFocus},
		{"OnBlur", "blur", h.OnBlur},
		{"OnPointerDown", "pointerdown", h.OnPointerDown},
		{"OnPointerMove", "pointermove", h.OnPointerMove},
		{"OnPointerUp", "pointerup", h.OnPointerUp},
		{"OnClose", "close", h.OnClose},
		{"OnDrop", "drop", h.OnDrop},
		{"OnPaste", "paste", h.OnPaste},
		{"OnLoad", "load", h.OnLoad},
		{"OnError", "error", h.OnError},

		// Mouse helpers
		{"OnDblClick", "dblclick", h.OnDblClick},
		{"OnContextMenu", "contextmenu", h.OnContextMenu},
		{"OnMouseDown", "mousedown", h.OnMouseDown},
		{"OnMouseUp", "mouseup", h.OnMouseUp},
		{"OnMouseMove", "mousemove", h.OnMouseMove},
		{"OnMouseEnter", "mouseenter", h.OnMouseEnter},
		{"OnMouseLeave", "mouseleave", h.OnMouseLeave},

		// Pointer & Wheel helpers
		{"OnPointerCancel", "pointercancel", h.OnPointerCancel},
		{"OnPointerEnter", "pointerenter", h.OnPointerEnter},
		{"OnPointerLeave", "pointerleave", h.OnPointerLeave},
		{"OnWheel", "wheel", h.OnWheel},

		// Touch helpers
		{"OnTouchStart", "touchstart", h.OnTouchStart},
		{"OnTouchMove", "touchmove", h.OnTouchMove},
		{"OnTouchEnd", "touchend", h.OnTouchEnd},
		{"OnTouchCancel", "touchcancel", h.OnTouchCancel},

		// Drag & Drop helpers
		{"OnDragStart", "dragstart", h.OnDragStart},
		{"OnDragOver", "dragover", h.OnDragOver},
		{"OnDragEnter", "dragenter", h.OnDragEnter},
		{"OnDragLeave", "dragleave", h.OnDragLeave},
		{"OnDragEnd", "dragend", h.OnDragEnd},

		// Clipboard helpers
		{"OnCopy", "copy", h.OnCopy},
		{"OnCut", "cut", h.OnCut},

		// Form & Input helpers
		{"OnBeforeInput", "beforeinput", h.OnBeforeInput},
		{"OnInvalid", "invalid", h.OnInvalid},
		{"OnReset", "reset", h.OnReset},
		{"OnSelect", "select", h.OnSelect},

		// Scroll, Motion & Interactive HTML helpers
		{"OnScroll", "scroll", h.OnScroll},
		{"OnScrollEnd", "scrollend", h.OnScrollEnd},
		{"OnTransitionEnd", "transitionend", h.OnTransitionEnd},
		{"OnAnimationEnd", "animationend", h.OnAnimationEnd},
		{"OnToggle", "toggle", h.OnToggle},
		{"OnCancel", "cancel", h.OnCancel},
	}

	for _, tc := range helpers {
		t.Run(tc.name, func(t *testing.T) {
			// nil fn must return nil item
			if item := tc.build(nil); item != nil {
				t.Fatalf("%s(nil) = %#v, want nil", tc.name, item)
			}

			// Default options: event name matches, prevent=false, all flags false/zero
			var gotType string
			item := tc.build(func(ev h.Event) {
				gotType = ev.Type()
			})
			eh, ok := item.(view.EventHandler)
			if !ok {
				t.Fatalf("%s() returned %T, want view.EventHandler", tc.name, item)
			}
			if eh.Event != tc.wantEvent {
				t.Fatalf("%s() Event = %q, want %q", tc.name, eh.Event, tc.wantEvent)
			}
			if eh.Prevent || eh.Stop || eh.Passive || eh.Capture || eh.Debounce != 0 || eh.Throttle != 0 {
				t.Fatalf("%s() default flags unexpected: %+v", tc.name, eh)
			}
			eh.Fn(view.EventData{Type: tc.wantEvent})
			if gotType != tc.wantEvent {
				t.Fatalf("%s() handler received Type = %q, want %q", tc.name, gotType, tc.wantEvent)
			}

			// All options applied cleanly
			optItem := tc.build(
				func(h.Event) {},
				nil,
				h.Prevent(),
				h.Stop(),
				h.Passive(),
				h.Capture(),
				h.Debounce(150*time.Millisecond),
				h.Throttle(50*time.Millisecond),
			)
			oeh, ok := optItem.(view.EventHandler)
			if !ok {
				t.Fatalf("%s(opts) returned %T, want view.EventHandler", tc.name, optItem)
			}
			if oeh.Event != tc.wantEvent {
				t.Fatalf("%s(opts) Event = %q, want %q", tc.name, oeh.Event, tc.wantEvent)
			}
			if !oeh.Prevent {
				t.Fatalf("%s(Prevent) Prevent = false, want true", tc.name)
			}
			if !oeh.Stop {
				t.Fatalf("%s(Stop) Stop = false, want true", tc.name)
			}
			if !oeh.Passive {
				t.Fatalf("%s(Passive) Passive = false, want true", tc.name)
			}
			if !oeh.Capture {
				t.Fatalf("%s(Capture) Capture = false, want true", tc.name)
			}
			if oeh.Debounce != 150*time.Millisecond {
				t.Fatalf("%s(Debounce) = %v, want 150ms", tc.name, oeh.Debounce)
			}
			if oeh.Throttle != 50*time.Millisecond {
				t.Fatalf("%s(Throttle) = %v, want 50ms", tc.name, oeh.Throttle)
			}

			// AllowDefault overrides Prevent
			allowItem := tc.build(func(h.Event) {}, h.Prevent(), h.AllowDefault())
			aeh := allowItem.(view.EventHandler)
			if aeh.Prevent {
				t.Fatalf("%s(Prevent, AllowDefault) Prevent = true, want false", tc.name)
			}
		})
	}

	// Generic h.On edge cases
	if item := h.On("", func(h.Event) {}); item != nil {
		t.Fatalf("On(\"\", fn) = %#v, want nil", item)
	}
	if item := h.On("custom-event", nil); item != nil {
		t.Fatalf("On(\"custom-event\", nil) = %#v, want nil", item)
	}
	custom := h.On("custom-event", func(h.Event) {}, h.Prevent(), h.Stop(), h.Capture())
	ceh, ok := custom.(view.EventHandler)
	if !ok || ceh.Event != "custom-event" || !ceh.Prevent || !ceh.Stop || !ceh.Capture {
		t.Fatalf("On(custom-event) = %#v, unexpected", custom)
	}
}
