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
		ScreenX:          1920.25,
		ScreenY:          1080.75,
		OffsetX:          14.5,
		OffsetY:          28.25,
		MovementX:        -3.5,
		MovementY:        6.75,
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
	if got := ev.ScreenX(); got != 1920.25 {
		t.Fatalf("ScreenX() = %v, want 1920.25", got)
	}
	if got := ev.ScreenY(); got != 1080.75 {
		t.Fatalf("ScreenY() = %v, want 1080.75", got)
	}
	if got := ev.OffsetX(); got != 14.5 {
		t.Fatalf("OffsetX() = %v, want 14.5", got)
	}
	if got := ev.OffsetY(); got != 28.25 {
		t.Fatalf("OffsetY() = %v, want 28.25", got)
	}
	if got := ev.MovementX(); got != -3.5 {
		t.Fatalf("MovementX() = %v, want -3.5", got)
	}
	if got := ev.MovementY(); got != 6.75 {
		t.Fatalf("MovementY() = %v, want 6.75", got)
	}
	if !ev.IsRightButton() || ev.IsPrimaryButton() || ev.IsMiddleButton() {
		t.Fatalf("button predicates for Button=2 unexpected: primary=%v middle=%v right=%v",
			ev.IsPrimaryButton(), ev.IsMiddleButton(), ev.IsRightButton())
	}
	if !ev.HasButton(h.MouseButtonsPrimary) || !ev.HasButton(h.MouseButtonsSecondary) || ev.HasButton(h.MouseButtonsAuxiliary) {
		t.Fatalf("HasButton for Buttons=3 unexpected")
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
		zero.ScreenX() != 0 || zero.ScreenY() != 0 ||
		zero.OffsetX() != 0 || zero.OffsetY() != 0 ||
		zero.MovementX() != 0 || zero.MovementY() != 0 ||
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
		name           string
		wantEvent      string
		defaultPrevent bool
		build          func(fn func(h.Event), opts ...h.EventOption) h.Item
	}

	helpers := []helperSpec{
		// Core / existing helpers
		{"OnChange", "change", false, h.OnChange},
		{"OnInput", "input", false, h.OnInput},
		{"OnKeyDown", "keydown", false, h.OnKeyDown},
		{"OnKeyUp", "keyup", false, h.OnKeyUp},
		{"OnFocus", "focus", false, h.OnFocus},
		{"OnBlur", "blur", false, h.OnBlur},
		{"OnFocusIn", "focusin", false, h.OnFocusIn},
		{"OnFocusOut", "focusout", false, h.OnFocusOut},
		{"OnCompositionStart", "compositionstart", false, h.OnCompositionStart},
		{"OnCompositionUpdate", "compositionupdate", false, h.OnCompositionUpdate},
		{"OnCompositionEnd", "compositionend", false, h.OnCompositionEnd},
		{"OnPointerDown", "pointerdown", false, h.OnPointerDown},
		{"OnPointerMove", "pointermove", false, h.OnPointerMove},
		{"OnPointerUp", "pointerup", false, h.OnPointerUp},
		{"OnClose", "close", false, h.OnClose},
		{"OnDrop", "drop", false, h.OnDrop},
		{"OnPaste", "paste", false, h.OnPaste},
		{"OnLoad", "load", false, h.OnLoad},
		{"OnError", "error", false, h.OnError},

		// Mouse helpers
		{"OnClick", "click", false, h.OnClick},
		{"OnDblClick", "dblclick", false, h.OnDblClick},
		{"OnAuxClick", "auxclick", false, h.OnAuxClick},
		{"OnContextMenu", "contextmenu", false, h.OnContextMenu},
		{"OnRightClick", "contextmenu", true, h.OnRightClick},
		{"OnMouseDown", "mousedown", false, h.OnMouseDown},
		{"OnMouseUp", "mouseup", false, h.OnMouseUp},
		{"OnMouseMove", "mousemove", false, h.OnMouseMove},
		{"OnMouseEnter", "mouseenter", false, h.OnMouseEnter},
		{"OnMouseLeave", "mouseleave", false, h.OnMouseLeave},
		{"OnMouseOver", "mouseover", false, h.OnMouseOver},
		{"OnMouseOut", "mouseout", false, h.OnMouseOut},

		// Pointer & Wheel helpers
		{"OnPointerCancel", "pointercancel", false, h.OnPointerCancel},
		{"OnPointerEnter", "pointerenter", false, h.OnPointerEnter},
		{"OnPointerLeave", "pointerleave", false, h.OnPointerLeave},
		{"OnPointerOver", "pointerover", false, h.OnPointerOver},
		{"OnPointerOut", "pointerout", false, h.OnPointerOut},
		{"OnGotPointerCapture", "gotpointercapture", false, h.OnGotPointerCapture},
		{"OnLostPointerCapture", "lostpointercapture", false, h.OnLostPointerCapture},
		{"OnWheel", "wheel", false, h.OnWheel},

		// Touch helpers
		{"OnTouchStart", "touchstart", false, h.OnTouchStart},
		{"OnTouchMove", "touchmove", false, h.OnTouchMove},
		{"OnTouchEnd", "touchend", false, h.OnTouchEnd},
		{"OnTouchCancel", "touchcancel", false, h.OnTouchCancel},

		// Drag & Drop helpers
		{"OnDrag", "drag", false, h.OnDrag},
		{"OnDragStart", "dragstart", false, h.OnDragStart},
		{"OnDragOver", "dragover", false, h.OnDragOver},
		{"OnDragEnter", "dragenter", false, h.OnDragEnter},
		{"OnDragLeave", "dragleave", false, h.OnDragLeave},
		{"OnDragEnd", "dragend", false, h.OnDragEnd},

		// Clipboard helpers
		{"OnCopy", "copy", false, h.OnCopy},
		{"OnCut", "cut", false, h.OnCut},

		// Form & Input helpers
		{"OnSubmit", "submit", true, h.OnSubmit},
		{"OnFormData", "formdata", false, h.OnFormData},
		{"OnBeforeInput", "beforeinput", false, h.OnBeforeInput},
		{"OnInvalid", "invalid", false, h.OnInvalid},
		{"OnReset", "reset", false, h.OnReset},
		{"OnSelect", "select", false, h.OnSelect},
		{"OnSelectionChange", "selectionchange", false, h.OnSelectionChange},

		// Scroll, Motion, Resource & Interactive HTML helpers
		{"OnScroll", "scroll", false, h.OnScroll},
		{"OnScrollEnd", "scrollend", false, h.OnScrollEnd},
		{"OnResize", "resize", false, h.OnResize},
		{"OnTransitionStart", "transitionstart", false, h.OnTransitionStart},
		{"OnTransitionRun", "transitionrun", false, h.OnTransitionRun},
		{"OnTransitionEnd", "transitionend", false, h.OnTransitionEnd},
		{"OnTransitionCancel", "transitioncancel", false, h.OnTransitionCancel},
		{"OnAnimationStart", "animationstart", false, h.OnAnimationStart},
		{"OnAnimationIteration", "animationiteration", false, h.OnAnimationIteration},
		{"OnAnimationEnd", "animationend", false, h.OnAnimationEnd},
		{"OnAnimationCancel", "animationcancel", false, h.OnAnimationCancel},
		{"OnBeforeToggle", "beforetoggle", false, h.OnBeforeToggle},
		{"OnToggle", "toggle", false, h.OnToggle},
		{"OnCancel", "cancel", false, h.OnCancel},
		{"OnAbort", "abort", false, h.OnAbort},
		{"OnLoadStart", "loadstart", false, h.OnLoadStart},
		{"OnLoadEnd", "loadend", false, h.OnLoadEnd},
		{"OnProgress", "progress", false, h.OnProgress},

		// HTML Media (<audio>/<video>) helpers
		{"OnPlay", "play", false, h.OnPlay},
		{"OnPause", "pause", false, h.OnPause},
		{"OnEnded", "ended", false, h.OnEnded},
		{"OnPlaying", "playing", false, h.OnPlaying},
		{"OnWaiting", "waiting", false, h.OnWaiting},
		{"OnSeeking", "seeking", false, h.OnSeeking},
		{"OnSeeked", "seeked", false, h.OnSeeked},
		{"OnTimeUpdate", "timeupdate", false, h.OnTimeUpdate},
		{"OnDurationChange", "durationchange", false, h.OnDurationChange},
		{"OnLoadedMetadata", "loadedmetadata", false, h.OnLoadedMetadata},
		{"OnLoadedData", "loadeddata", false, h.OnLoadedData},
		{"OnCanPlay", "canplay", false, h.OnCanPlay},
		{"OnCanPlayThrough", "canplaythrough", false, h.OnCanPlayThrough},
		{"OnRateChange", "ratechange", false, h.OnRateChange},
		{"OnVolumeChange", "volumechange", false, h.OnVolumeChange},
		{"OnStalled", "stalled", false, h.OnStalled},
		{"OnSuspend", "suspend", false, h.OnSuspend},
		{"OnEmptied", "emptied", false, h.OnEmptied},
	}

	for _, tc := range helpers {
		t.Run(tc.name, func(t *testing.T) {
			// nil fn must return nil item
			if item := tc.build(nil); item != nil {
				t.Fatalf("%s(nil) = %#v, want nil", tc.name, item)
			}

			// Default options: event name matches, prevent matches defaultPrevent, other flags false/zero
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
			if eh.Prevent != tc.defaultPrevent || eh.Stop || eh.Passive || eh.Capture || eh.Debounce != 0 || eh.Throttle != 0 {
				t.Fatalf("%s() default flags unexpected: %+v (want Prevent=%v)", tc.name, eh, tc.defaultPrevent)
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

			// AllowDefault overrides Prevent (and defaultPrevent)
			allowItem := tc.build(func(h.Event) {}, h.Prevent(), h.AllowDefault())
			aeh := allowItem.(view.EventHandler)
			if aeh.Prevent {
				t.Fatalf("%s(Prevent, AllowDefault) Prevent = true, want false", tc.name)
			}
			if tc.defaultPrevent {
				optOut := tc.build(func(h.Event) {}, h.AllowDefault()).(view.EventHandler)
				if optOut.Prevent {
					t.Fatalf("%s(AllowDefault) Prevent = true, want false", tc.name)
				}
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

func TestItemsFlatteningAndNilFiltering(t *testing.T) {
	if got := h.Items(); got != nil {
		t.Fatalf("Items() = %#v, want nil", got)
	}
	if got := h.Items(nil, nil); got != nil {
		t.Fatalf("Items(nil, nil) = %#v, want nil", got)
	}
	if got := h.Items(nil, h.Items(nil), nil); got != nil {
		t.Fatalf("Items(nested nils) = %#v, want nil", got)
	}

	single := h.Items(nil, h.ID("only"), nil)
	if attr, ok := single.(view.Attr); !ok || attr.Name != "id" || attr.Value != "only" {
		t.Fatalf("Items(nil, single, nil) = %#v, want unwrapped view.Attr(id=only)", single)
	}

	nested := h.Items(
		nil,
		h.ID("root"),
		h.Items(
			nil,
			h.Attr("data-a", "1"),
			h.Items(h.Attr("data-b", "2"), nil, h.OnKeyDown(func(h.Event) {})),
		),
		nil,
		h.T("hello"),
	)
	grp, ok := nested.(view.ItemGroup)
	if !ok {
		t.Fatalf("Items(nested) returned %T, want view.ItemGroup", nested)
	}
	if len(grp.Items) != 5 {
		t.Fatalf("Items(nested) len = %d, want 5", len(grp.Items))
	}
	for i, it := range grp.Items {
		if it == nil {
			t.Fatalf("Items(nested)[%d] is nil", i)
		}
		if _, isGroup := it.(view.ItemGroup); isGroup {
			t.Fatalf("Items(nested)[%d] was not flattened: %#v", i, it)
		}
	}

	// Verify element and fragment builders flatten nested Items and drop nils.
	elNode, ok := h.Div(nil, nested, nil).(*view.ElementNode)
	if !ok {
		t.Fatalf("Div() returned unexpected type")
	}
	if len(elNode.Items) != 5 {
		t.Fatalf("Div(nested) Items len = %d, want 5", len(elNode.Items))
	}
	for i, it := range elNode.Items {
		if it == nil {
			t.Fatalf("Div(nested).Items[%d] is nil", i)
		}
		if _, isGroup := it.(view.ItemGroup); isGroup {
			t.Fatalf("Div(nested).Items[%d] remained view.ItemGroup", i)
		}
	}

	fragNode, ok := h.Fragment(nil, nested, nil).(*view.FragmentNode)
	if !ok {
		t.Fatalf("Fragment() returned unexpected type")
	}
	if len(fragNode.Items) != 5 {
		t.Fatalf("Fragment(nested) Items len = %d, want 5", len(fragNode.Items))
	}
}

func TestGlobalEventHelpersOnDocumentAndOnWindow(t *testing.T) {
	specs := []struct {
		name       string
		wantTarget string
		build      func(name string, fn func(h.Event), opts ...h.EventOption) h.Item
	}{
		{"OnDocument", "document", h.OnDocument},
		{"OnWindow", "window", h.OnWindow},
	}

	for _, tc := range specs {
		t.Run(tc.name, func(t *testing.T) {
			if item := tc.build("", func(h.Event) {}); item != nil {
				t.Fatalf("%s(\"\", fn) = %#v, want nil", tc.name, item)
			}
			if item := tc.build("keydown", nil); item != nil {
				t.Fatalf("%s(\"keydown\", nil) = %#v, want nil", tc.name, item)
			}

			var gotKey string
			item := tc.build("keydown", func(ev h.Event) {
				gotKey = ev.Key()
			})
			gh, ok := item.(view.GlobalEventHandler)
			if !ok {
				t.Fatalf("%s() returned %T, want view.GlobalEventHandler", tc.name, item)
			}
			if gh.Target != tc.wantTarget {
				t.Fatalf("%s() Target = %q, want %q", tc.name, gh.Target, tc.wantTarget)
			}
			if gh.Handler.Event != "keydown" {
				t.Fatalf("%s() Handler.Event = %q, want %q", tc.name, gh.Handler.Event, "keydown")
			}
			if gh.Handler.Prevent || gh.Handler.Stop || gh.Handler.Passive || gh.Handler.Capture ||
				gh.Handler.Debounce != 0 || gh.Handler.Throttle != 0 {
				t.Fatalf("%s() default Handler flags unexpected: %+v", tc.name, gh.Handler)
			}
			gh.Handler.Fn(view.EventData{Type: "keydown", Key: "Escape"})
			if gotKey != "Escape" {
				t.Fatalf("%s() handler got Key = %q, want %q", tc.name, gotKey, "Escape")
			}

			optItem := tc.build(
				"resize",
				func(h.Event) {},
				nil,
				h.Prevent(),
				h.Stop(),
				h.Passive(),
				h.Capture(),
				h.Debounce(100*time.Millisecond),
				h.Throttle(25*time.Millisecond),
			)
			ogh, ok := optItem.(view.GlobalEventHandler)
			if !ok {
				t.Fatalf("%s(opts) returned %T, want view.GlobalEventHandler", tc.name, optItem)
			}
			if ogh.Target != tc.wantTarget || ogh.Handler.Event != "resize" {
				t.Fatalf("%s(opts) target/event = (%q, %q), want (%q, %q)", tc.name, ogh.Target, ogh.Handler.Event, tc.wantTarget, "resize")
			}
			if !ogh.Handler.Prevent || !ogh.Handler.Stop || !ogh.Handler.Passive || !ogh.Handler.Capture {
				t.Fatalf("%s(opts) boolean flags not applied: %+v", tc.name, ogh.Handler)
			}
			if ogh.Handler.Debounce != 100*time.Millisecond || ogh.Handler.Throttle != 25*time.Millisecond {
				t.Fatalf("%s(opts) timing options = (%v, %v), want (100ms, 25ms)", tc.name, ogh.Handler.Debounce, ogh.Handler.Throttle)
			}

			allowItem := tc.build("keydown", func(h.Event) {}, h.Prevent(), h.AllowDefault())
			agh := allowItem.(view.GlobalEventHandler)
			if agh.Handler.Prevent {
				t.Fatalf("%s(Prevent, AllowDefault) Prevent = true, want false", tc.name)
			}
		})
	}
}
