//go:build !js || !wasm

package a11y_test

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// eventHarness extracts static/dynamic attrs and event handlers from a single
// h.Node so tests can dispatch arbitrary DOM events (e.g. contextmenu with
// coordinates, Shift+F10, dragstart/dragover/drop) directly.
type eventHarness struct {
	attrs  map[string]string
	events map[string][]view.EventHandler
	ref    *h.ElRef
	handle *harnessHandle
}

type harnessHandle struct {
	focused      bool
	disconnected bool
}

func (hh *harnessHandle) Focus()                      { hh.focused = true }
func (hh *harnessHandle) Blur()                       { hh.focused = false }
func (*harnessHandle) ScrollIntoView(view.ScrollOpts) {}
func (*harnessHandle) ShowModal()                     {}
func (*harnessHandle) Close()                         {}
func (*harnessHandle) Select()                        {}
func (*harnessHandle) BoundingRect() view.Rect        { return view.Rect{Left: 24, Top: 40, Bottom: 64} }
func (hh *harnessHandle) IsConnected() bool           { return !hh.disconnected }
func (*harnessHandle) RawJS() (any, bool)             { return nil, false }

func mountHarness(t *testing.T, ctx context.Context, node h.Node) *eventHarness {
	t.Helper()
	el, ok := node.(*view.ElementNode)
	if !ok {
		t.Fatalf("expected *view.ElementNode, got %T", node)
	}
	eh := &eventHarness{
		attrs:  make(map[string]string),
		events: make(map[string][]view.EventHandler),
		handle: &harnessHandle{},
	}
	for _, item := range el.Items {
		if item == nil {
			continue
		}
		switch it := item.(type) {
		case view.Attr:
			if it.Set && !it.Bool {
				eh.attrs[it.Name] = it.Value
			}
		case view.DynamicAttr:
			name := it.Name
			eval := it.Eval
			rx.WatchSync(ctx, func(tr *rx.Track) {
				v := eval(tr)
				if v == "" {
					delete(eh.attrs, name)
				} else {
					eh.attrs[name] = v
				}
			})
		case view.EventHandler:
			eh.events[it.Event] = append(eh.events[it.Event], it)
		case view.RefBinding:
			if it.Bind != nil {
				it.Bind(eh.handle)
			}
		}
	}
	return eh
}

func (eh *eventHarness) fire(name string, data view.EventData) (prevented bool) {
	data.Type = name
	data.PreventFn = func() {
		prevented = true
		data.DefaultPrevented = true
	}
	data.StopFn = func() {}
	for _, hnd := range eh.events[name] {
		if hnd.Prevent {
			data.PreventFn()
		}
		if hnd.Fn != nil {
			hnd.Fn(data)
		}
	}
	return prevented
}

// --- A11Y-9: DialogOptions.InitialFocus ---

func TestDialogInitialFocus(t *testing.T) {
	t.Run("focuses InitialFocus element on open", func(t *testing.T) {
		cancelRef := &h.ElRef{}
		var dlg *a11y.Dialog

		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			dlg = a11y.NewDialog(ctx, a11y.DialogOptions{
				InitialFocus: cancelRef,
			})
			return h.Div(
				h.Button(dlg.Trigger(), h.ID("open-btn"), h.T("Open")),
				h.If(dlg.IsOpen, func(_ context.Context) h.Node {
					return h.Div(
						dlg.Dialog(),
						h.H2(dlg.Title(), h.T("Confirm Delete")),
						h.Button(h.ID("btn-delete"), h.T("Delete")),
						h.Button(h.ID("btn-cancel"), h.Ref(cancelRef), h.T("Cancel")),
					)
				}),
			)
		})

		dom.ByRole("button", "Open").Click()
		if !dlg.OpenSignal().Peek() {
			t.Fatal("expected dialog to open")
		}
		if got := dom.FocusedID(); got != "btn-cancel" {
			t.Fatalf("FocusedID after open = %q, want %q", got, "btn-cancel")
		}
	})

	t.Run("falls back to dialog container when InitialFocus is nil or unmounted", func(t *testing.T) {
		unmountedRef := &h.ElRef{}
		var dlgNil, dlgUnmounted *a11y.Dialog

		domNil := testkit.Mount(t, func(ctx context.Context) h.Node {
			dlgNil = a11y.NewDialog(ctx, a11y.DialogOptions{
				InitialOpen: true,
			})
			return h.Div(
				dlgNil.Dialog(),
				h.Button(h.ID("btn-ok"), h.T("OK")),
			)
		})
		if got := domNil.FocusedID(); got != dlgNil.ID() {
			t.Fatalf("nil InitialFocus FocusedID = %q, want dialog container %q", got, dlgNil.ID())
		}

		domUnmounted := testkit.Mount(t, func(ctx context.Context) h.Node {
			dlgUnmounted = a11y.NewDialog(ctx, a11y.DialogOptions{
				InitialOpen:  true,
				InitialFocus: unmountedRef,
			})
			return h.Div(
				dlgUnmounted.Dialog(),
				h.Button(h.ID("btn-other"), h.T("Other")),
			)
		})
		if got := domUnmounted.FocusedID(); got != dlgUnmounted.ID() {
			t.Fatalf("unmounted InitialFocus FocusedID = %q, want dialog container %q", got, dlgUnmounted.ID())
		}
	})

	t.Run("FocusTrapOpts.InitialFocus focuses mounted ref directly", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		containerRef := &h.ElRef{}
		targetRef := &h.ElRef{}
		ch := &harnessHandle{}
		th := &harnessHandle{}
		containerRef.Bind(ch)
		targetRef.Bind(th)

		release := a11y.FocusTrap(ctx, containerRef, a11y.FocusTrapOpts{
			RestoreFocus: true,
			InitialFocus: targetRef,
		})
		defer release()

		if !th.focused {
			t.Fatal("expected targetRef to receive focus")
		}
		if ch.focused {
			t.Fatal("did not expect containerRef to steal focus when InitialFocus is connected")
		}
	})
}

// --- A11Y-6: Accordion ---

func TestAccordionSingleMultipleDisabledAndKeyboard(t *testing.T) {
	t.Run("single-open collapsible default and custom IDPrefix", func(t *testing.T) {
		var acc *a11y.Accordion
		var changes [][]int

		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			acc = a11y.NewAccordion(ctx, 3, a11y.AccordionOptions{
				InitialOpen: []int{0, 2}, // single mode keeps only first valid (0)
				IDPrefix:    "faq",
				OnChange: func(open []int) {
					changes = append(changes, open)
				},
			})
			return h.Div(
				h.Button(acc.Trigger(0), h.T("Section 1")),
				h.Div(acc.Panel(0), h.TestID("panel-0"), h.T("Body 1")),
				h.Button(acc.Trigger(1), h.T("Section 2")),
				h.Div(acc.Panel(1), h.TestID("panel-1"), h.T("Body 2")),
				h.Button(acc.Trigger(2), h.T("Section 3")),
				h.Div(acc.Panel(2), h.TestID("panel-2"), h.T("Body 3")),
			)
		})

		if acc.TriggerID(0) != "faq-1-trigger-0" || acc.PanelID(0) != "faq-1-panel-0" {
			t.Fatalf("unexpected IDs: trigger=%q panel=%q", acc.TriggerID(0), acc.PanelID(0))
		}
		if !acc.IsExpanded(rx.Untracked(), 0) || acc.IsExpanded(rx.Untracked(), 1) || acc.IsExpanded(rx.Untracked(), 2) {
			t.Fatal("single-open accordion should only open index 0 from InitialOpen")
		}

		t0 := dom.ByRole("button", "Section 1")
		t1 := dom.ByRole("button", "Section 2")
		p0 := dom.ByTestID("panel-0")
		p1 := dom.ByTestID("panel-1")

		if v, _ := t0.Attr("aria-expanded"); v != "true" {
			t.Fatalf("t0 aria-expanded = %q, want true", v)
		}
		if v, _ := t0.Attr("aria-controls"); v != acc.PanelID(0) {
			t.Fatalf("t0 aria-controls = %q, want %q", v, acc.PanelID(0))
		}
		if v, _ := p0.Attr("role"); v != "region" {
			t.Fatalf("p0 role = %q, want region", v)
		}
		if v, _ := p0.Attr("aria-labelledby"); v != acc.TriggerID(0) {
			t.Fatalf("p0 aria-labelledby = %q, want %q", v, acc.TriggerID(0))
		}
		if _, hidden := p0.Attr("hidden"); hidden {
			t.Fatal("expected open panel 0 not to have hidden attribute")
		}
		if _, hidden := p1.Attr("hidden"); !hidden {
			t.Fatal("expected closed panel 1 to have hidden attribute")
		}

		// Click section 2 -> closes section 1, opens section 2.
		t1.Click()
		if acc.IsExpanded(rx.Untracked(), 0) || !acc.IsExpanded(rx.Untracked(), 1) {
			t.Fatal("expected section 0 closed and section 1 open after clicking t1")
		}
		if _, hidden := p0.Attr("hidden"); !hidden {
			t.Fatal("expected panel 0 hidden after switching to panel 1")
		}
		if _, hidden := p1.Attr("hidden"); hidden {
			t.Fatal("expected panel 1 visible after switching")
		}

		// Click section 2 again -> collapses it (Collapsible defaults to true).
		t1.Click()
		if acc.IsExpanded(rx.Untracked(), 1) {
			t.Fatal("expected section 1 collapsed when Collapsible defaults to true")
		}
		if len(changes) != 2 || !slices.Equal(changes[0], []int{1}) || len(changes[1]) != 0 {
			t.Fatalf("unexpected OnChange sequence: %v", changes)
		}
	})

	t.Run("non-collapsible prevents closing last open section", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		acc := a11y.NewAccordion(ctx, 2, a11y.AccordionOptions{
			Collapsible: ptrBool(false),
			InitialOpen: []int{0},
		})
		acc.Collapse(0)
		if !acc.IsExpanded(rx.Untracked(), 0) {
			t.Fatal("expected section 0 to stay open when Collapsible=false")
		}
		acc.Toggle(0)
		if !acc.IsExpanded(rx.Untracked(), 0) {
			t.Fatal("expected Toggle(0) not to close last open section when Collapsible=false")
		}
		acc.Expand(1)
		if acc.IsExpanded(rx.Untracked(), 0) || !acc.IsExpanded(rx.Untracked(), 1) {
			t.Fatal("expected switching from 0 to 1 to work when Collapsible=false")
		}
	})

	t.Run("multiple-open allows simultaneous panels", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		acc := a11y.NewAccordion(ctx, 3, a11y.AccordionOptions{
			Multiple:    true,
			InitialOpen: []int{0, 2},
		})
		if !acc.IsExpanded(rx.Untracked(), 0) || acc.IsExpanded(rx.Untracked(), 1) || !acc.IsExpanded(rx.Untracked(), 2) {
			t.Fatal("expected sections 0 and 2 open in Multiple mode")
		}
		acc.Expand(1)
		if !acc.IsExpanded(rx.Untracked(), 0) || !acc.IsExpanded(rx.Untracked(), 1) || !acc.IsExpanded(rx.Untracked(), 2) {
			t.Fatal("expected all 3 sections open in Multiple mode")
		}
		acc.Collapse(0)
		if acc.IsExpanded(rx.Untracked(), 0) || !acc.IsExpanded(rx.Untracked(), 1) || !acc.IsExpanded(rx.Untracked(), 2) {
			t.Fatal("expected only 1 and 2 open after Close(0)")
		}
	})

	t.Run("keyboard navigation skips reactively disabled triggers", func(t *testing.T) {
		dynDisabled := rx.New(true)
		var acc *a11y.Accordion

		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			acc = a11y.NewAccordion(ctx, 4, a11y.AccordionOptions{
				DisabledFn: func(idx int, tr *rx.Track) bool {
					if idx == 1 {
						return true
					}
					if idx == 2 {
						return dynDisabled.Get(tr)
					}
					return false
				},
			})
			return h.Div(
				h.Button(acc.Trigger(0), h.T("H0")),
				h.Div(acc.Panel(0), h.T("P0")),
				h.Button(acc.Trigger(1), h.T("H1")),
				h.Div(acc.Panel(1), h.T("P1")),
				h.Button(acc.Trigger(2), h.T("H2")),
				h.Div(acc.Panel(2), h.T("P2")),
				h.Button(acc.Trigger(3), h.T("H3")),
				h.Div(acc.Panel(3), h.T("P3")),
			)
		})

		b0 := dom.ByRole("button", "H0")
		b1 := dom.ByRole("button", "H1")
		b2 := dom.ByRole("button", "H2")
		b3 := dom.ByRole("button", "H3")

		if v, _ := b1.Attr("aria-disabled"); v != "true" {
			t.Fatalf("b1 aria-disabled = %q, want true", v)
		}
		if v, _ := b2.Attr("aria-disabled"); v != "true" {
			t.Fatalf("b2 aria-disabled = %q, want true", v)
		}

		// Disabled trigger ignores click.
		b1.Click()
		if acc.IsExpanded(rx.Untracked(), 1) {
			t.Fatal("disabled trigger should ignore click")
		}

		// ArrowDown from 0 skips disabled 1 and 2 -> focuses 3.
		b0.KeyDown("ArrowDown")
		if dom.FocusedID() != acc.TriggerID(3) {
			t.Fatalf("ArrowDown skip disabled: focused=%q, want %q", dom.FocusedID(), acc.TriggerID(3))
		}
		// ArrowDown wraps from 3 -> 0.
		b3.KeyDown("ArrowDown")
		if dom.FocusedID() != acc.TriggerID(0) {
			t.Fatalf("ArrowDown wrap: focused=%q, want %q", dom.FocusedID(), acc.TriggerID(0))
		}
		// ArrowUp wraps from 0 -> 3.
		b0.KeyDown("ArrowUp")
		if dom.FocusedID() != acc.TriggerID(3) {
			t.Fatalf("ArrowUp wrap: focused=%q, want %q", dom.FocusedID(), acc.TriggerID(3))
		}
		// Home -> 0, End -> 3.
		b3.KeyDown("Home")
		if dom.FocusedID() != acc.TriggerID(0) {
			t.Fatalf("Home: focused=%q, want %q", dom.FocusedID(), acc.TriggerID(0))
		}
		b0.KeyDown("End")
		if dom.FocusedID() != acc.TriggerID(3) {
			t.Fatalf("End: focused=%q, want %q", dom.FocusedID(), acc.TriggerID(3))
		}

		// Re-enable trigger 2 reactively -> aria-disabled updates and ArrowUp visits 2!
		dynDisabled.Set(false)
		dom.Flush()
		if v, _ := b2.Attr("aria-disabled"); v != "false" {
			t.Fatalf("b2 aria-disabled after enable = %q, want false", v)
		}
		b3.KeyDown("ArrowUp")
		if dom.FocusedID() != acc.TriggerID(2) {
			t.Fatalf("ArrowUp to newly enabled 2: focused=%q, want %q", dom.FocusedID(), acc.TriggerID(2))
		}
		// Enter toggles section 2 open.
		b2.KeyDown("Enter")
		if !acc.IsExpanded(rx.Untracked(), 2) {
			t.Fatal("expected Enter on enabled trigger 2 to open section 2")
		}

		// Out-of-range guards.
		if acc.Trigger(-1) != nil || acc.Panel(99) != nil || acc.IsExpanded(rx.Untracked(), -1) {
			t.Fatal("out-of-range Accordion helpers should return nil/false")
		}
	})
}

// --- A11Y-6: ToastManager ---

func TestToastManagerLifecycleCapAnnouncementsAndAttrs(t *testing.T) {
	t.Run("push, dismiss, clear, max cap, assertive vs polite announcements, and ARIA attrs", func(t *testing.T) {
		var tm *a11y.ToastManager
		var mountCtx context.Context

		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			mountCtx = ctx
			tm = a11y.NewToastManager(ctx,
				a11y.WithMaxToasts(2),
				a11y.WithDefaultDuration(-1), // disable auto-dismiss for deterministic cap test
			)
			return h.Div(
				tm.Region(),
				h.ForSlice(
					tm.Items,
					func(it a11y.ToastItem) string { return it.ID },
					func(a, b a11y.ToastItem) bool { return a == b },
					func(_ context.Context, item rx.Read[a11y.ToastItem], _ rx.Read[int]) h.Node {
						it := item.Peek()
						return h.Div(
							tm.Toast(it),
							h.TestID("toast-"+it.ID),
							h.T(it.Message),
						)
					},
				),
			)
		})

		region := dom.ByRole("region", "Notifications")
		if !region.Exists() {
			t.Fatal("expected region with role=region and aria-label=Notifications")
		}
		if v, _ := region.Attr("aria-live"); v != "polite" {
			t.Fatalf("region aria-live = %q, want polite", v)
		}

		id1 := tm.Push(a11y.ToastItem{Title: "Saved", Message: "Draft stored", Level: a11y.ToastSuccess})
		id2 := tm.Push(a11y.ToastItem{Message: "Network failure", Level: a11y.ToastError})
		dom.Flush()

		items := tm.Items(rx.Untracked())
		if len(items) != 2 || items[0].ID != id1 || items[1].ID != id2 {
			t.Fatalf("unexpected items: %+v", items)
		}

		el1 := dom.ByTestID("toast-" + id1)
		el2 := dom.ByTestID("toast-" + id2)
		if v, _ := el1.Attr("role"); v != "status" {
			t.Fatalf("success toast role = %q, want status", v)
		}
		if v, _ := el2.Attr("role"); v != "alert" {
			t.Fatalf("error toast role = %q, want alert", v)
		}
		if v, _ := el2.Attr("aria-live"); v != "assertive" {
			t.Fatalf("error toast aria-live = %q, want assertive", v)
		}

		// Verify live-region announcements: polite for success, assertive for error!
		anns := a11y.Announcements(mountCtx)
		if len(anns) != 2 {
			t.Fatalf("expected 2 announcements, got %+v", anns)
		}
		if anns[0].Message != "Saved: Draft stored" || anns[0].Politeness != a11y.Polite {
			t.Fatalf("anns[0] = %+v, want Polite 'Saved: Draft stored'", anns[0])
		}
		if anns[1].Message != "Network failure" || anns[1].Politeness != a11y.Assertive {
			t.Fatalf("anns[1] = %+v, want Assertive 'Network failure'", anns[1])
		}

		// Pushing a 3rd toast exceeds WithMaxToasts(2), evicting id1.
		id3 := tm.Push(a11y.ToastItem{Message: "Heads up", Level: a11y.ToastWarning})
		dom.Flush()
		items = tm.Items(rx.Untracked())
		if len(items) != 2 || items[0].ID != id2 || items[1].ID != id3 {
			t.Fatalf("after max cap eviction: got %+v, want [%s %s]", items, id2, id3)
		}

		// Dismiss id2 removes only id2.
		tm.Dismiss(id2)
		dom.Flush()
		items = tm.Items(rx.Untracked())
		if len(items) != 1 || items[0].ID != id3 {
			t.Fatalf("after Dismiss(%s): got %+v", id2, items)
		}

		// Clear removes all remaining toasts.
		tm.Clear()
		dom.Flush()
		if got := tm.Items(rx.Untracked()); len(got) != 0 {
			t.Fatalf("after Clear: got %+v, want empty", got)
		}
	})

	t.Run("auto-dismiss via owner-scoped rx.After and owner disposal cleanup", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			defer root.Dispose()

			tm := a11y.NewToastManager(ctx, a11y.WithDefaultDuration(25*time.Millisecond))
			tm.Push(a11y.ToastItem{Message: "Ephemeral", Level: a11y.ToastInfo})
			tm.Push(a11y.ToastItem{Message: "Sticky", Level: a11y.ToastWarning, Duration: -1})

			if got := len(tm.Items(rx.Untracked())); got != 2 {
				t.Fatalf("initial toast count = %d, want 2", got)
			}

			// The bubble's fake clock fires the ephemeral toast's timer within this window.
			time.Sleep(500 * time.Millisecond)
			items := tm.Items(rx.Untracked())
			if len(items) != 1 || items[0].Message != "Sticky" {
				t.Fatalf("after auto-dismiss: got %+v, want only Sticky", items)
			}

			// Push a toast on a child owner and dispose before timer fires -> timer cancelled cleanly.
			child := root.NewChild()
			childCtx := rx.WithOwner(ctx, child)
			tmChild := a11y.NewToastManager(childCtx, a11y.WithDefaultDuration(30*time.Millisecond))
			tmChild.Push(a11y.ToastItem{Message: "Cancelled on dispose"})
			child.Dispose()
			time.Sleep(50 * time.Millisecond)
			if got := len(tmChild.Items(rx.Untracked())); got != 1 {
				t.Fatalf("disposed manager should not fire auto-dismiss; got len=%d", got)
			}
		})
	})
}

func TestToastManagerRegionLabelOption(t *testing.T) {
	const want = "Notificaciones"
	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		tm := a11y.NewToastManager(ctx, a11y.WithRegionLabel(want))
		return h.Div(tm.Region())
	})

	if got := dom.ByRole("region", want).Exists(); !got {
		t.Fatalf("localized toast region exists = %v, want true", got)
	}
}

// --- UI-1: ContextMenu ---

func TestContextMenuCoordsShiftF10EscapeAndFocusRestore(t *testing.T) {
	t.Run("contextmenu coords, Shift+F10, modified-key guard, and outside click", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		cm := a11y.NewContextMenu(ctx, a11y.ContextMenuOptions{
			Items: []a11y.MenuItem{
				{ID: "cm-copy", Label: "Copy"},
				{ID: "cm-paste", Label: "Paste"},
			},
		})

		trig := mountHarness(t, ctx, h.Div(cm.Trigger()))
		if cm.IsOpen(rx.Untracked()) {
			t.Fatal("expected context menu initially closed")
		}

		// Right-click contextmenu event intercepts default, records coordinates, and opens.
		prevented := trig.fire("contextmenu", view.EventData{ClientX: 145.5, ClientY: 280.25})
		if !prevented {
			t.Fatal("expected contextmenu event to call PreventDefault")
		}
		if !cm.IsOpen(rx.Untracked()) {
			t.Fatal("expected context menu open after contextmenu event")
		}
		pos := cm.Position(rx.Untracked())
		if pos != (a11y.Point{X: 145.5, Y: 280.25}) {
			t.Fatalf("Position = %+v, want {X:145.5 Y:280.25}", pos)
		}

		// Close restores focus to trigger.
		trig.handle.focused = false
		cm.Close()
		if cm.IsOpen(rx.Untracked()) {
			t.Fatal("expected context menu closed after Close()")
		}
		if !trig.handle.focused {
			t.Fatal("expected Close() to restore focus to trigger")
		}

		// Plain F10 and Ctrl+Shift+F10 must NOT open the context menu.
		if trig.fire("keydown", view.EventData{Key: "F10"}) {
			t.Fatal("plain F10 without Shift should not be handled")
		}
		if trig.fire("keydown", view.EventData{Key: "F10", ShiftKey: true, CtrlKey: true}) {
			t.Fatal("Ctrl+Shift+F10 should be ignored by modifier guard")
		}
		if cm.IsOpen(rx.Untracked()) {
			t.Fatal("context menu should still be closed")
		}

		// Shift+F10 opens the context menu at trigger bounding rect (Left, Bottom).
		if !trig.fire("keydown", view.EventData{Key: "F10", ShiftKey: true}) {
			t.Fatal("expected Shift+F10 to call PreventDefault")
		}
		if !cm.IsOpen(rx.Untracked()) {
			t.Fatal("expected context menu open after Shift+F10")
		}
		if got := cm.Position(rx.Untracked()); got != (a11y.Point{X: 24, Y: 64}) {
			t.Fatalf("Shift+F10 Position = %+v, want {X:24 Y:64}", got)
		}
	})

	t.Run("testkit ContextMenu key, item navigation, Escape focus restore, and Dialog nesting", func(t *testing.T) {
		var (
			dlg      *a11y.Dialog
			cm       *a11y.ContextMenu
			selected string
		)

		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			dlg = a11y.NewDialog(ctx, a11y.DialogOptions{InitialOpen: true})
			cm = a11y.NewContextMenu(ctx, a11y.ContextMenuOptions{
				Items: []a11y.MenuItem{
					{ID: "ctx-rename", Label: "Rename"},
					{ID: "ctx-delete", Label: "Delete"},
				},
				OnSelect: func(_ int, item a11y.MenuItem) {
					selected = item.Label
				},
			})
			return h.Div(
				dlg.Dialog(),
				h.Div(cm.Trigger(), h.TestID("canvas"), h.T("Canvas")),
				h.If(cm.IsOpen, func(_ context.Context) h.Node {
					return h.Div(
						cm.List(),
						h.Button(cm.Item(0), h.T("Rename")),
						h.Button(cm.Item(1), h.T("Delete")),
					)
				}),
			)
		})

		canvas := dom.ByTestID("canvas")
		canvas.KeyDown("ContextMenu")
		if !cm.IsOpen(rx.Untracked()) {
			t.Fatal("expected ContextMenu key to open context menu")
		}
		if got := dom.FocusedID(); got != "ctx-rename" {
			t.Fatalf("initial menu focus = %q, want ctx-rename", got)
		}

		// ArrowDown moves focus to Delete.
		item0 := dom.ByRole("menuitem", "Rename")
		item0.KeyDown("ArrowDown")
		if got := dom.FocusedID(); got != "ctx-delete" {
			t.Fatalf("ArrowDown menu focus = %q, want ctx-delete", got)
		}

		// Escape closes ONLY the context menu, restores focus to trigger, and keeps enclosing Dialog open!
		item1 := dom.ByRole("menuitem", "Delete")
		item1.KeyDown("Escape")
		if cm.IsOpen(rx.Untracked()) {
			t.Fatal("expected context menu closed on Escape")
		}
		if !dlg.OpenSignal().Peek() {
			t.Fatal("enclosing dialog must remain open when ContextMenu handled Escape")
		}
		if got := dom.FocusedID(); got != cm.TriggerID() {
			t.Fatalf("Escape focus restore = %q, want %q", got, cm.TriggerID())
		}

		// Reopen, select item 0 via Enter -> invokes callback, closes, restores focus.
		cm.ShowAt(50, 75)
		dom.Flush()
		dom.ByRole("menuitem", "Rename").KeyDown("Enter")
		if selected != "Rename" || cm.IsOpen(rx.Untracked()) {
			t.Fatalf("after Enter: selected=%q open=%v", selected, cm.IsOpen(rx.Untracked()))
		}
		if got := dom.FocusedID(); got != cm.TriggerID() {
			t.Fatalf("after Select focus = %q, want %q", got, cm.TriggerID())
		}

		// Outside document mousedown closes open context menu.
		cm.ShowAt(10, 20)
		dom.Flush()
		dom.DispatchDocumentEvent("mousedown", view.EventData{Button: 0})
		if cm.IsOpen(rx.Untracked()) {
			t.Fatal("expected outside primary mousedown to close context menu")
		}
	})
}

// --- UI-1: SortableList ---

func TestSortableListKeyboardReorderCancelRovingAndDragDrop(t *testing.T) {
	t.Run("roving focus, grab -> move -> drop, live announcements, and Escape cancel", func(t *testing.T) {
		itemsSig := rx.NewEqual([]string{"Alpha", "Beta", "Gamma"}, slices.Equal[[]string])
		moveItem := func(from, to int) {
			cur := append([]string(nil), itemsSig.Peek()...)
			if from < 0 || from >= len(cur) || to < 0 || to >= len(cur) || from == to {
				return
			}
			val := cur[from]
			cur = append(cur[:from], cur[from+1:]...)
			cur = append(cur[:to], append([]string{val}, cur[to:]...)...)
			itemsSig.Set(cur)
		}

		var (
			sl       *a11y.SortableList
			mountCtx context.Context
		)

		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			mountCtx = ctx
			sl = a11y.NewSortableList(
				ctx,
				func(tr *rx.Track) int { return len(itemsSig.Get(tr)) },
				moveItem,
				a11y.SortableListOptions{Label: "Tasks"},
			)
			return h.Ul(
				sl.List(),
				h.Li(sl.Row(0), h.TestID("row-0"), h.Text(func(tr *rx.Track) string { return itemsSig.Get(tr)[0] })),
				h.Li(sl.Row(1), h.TestID("row-1"), h.Text(func(tr *rx.Track) string { return itemsSig.Get(tr)[1] })),
				h.Li(sl.Row(2), h.TestID("row-2"), h.Text(func(tr *rx.Track) string { return itemsSig.Get(tr)[2] })),
			)
		})

		list := dom.ByRole("list", "Tasks")
		if !list.Exists() {
			t.Fatal("expected list with role=list and aria-label=Tasks")
		}
		if v, _ := list.Attr("aria-roledescription"); v != "sortable" {
			t.Fatalf("list aria-roledescription = %q, want sortable", v)
		}

		r0 := dom.ByTestID("row-0")
		r1 := dom.ByTestID("row-1")
		r2 := dom.ByTestID("row-2")

		// Verify initial ARIA & roving tabindex.
		if v, _ := r0.Attr("draggable"); v != "true" {
			t.Fatalf("r0 draggable = %q, want true", v)
		}
		if v, _ := r0.Attr("aria-roledescription"); v != "sortable" {
			t.Fatalf("r0 aria-roledescription = %q, want sortable", v)
		}
		if v, _ := r0.Attr("tabindex"); v != "0" {
			t.Fatalf("r0 initial tabindex = %q, want 0", v)
		}
		if v, _ := r1.Attr("tabindex"); v != "-1" {
			t.Fatalf("r1 initial tabindex = %q, want -1", v)
		}
		if v, _ := r0.Attr("aria-grabbed"); v != "false" {
			t.Fatalf("r0 initial aria-grabbed = %q, want false", v)
		}

		// When NOT grabbed: ArrowDown/End/Home/ArrowUp move roving tabindex focus.
		r0.KeyDown("ArrowDown")
		if sl.FocusedIndex(rx.Untracked()) != 1 || dom.FocusedID() != sl.RowID(1) {
			t.Fatalf("ArrowDown roving focus: idx=%d id=%q", sl.FocusedIndex(rx.Untracked()), dom.FocusedID())
		}
		if v, _ := r1.Attr("tabindex"); v != "0" {
			t.Fatalf("r1 tabindex = %q, want 0", v)
		}
		r1.KeyDown("End")
		if sl.FocusedIndex(rx.Untracked()) != 2 || dom.FocusedID() != sl.RowID(2) {
			t.Fatalf("End roving focus: idx=%d id=%q", sl.FocusedIndex(rx.Untracked()), dom.FocusedID())
		}
		r2.KeyDown("Home")
		if sl.FocusedIndex(rx.Untracked()) != 0 || dom.FocusedID() != sl.RowID(0) {
			t.Fatalf("Home roving focus: idx=%d id=%q", sl.FocusedIndex(rx.Untracked()), dom.FocusedID())
		}
		// Escape when not grabbed returns false (does not swallow enclosing widget Escape).
		if sl.HandleKeyDown(0, "Escape") {
			t.Fatal("Escape when not grabbed must return false")
		}

		// Grab row 0 with Space -> MoveDown -> MoveDown -> MoveUp -> Drop with Enter.
		r0.KeyDown(" ")
		if sl.GrabbedIndex(rx.Untracked()) != 0 {
			t.Fatalf("GrabbedIndex after Space = %d, want 0", sl.GrabbedIndex(rx.Untracked()))
		}
		if v, _ := r0.Attr("aria-grabbed"); v != "true" {
			t.Fatalf("r0 aria-grabbed = %q, want true", v)
		}
		if v, _ := r0.Attr("data-grabbed"); v != "true" {
			t.Fatalf("r0 data-grabbed = %q, want true", v)
		}

		r0.KeyDown("ArrowDown")
		if !slices.Equal(itemsSig.Peek(), []string{"Beta", "Alpha", "Gamma"}) {
			t.Fatalf("after MoveDown #1: items = %v", itemsSig.Peek())
		}
		if sl.GrabbedIndex(rx.Untracked()) != 1 || dom.FocusedID() != sl.RowID(1) {
			t.Fatalf("after MoveDown #1: grabbed=%d focusedID=%q", sl.GrabbedIndex(rx.Untracked()), dom.FocusedID())
		}

		r1.KeyDown("ArrowDown")
		if !slices.Equal(itemsSig.Peek(), []string{"Beta", "Gamma", "Alpha"}) {
			t.Fatalf("after MoveDown #2: items = %v", itemsSig.Peek())
		}
		if sl.GrabbedIndex(rx.Untracked()) != 2 || dom.FocusedID() != sl.RowID(2) {
			t.Fatalf("after MoveDown #2: grabbed=%d focusedID=%q", sl.GrabbedIndex(rx.Untracked()), dom.FocusedID())
		}

		r2.KeyDown("ArrowUp")
		if !slices.Equal(itemsSig.Peek(), []string{"Beta", "Alpha", "Gamma"}) {
			t.Fatalf("after MoveUp: items = %v", itemsSig.Peek())
		}

		r1.KeyDown("Enter")
		if sl.GrabbedIndex(rx.Untracked()) != -1 {
			t.Fatalf("GrabbedIndex after Enter drop = %d, want -1", sl.GrabbedIndex(rx.Untracked()))
		}
		if v, _ := r1.Attr("aria-grabbed"); v != "false" {
			t.Fatalf("r1 aria-grabbed after drop = %q, want false", v)
		}

		// Verify live-region movement announcements.
		anns := a11y.Announcements(mountCtx)
		var msgs []string
		for _, a := range anns {
			msgs = append(msgs, a.Message)
		}
		if !slices.Contains(msgs, "Moved item 2 of 3") || !slices.Contains(msgs, "Moved item 3 of 3") {
			t.Fatalf("expected 'Moved item X of Y' announcements, got %v", msgs)
		}

		// Escape cancels an active drag and restores the original index!
		// Current order: ["Beta", "Alpha", "Gamma"]. Grab index 0 ("Beta"), move to 2, then Escape.
		r0.KeyDown(" ")
		r0.KeyDown("ArrowDown")
		r1.KeyDown("ArrowDown")
		if !slices.Equal(itemsSig.Peek(), []string{"Alpha", "Gamma", "Beta"}) {
			t.Fatalf("before Escape cancel: items = %v", itemsSig.Peek())
		}
		r2.KeyDown("Escape")
		if sl.GrabbedIndex(rx.Untracked()) != -1 {
			t.Fatalf("GrabbedIndex after Escape = %d, want -1", sl.GrabbedIndex(rx.Untracked()))
		}
		if !slices.Equal(itemsSig.Peek(), []string{"Beta", "Alpha", "Gamma"}) {
			t.Fatalf("after Escape cancel: items = %v, want [Beta Alpha Gamma]", itemsSig.Peek())
		}
		if sl.FocusedIndex(rx.Untracked()) != 0 || dom.FocusedID() != sl.RowID(0) {
			t.Fatalf("after Escape cancel: focusedIdx=%d focusedID=%q, want 0/%q", sl.FocusedIndex(rx.Untracked()), dom.FocusedID(), sl.RowID(0))
		}
	})

	t.Run("HTML5 dragstart, dragover, and drop delegate to onMove", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		var moves [][2]int
		sl := a11y.NewSortableList(
			ctx,
			func(_ *rx.Track) int { return 3 },
			func(from, to int) {
				moves = append(moves, [2]int{from, to})
			},
		)

		row0 := mountHarness(t, ctx, h.Li(sl.Row(0)))
		row2 := mountHarness(t, ctx, h.Li(sl.Row(2)))

		row2.fire("dragstart", view.EventData{})
		if !row0.fire("dragover", view.EventData{}) {
			t.Fatal("expected dragover while dragging to call PreventDefault")
		}
		if !row0.fire("drop", view.EventData{}) {
			t.Fatal("expected drop to call PreventDefault")
		}
		row2.fire("dragend", view.EventData{})

		if len(moves) != 1 || moves[0] != [2]int{2, 0} {
			t.Fatalf("expected onMove(2, 0) from HTML5 drag/drop, got %v", moves)
		}
	})
}
