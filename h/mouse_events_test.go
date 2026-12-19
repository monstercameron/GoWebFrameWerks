package h_test

import (
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func TestMouseButtonConstantsAndPredicates(t *testing.T) {
	if h.MouseButtonPrimary != 0 ||
		h.MouseButtonAuxiliary != 1 ||
		h.MouseButtonSecondary != 2 ||
		h.MouseButtonBack != 3 ||
		h.MouseButtonForward != 4 {
		t.Fatalf("unexpected MouseButton constants: %d %d %d %d %d",
			h.MouseButtonPrimary, h.MouseButtonAuxiliary, h.MouseButtonSecondary,
			h.MouseButtonBack, h.MouseButtonForward)
	}
	if h.MouseButtonsPrimary != 1 ||
		h.MouseButtonsSecondary != 2 ||
		h.MouseButtonsAuxiliary != 4 ||
		h.MouseButtonsBack != 8 ||
		h.MouseButtonsForward != 16 {
		t.Fatalf("unexpected MouseButtons bitmask constants: %d %d %d %d %d",
			h.MouseButtonsPrimary, h.MouseButtonsSecondary, h.MouseButtonsAuxiliary,
			h.MouseButtonsBack, h.MouseButtonsForward)
	}

	cases := []struct {
		name        string
		button      int
		buttons     int
		wantPrimary bool
		wantMiddle  bool
		wantRight   bool
	}{
		{"primary", h.MouseButtonPrimary, h.MouseButtonsPrimary, true, false, false},
		{"middle", h.MouseButtonAuxiliary, h.MouseButtonsAuxiliary, false, true, false},
		{"right", h.MouseButtonSecondary, h.MouseButtonsSecondary, false, false, true},
		{"back", h.MouseButtonBack, h.MouseButtonsBack, false, false, false},
		{"forward", h.MouseButtonForward, h.MouseButtonsForward, false, false, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ev := h.NewEvent(view.EventData{Button: tc.button, Buttons: tc.buttons})
			if ev.IsPrimaryButton() != tc.wantPrimary {
				t.Fatalf("IsPrimaryButton() = %v, want %v", ev.IsPrimaryButton(), tc.wantPrimary)
			}
			if ev.IsMiddleButton() != tc.wantMiddle {
				t.Fatalf("IsMiddleButton() = %v, want %v", ev.IsMiddleButton(), tc.wantMiddle)
			}
			if ev.IsRightButton() != tc.wantRight {
				t.Fatalf("IsRightButton() = %v, want %v", ev.IsRightButton(), tc.wantRight)
			}
			if !ev.HasButton(tc.buttons) {
				t.Fatalf("HasButton(%d) = false, want true", tc.buttons)
			}
		})
	}

	chord := h.NewEvent(view.EventData{
		Button:  h.MouseButtonSecondary,
		Buttons: h.MouseButtonsPrimary | h.MouseButtonsSecondary | h.MouseButtonsBack,
	})
	if !chord.HasButton(h.MouseButtonsPrimary) ||
		!chord.HasButton(h.MouseButtonsSecondary) ||
		!chord.HasButton(h.MouseButtonsBack) ||
		chord.HasButton(h.MouseButtonsAuxiliary) ||
		chord.HasButton(h.MouseButtonsForward) {
		t.Fatalf("HasButton bitmask mismatch for chord Buttons=%d", chord.Buttons())
	}
}

func TestMouseEventCoordinatesAndDeltas(t *testing.T) {
	ev := h.NewEvent(view.EventData{
		Type:      "mousemove",
		ClientX:   100.5,
		ClientY:   200.25,
		PageX:     150.75,
		PageY:     950.5,
		ScreenX:   1280.0,
		ScreenY:   720.5,
		OffsetX:   12.25,
		OffsetY:   24.75,
		MovementX: -4.5,
		MovementY: 9.25,
	})
	if ev.ClientX() != 100.5 || ev.ClientY() != 200.25 {
		t.Fatalf("Client coords = (%v, %v), want (100.5, 200.25)", ev.ClientX(), ev.ClientY())
	}
	if ev.PageX() != 150.75 || ev.PageY() != 950.5 {
		t.Fatalf("Page coords = (%v, %v), want (150.75, 950.5)", ev.PageX(), ev.PageY())
	}
	if ev.ScreenX() != 1280.0 || ev.ScreenY() != 720.5 {
		t.Fatalf("Screen coords = (%v, %v), want (1280, 720.5)", ev.ScreenX(), ev.ScreenY())
	}
	if ev.OffsetX() != 12.25 || ev.OffsetY() != 24.75 {
		t.Fatalf("Offset coords = (%v, %v), want (12.25, 24.75)", ev.OffsetX(), ev.OffsetY())
	}
	if ev.MovementX() != -4.5 || ev.MovementY() != 9.25 {
		t.Fatalf("Movement deltas = (%v, %v), want (-4.5, 9.25)", ev.MovementX(), ev.MovementY())
	}
}

func TestRightClickAndDblClickHelpers(t *testing.T) {
	// nil callbacks return nil items
	if h.OnRightClick(nil) != nil {
		t.Fatal("OnRightClick(nil) want nil")
	}
	if h.RightClick(nil) != nil {
		t.Fatal("RightClick(nil) want nil")
	}
	if h.DblClick(nil) != nil {
		t.Fatal("DblClick(nil) want nil")
	}

	// OnRightClick sets Prevent=true synchronously by default
	var gotRight h.Event
	rc := h.OnRightClick(func(e h.Event) { gotRight = e }).(view.EventHandler)
	if rc.Event != "contextmenu" || !rc.Prevent {
		t.Fatalf("OnRightClick = %+v, want Event=contextmenu Prevent=true", rc)
	}
	rc.Fn(view.EventData{Type: "contextmenu", Button: h.MouseButtonSecondary, ClientX: 42, ClientY: 84})
	if !gotRight.IsRightButton() || gotRight.ClientX() != 42 || gotRight.ClientY() != 84 {
		t.Fatalf("OnRightClick handler got unexpected event: %+v", gotRight)
	}

	// OnRightClick with AllowDefault disables Prevent
	rcAllow := h.OnRightClick(func(h.Event) {}, h.AllowDefault(), h.Stop()).(view.EventHandler)
	if rcAllow.Prevent || !rcAllow.Stop {
		t.Fatalf("OnRightClick(AllowDefault, Stop) = %+v, want Prevent=false Stop=true", rcAllow)
	}

	// RightClick zero-arg helper sets Prevent=true by default and supports AllowDefault/options
	rightCalled := 0
	rcZero := h.RightClick(func() { rightCalled++ }).(view.EventHandler)
	if rcZero.Event != "contextmenu" || !rcZero.Prevent {
		t.Fatalf("RightClick = %+v, want Event=contextmenu Prevent=true", rcZero)
	}
	rcZero.Fn(view.EventData{Type: "contextmenu"})
	if rightCalled != 1 {
		t.Fatalf("RightClick called = %d, want 1", rightCalled)
	}

	rcZeroAllow := h.OnRightClick(func(h.Event) {}, h.AllowDefault(), h.Capture()).(view.EventHandler)
	if rcZeroAllow.Prevent || !rcZeroAllow.Capture {
		t.Fatalf("OnRightClick(AllowDefault, Capture) = %+v, want Prevent=false Capture=true", rcZeroAllow)
	}

	// DblClick is the zero-argument helper; OnDblClick takes the event and options.
	dblCalled := 0
	dbl := h.OnDblClick(func(h.Event) { dblCalled++ }, h.Stop(), h.Debounce(25*time.Millisecond)).(view.EventHandler)
	if dbl.Event != "dblclick" || dbl.Prevent || !dbl.Stop || dbl.Debounce != 25*time.Millisecond {
		t.Fatalf("OnDblClick = %+v, unexpected", dbl)
	}
	dbl.Fn(view.EventData{Type: "dblclick", Detail: 2})
	if dblCalled != 1 {
		t.Fatalf("DblClick called = %d, want 1", dblCalled)
	}
}

func TestOnMiddleClickFilteringAndDefaultPrevention(t *testing.T) {
	if h.OnMiddleClick(nil) != nil {
		t.Fatal("OnMiddleClick(nil) want nil")
	}

	// Default behavior: only triggers for Button == MouseButtonAuxiliary and calls PreventDefault()
	var calls int
	var sawPrevented bool
	eh := h.OnMiddleClick(func(e h.Event) {
		calls++
		sawPrevented = e.DefaultPrevented()
	}, h.Stop()).(view.EventHandler)

	if eh.Event != "auxclick" {
		t.Fatalf("OnMiddleClick Event = %q, want auxclick", eh.Event)
	}
	if eh.Prevent {
		t.Fatal("OnMiddleClick must not set unconditional EventHandler.Prevent (only middle button should prevent default)")
	}
	if !eh.Stop {
		t.Fatal("OnMiddleClick did not forward Stop() option")
	}

	// Right-click auxclick (button == 2) must be ignored and must NOT call PreventDefault
	rightPrevented := false
	eh.Fn(view.EventData{
		Type:      "auxclick",
		Button:    h.MouseButtonSecondary,
		PreventFn: func() { rightPrevented = true },
	})
	if calls != 0 || rightPrevented {
		t.Fatalf("OnMiddleClick fired or prevented on button=2: calls=%d prevented=%v", calls, rightPrevented)
	}

	// Middle-click auxclick (button == 1) must fire and call PreventDefault
	middlePrevented := false
	eh.Fn(view.EventData{
		Type:      "auxclick",
		Button:    h.MouseButtonAuxiliary,
		PreventFn: func() { middlePrevented = true },
	})
	if calls != 1 || !middlePrevented || !sawPrevented {
		t.Fatalf("OnMiddleClick on button=1: calls=%d prevented=%v sawPrevented=%v", calls, middlePrevented, sawPrevented)
	}

	// With AllowDefault(), middle-click fires WITHOUT calling PreventDefault
	allowCalls := 0
	allowPrevented := false
	allowEh := h.OnMiddleClick(func(e h.Event) {
		allowCalls++
		if e.DefaultPrevented() {
			t.Error("expected DefaultPrevented() == false with AllowDefault()")
		}
	}, h.AllowDefault()).(view.EventHandler)
	allowEh.Fn(view.EventData{
		Type:      "auxclick",
		Button:    h.MouseButtonAuxiliary,
		PreventFn: func() { allowPrevented = true },
	})
	if allowCalls != 1 || allowPrevented {
		t.Fatalf("OnMiddleClick(AllowDefault) on button=1: calls=%d prevented=%v", allowCalls, allowPrevented)
	}
}
