//go:build !js || !wasm

package testkit_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func TestRightClickDefaultPreventionAndAllowDefault(t *testing.T) {
	var (
		onRightEvent h.Event
		zeroCalls    int
		allowCalls   int
		ctxMenuCalls int
	)

	dom := testkit.Mount(t, func(_ context.Context) h.Node {
		return h.Div(
			h.Div(
				h.TestID("right-ev"),
				h.OnRightClick(func(e h.Event) { onRightEvent = e }),
			),
			h.Div(
				h.TestID("right-zero"),
				h.RightClick(func() { zeroCalls++ }),
			),
			h.Div(
				h.TestID("right-allow"),
				h.OnRightClick(func(h.Event) { allowCalls++ }, h.AllowDefault()),
			),
			h.Div(
				h.TestID("ctx-raw"),
				h.OnContextMenu(func(h.Event) { ctxMenuCalls++ }),
			),
		)
	})

	if prevented := dom.ByTestID("right-ev").RightClickAt(125, 260); !prevented {
		t.Fatal("OnRightClick did not prevent default context menu")
	}
	if !onRightEvent.IsRightButton() || !onRightEvent.HasButton(h.MouseButtonsSecondary) {
		t.Fatalf("OnRightClick button state unexpected: button=%d buttons=%d", onRightEvent.Button(), onRightEvent.Buttons())
	}
	if onRightEvent.ClientX() != 125 || onRightEvent.ClientY() != 260 ||
		onRightEvent.PageX() != 125 || onRightEvent.PageY() != 260 ||
		onRightEvent.OffsetX() != 125 || onRightEvent.OffsetY() != 260 ||
		onRightEvent.ScreenX() != 125 || onRightEvent.ScreenY() != 260 {
		t.Fatalf("RightClickAt coordinates unexpected: client=(%v,%v) page=(%v,%v) offset=(%v,%v) screen=(%v,%v)",
			onRightEvent.ClientX(), onRightEvent.ClientY(),
			onRightEvent.PageX(), onRightEvent.PageY(),
			onRightEvent.OffsetX(), onRightEvent.OffsetY(),
			onRightEvent.ScreenX(), onRightEvent.ScreenY())
	}
	if !onRightEvent.DefaultPrevented() {
		t.Fatal("expected OnRightClick handler to observe DefaultPrevented() == true")
	}

	if prevented := dom.ByTestID("right-zero").RightClick(); !prevented {
		t.Fatal("RightClick() helper did not prevent default context menu")
	}
	if zeroCalls != 1 {
		t.Fatalf("RightClick zeroCalls = %d, want 1", zeroCalls)
	}

	if prevented := dom.ByTestID("right-allow").RightClick(); prevented {
		t.Fatal("OnRightClick(..., AllowDefault()) unexpectedly prevented default")
	}
	if allowCalls != 1 {
		t.Fatalf("OnRightClick(AllowDefault) allowCalls = %d, want 1", allowCalls)
	}

	if prevented := dom.ByTestID("ctx-raw").RightClick(); prevented {
		t.Fatal("OnContextMenu without Prevent() unexpectedly prevented default")
	}
	if ctxMenuCalls != 1 {
		t.Fatalf("OnContextMenu ctxMenuCalls = %d, want 1", ctxMenuCalls)
	}
}

func TestAllW3CMouseHelpersInHeadlessDOM(t *testing.T) {
	var (
		clickEv    h.Event
		dblZero    int
		dblEv      h.Event
		auxEv      h.Event
		midCount   int
		downEv     h.Event
		upEv       h.Event
		moveEv     h.Event
		enterCount int
		leaveCount int
		overCount  int
		outCount   int
		wheelEv    h.Event
	)

	dom := testkit.Mount(t, func(_ context.Context) h.Node {
		return h.Div(
			h.TestID("surface"),
			h.OnClick(func(e h.Event) { clickEv = e }),
			h.DblClick(func() { dblZero++ }),
			h.OnDblClick(func(e h.Event) { dblEv = e }),
			h.OnAuxClick(func(e h.Event) { auxEv = e }),
			h.OnMiddleClick(func(e h.Event) {
				if e.IsMiddleButton() {
					midCount++
				}
			}),
			h.OnMouseDown(func(e h.Event) { downEv = e }),
			h.OnMouseUp(func(e h.Event) { upEv = e }),
			h.OnMouseMove(func(e h.Event) { moveEv = e }),
			h.OnMouseEnter(func(h.Event) { enterCount++ }),
			h.OnMouseLeave(func(h.Event) { leaveCount++ }),
			h.OnMouseOver(func(h.Event) { overCount++ }),
			h.OnMouseOut(func(h.Event) { outCount++ }),
			h.OnWheel(func(e h.Event) { wheelEv = e }),
		)
	})

	s := dom.ByTestID("surface")
	s.Click()
	if clickEv.Type() != "click" || !clickEv.IsPrimaryButton() || clickEv.Detail() != 1 {
		t.Fatalf("Click event unexpected: type=%q button=%d detail=%d", clickEv.Type(), clickEv.Button(), clickEv.Detail())
	}

	s.DblClick()
	if dblZero != 1 || dblEv.Type() != "dblclick" || dblEv.Detail() != 2 {
		t.Fatalf("DblClick unexpected: dblZero=%d type=%q detail=%d", dblZero, dblEv.Type(), dblEv.Detail())
	}

	// MiddleClick fires both OnAuxClick and OnMiddleClick and prevents default
	if prevented := s.MiddleClick(); !prevented {
		t.Fatal("MiddleClick expected default prevented by OnMiddleClick")
	}
	if auxEv.Type() != "auxclick" || !auxEv.IsMiddleButton() || midCount != 1 {
		t.Fatalf("MiddleClick unexpected: auxType=%q button=%d midCount=%d", auxEv.Type(), auxEv.Button(), midCount)
	}

	// AuxClick with right button (button=2) fires OnAuxClick, ignores OnMiddleClick, does not prevent default
	if prevented := s.DispatchEvent("auxclick", view.EventData{Button: h.MouseButtonSecondary}); prevented {
		t.Fatal("auxclick button=2 unexpectedly prevented default")
	}
	if !auxEv.IsRightButton() || midCount != 1 {
		t.Fatalf("auxclick button=2 unexpected: isRight=%v midCount=%d", auxEv.IsRightButton(), midCount)
	}

	s.MouseDown(h.MouseButtonSecondary)
	if downEv.Type() != "mousedown" || !downEv.IsRightButton() || !downEv.HasButton(h.MouseButtonsSecondary) {
		t.Fatalf("MouseDown(2) unexpected: type=%q button=%d buttons=%d", downEv.Type(), downEv.Button(), downEv.Buttons())
	}

	s.MouseUp(h.MouseButtonSecondary)
	if upEv.Type() != "mouseup" || !upEv.IsRightButton() || upEv.Buttons() != 0 {
		t.Fatalf("MouseUp(2) unexpected: type=%q button=%d buttons=%d", upEv.Type(), upEv.Button(), upEv.Buttons())
	}

	s.MouseMove(310, 420)
	if moveEv.Type() != "mousemove" || moveEv.ClientX() != 310 || moveEv.ClientY() != 420 {
		t.Fatalf("MouseMove unexpected: type=%q (%v,%v)", moveEv.Type(), moveEv.ClientX(), moveEv.ClientY())
	}

	s.DispatchEvent("mousemove", view.EventData{MovementX: 12.5, MovementY: -7.5, OffsetX: 5, OffsetY: 9})
	if moveEv.MovementX() != 12.5 || moveEv.MovementY() != -7.5 || moveEv.OffsetX() != 5 || moveEv.OffsetY() != 9 {
		t.Fatalf("mousemove deltas unexpected: move=(%v,%v) offset=(%v,%v)",
			moveEv.MovementX(), moveEv.MovementY(), moveEv.OffsetX(), moveEv.OffsetY())
	}

	s.MouseEnter()
	s.MouseLeave()
	s.MouseOver()
	s.MouseOut()
	if enterCount != 1 || leaveCount != 1 || overCount != 1 || outCount != 1 {
		t.Fatalf("hover counts unexpected: enter=%d leave=%d over=%d out=%d", enterCount, leaveCount, overCount, outCount)
	}

	s.DispatchEvent("wheel", view.EventData{DeltaX: 4, DeltaY: -120, DeltaMode: 0, ClientX: 50, ClientY: 60})
	if wheelEv.Type() != "wheel" || wheelEv.DeltaX() != 4 || wheelEv.DeltaY() != -120 || wheelEv.ClientX() != 50 {
		t.Fatalf("wheel event unexpected: %+v", wheelEv)
	}
}

func TestMouseBubblingVsNonBubblingSemantics(t *testing.T) {
	var (
		parentLog []string
		childLog  []string
	)

	dom := testkit.Mount(t, func(_ context.Context) h.Node {
		return h.Div(
			h.TestID("parent"),
			h.OnClick(func(h.Event) { parentLog = append(parentLog, "click") }),
			h.OnDblClick(func(h.Event) { parentLog = append(parentLog, "dblclick") }),
			h.OnAuxClick(func(h.Event) { parentLog = append(parentLog, "auxclick") }),
			h.OnContextMenu(func(h.Event) { parentLog = append(parentLog, "contextmenu") }),
			h.OnMouseDown(func(h.Event) { parentLog = append(parentLog, "mousedown") }),
			h.OnMouseUp(func(h.Event) { parentLog = append(parentLog, "mouseup") }),
			h.OnMouseMove(func(h.Event) { parentLog = append(parentLog, "mousemove") }),
			h.OnMouseOver(func(h.Event) { parentLog = append(parentLog, "mouseover") }),
			h.OnMouseOut(func(h.Event) { parentLog = append(parentLog, "mouseout") }),
			h.OnMouseEnter(func(h.Event) { parentLog = append(parentLog, "mouseenter") }),
			h.OnMouseLeave(func(h.Event) { parentLog = append(parentLog, "mouseleave") }),
			h.OnFocus(func(h.Event) { parentLog = append(parentLog, "focus") }),
			h.OnFocusIn(func(h.Event) { parentLog = append(parentLog, "focusin") }),
			h.Button(
				h.TestID("child"),
				h.OnClick(func(h.Event) { childLog = append(childLog, "click") }),
				h.OnDblClick(func(h.Event) { childLog = append(childLog, "dblclick") }),
				h.OnAuxClick(func(h.Event) { childLog = append(childLog, "auxclick") }),
				h.OnContextMenu(func(h.Event) { childLog = append(childLog, "contextmenu") }),
				h.OnMouseDown(func(h.Event) { childLog = append(childLog, "mousedown") }),
				h.OnMouseUp(func(h.Event) { childLog = append(childLog, "mouseup") }),
				h.OnMouseMove(func(h.Event) { childLog = append(childLog, "mousemove") }),
				h.OnMouseOver(func(h.Event) { childLog = append(childLog, "mouseover") }),
				h.OnMouseOut(func(h.Event) { childLog = append(childLog, "mouseout") }),
				h.OnMouseEnter(func(h.Event) { childLog = append(childLog, "mouseenter") }),
				h.OnMouseLeave(func(h.Event) { childLog = append(childLog, "mouseleave") }),
				h.OnFocus(func(h.Event) { childLog = append(childLog, "focus") }),
				h.OnFocusIn(func(h.Event) { childLog = append(childLog, "focusin") }),
			),
		)
	})

	child := dom.ByTestID("child")
	child.Click()
	child.DblClick()
	child.MiddleClick()
	child.RightClick()
	child.MouseDown(h.MouseButtonPrimary)
	child.MouseUp(h.MouseButtonPrimary)
	child.MouseMove(10, 20)
	child.MouseOver()
	child.MouseOut()
	child.MouseEnter()
	child.MouseLeave()
	child.DispatchEvent("focus", view.EventData{})
	child.DispatchEvent("focusin", view.EventData{})

	wantChild := []string{
		"click", "dblclick", "auxclick", "contextmenu",
		"mousedown", "mouseup", "mousemove", "mouseover", "mouseout",
		"mouseenter", "mouseleave", "focus", "focusin",
	}
	wantParent := []string{
		"click", "dblclick", "auxclick", "contextmenu",
		"mousedown", "mouseup", "mousemove", "mouseover", "mouseout",
		"focusin",
	}

	if len(childLog) != len(wantChild) {
		t.Fatalf("childLog = %v, want %v", childLog, wantChild)
	}
	for i := range wantChild {
		if childLog[i] != wantChild[i] {
			t.Fatalf("childLog[%d] = %q, want %q (all=%v)", i, childLog[i], wantChild[i], childLog)
		}
	}

	if len(parentLog) != len(wantParent) {
		t.Fatalf("parentLog = %v, want %v (mouseenter/mouseleave/focus must NOT bubble)", parentLog, wantParent)
	}
	for i := range wantParent {
		if parentLog[i] != wantParent[i] {
			t.Fatalf("parentLog[%d] = %q, want %q (all=%v)", i, parentLog[i], wantParent[i], parentLog)
		}
	}
}

func TestA11yContextMenuWithRightClickAt(t *testing.T) {
	var selected string
	var cm *a11y.ContextMenu

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		cm = a11y.NewContextMenu(ctx, a11y.ContextMenuOptions{
			Items: []a11y.MenuItem{
				{ID: "rename", Label: "Rename"},
				{ID: "delete", Label: "Delete"},
			},
			OnSelect: func(_ int, item a11y.MenuItem) {
				selected = item.ID
			},
		})
		return h.Div(
			h.Div(
				h.TestID("canvas-item"),
				cm.TriggerItem(),
				h.T("Document.pdf"),
			),
			h.If(cm.Open(), func(_ context.Context) h.Node {
				return h.Div(
					h.TestID("ctx-popup"),
					cm.MenuItem(),
					h.Button(h.TestID("item-rename"), cm.ItemAttrs(0), h.T("Rename")),
					h.Button(h.TestID("item-delete"), cm.ItemAttrs(1), h.T("Delete")),
				)
			}),
		)
	})

	if dom.ByTestID("ctx-popup").Exists() {
		t.Fatal("context menu should be closed initially")
	}

	// Right-click at (180, 240) opens the menu at those exact coordinates and prevents browser default
	if prevented := dom.ByTestID("canvas-item").RightClickAt(180, 240); !prevented {
		t.Fatal("expected ContextMenu TriggerItem to prevent default context menu")
	}
	if !dom.ByTestID("ctx-popup").Exists() {
		t.Fatal("expected context menu popup to render after RightClickAt")
	}
	pos := cm.Position()(rx.Untracked())
	if pos.X != 180 || pos.Y != 240 {
		t.Fatalf("ContextMenu position = (%v, %v), want (180, 240)", pos.X, pos.Y)
	}

	// Clicking an item selects it and closes the menu
	dom.ByTestID("item-delete").Click()
	if selected != "delete" {
		t.Fatalf("selected = %q, want delete", selected)
	}
	if dom.ByTestID("ctx-popup").Exists() {
		t.Fatal("expected context menu to close after selecting item")
	}

	// Re-open with RightClickAt, then outside document mousedown dismisses it
	dom.ByTestID("canvas-item").RightClickAt(50, 75)
	if !dom.ByTestID("ctx-popup").Exists() {
		t.Fatal("expected context menu to reopen")
	}
	dom.DispatchDocumentEvent("mousedown", view.EventData{Button: h.MouseButtonPrimary})
	if dom.ByTestID("ctx-popup").Exists() {
		t.Fatal("expected outside primary mousedown to close context menu")
	}
}
