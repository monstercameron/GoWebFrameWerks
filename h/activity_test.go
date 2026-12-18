//go:build !js || !wasm

package h_test

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func TestActivityVisibleOutsideAndNil(t *testing.T) {
	if !h.ActivityVisible(nil).Peek() {
		t.Fatal("ActivityVisible(nil).Peek() = false, want true")
	}
	if !h.ActivityVisible(context.Background()).Get(rx.Untracked()) {
		t.Fatal("ActivityVisible(bg).Get() = false, want true")
	}
}

func TestActivityMountsOnceKeepsStateAndTogglesHiddenInert(t *testing.T) {
	visible := rx.New(true)
	draft := rx.New("init")

	var (
		renderCount   int
		cleanupCount  int
		visHistory    []bool
		capturedOwner *rx.Owner
	)

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		return h.Activity(visible.Get, func(childCtx context.Context) h.Node {
			renderCount++
			o, ok := rx.OwnerFromContext(childCtx)
			if !ok || o == nil {
				t.Fatal("expected child rx.Owner inside Activity")
			}
			capturedOwner = o
			o.OnCleanup(func() { cleanupCount++ })

			vis := h.ActivityVisible(childCtx)
			rx.WatchSync(childCtx, func(tr *rx.Track) {
				visHistory = append(visHistory, vis.Get(tr))
			})
			return h.Span(h.ID("draft"), h.BindText(draft.Get))
		}, h.ID("panel"), h.Role("tabpanel"))
	})

	if renderCount != 1 {
		t.Fatalf("initial renderCount = %d, want 1", renderCount)
	}
	if cleanupCount != 0 {
		t.Fatalf("initial cleanupCount = %d, want 0", cleanupCount)
	}
	html := dom.HTML()
	if !strings.Contains(html, `id="panel"`) || !strings.Contains(html, `role="tabpanel"`) {
		t.Fatalf("expected extra attrs on wrapper div, got: %s", html)
	}
	if strings.Contains(html, "hidden") || strings.Contains(html, "inert") {
		t.Fatalf("visible activity should not have hidden/inert, got: %s", html)
	}
	if strings.Contains(html, "style=") {
		t.Fatalf("Strict CSP violation: Activity emitted inline style attr: %s", html)
	}

	draft.Set("saved-draft")
	dom.Flush()

	// Hide activity: state & Owner stay alive, hidden + inert set, ActivityVisible -> false.
	visible.Set(false)
	dom.Flush()

	if renderCount != 1 {
		t.Fatalf("renderCount after hide = %d, want 1", renderCount)
	}
	if cleanupCount != 0 {
		t.Fatalf("cleanupCount after hide = %d, want 0", cleanupCount)
	}
	if capturedOwner.Disposed() {
		t.Fatal("child rx.Owner must remain alive while Activity is hidden")
	}
	html = dom.HTML()
	if !strings.Contains(html, "hidden") || !strings.Contains(html, "inert") {
		t.Fatalf("hidden activity must set hidden and inert attrs, got: %s", html)
	}
	if strings.Contains(html, "style=") {
		t.Fatalf("Strict CSP violation: hidden Activity emitted inline style attr: %s", html)
	}
	if !strings.Contains(html, "saved-draft") {
		t.Fatalf("hidden activity lost DOM/state: %s", html)
	}

	// Show activity again: exact same instance restored without remounting.
	visible.Set(true)
	dom.Flush()

	if renderCount != 1 {
		t.Fatalf("renderCount after re-show = %d, want 1", renderCount)
	}
	if cleanupCount != 0 {
		t.Fatalf("cleanupCount after re-show = %d, want 0", cleanupCount)
	}
	html = dom.HTML()
	if strings.Contains(html, "hidden") || strings.Contains(html, "inert") {
		t.Fatalf("re-shown activity should remove hidden/inert, got: %s", html)
	}
	if !strings.Contains(html, "saved-draft") {
		t.Fatalf("re-shown activity lost DOM/state: %s", html)
	}

	if len(visHistory) != 3 || !visHistory[0] || visHistory[1] || !visHistory[2] {
		t.Fatalf("visHistory = %v, want [true false true]", visHistory)
	}
}

func TestActivityNestedPreservesBothSubtrees(t *testing.T) {
	outer := rx.New(true)
	inner := rx.New(true)
	var (
		outerRenders  int
		innerRenders  int
		outerCleanups int
		innerCleanups int
		outerSeen     []bool
		innerSeen     []bool
	)

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		return h.Activity(outer.Get, func(outerCtx context.Context) h.Node {
			outerRenders++
			if o, ok := rx.OwnerFromContext(outerCtx); ok && o != nil {
				o.OnCleanup(func() { outerCleanups++ })
			}
			outerVis := h.ActivityVisible(outerCtx)
			rx.WatchSync(outerCtx, func(tr *rx.Track) {
				outerSeen = append(outerSeen, outerVis.Get(tr))
			})
			return h.Activity(inner.Get, func(innerCtx context.Context) h.Node {
				innerRenders++
				if o, ok := rx.OwnerFromContext(innerCtx); ok && o != nil {
					o.OnCleanup(func() { innerCleanups++ })
				}
				innerVis := h.ActivityVisible(innerCtx)
				rx.WatchSync(innerCtx, func(tr *rx.Track) {
					innerSeen = append(innerSeen, innerVis.Get(tr))
				})
				return h.T("nested")
			}, h.ID("inner"))
		}, h.ID("outer"))
	})

	outer.Set(false)
	dom.Flush()
	outer.Set(true)
	dom.Flush()
	inner.Set(false)
	dom.Flush()
	inner.Set(true)
	dom.Flush()

	if outerRenders != 1 || innerRenders != 1 || outerCleanups != 0 || innerCleanups != 0 {
		t.Fatalf("renders=%d/%d cleanups=%d/%d, want 1/1 and 0/0", outerRenders, innerRenders, outerCleanups, innerCleanups)
	}
	if len(outerSeen) != 3 || !outerSeen[0] || outerSeen[1] || !outerSeen[2] {
		t.Fatalf("outerSeen = %v, want [true false true]", outerSeen)
	}
	if len(innerSeen) != 3 || !innerSeen[0] || innerSeen[1] || !innerSeen[2] {
		t.Fatalf("innerSeen = %v, want [true false true]", innerSeen)
	}
}

func TestActivityLazyDefersFirstMountThenStaysAlive(t *testing.T) {
	visible := rx.New(false)
	draft := rx.New("lazy-init")

	var (
		renderCount  int
		cleanupCount int
		visHistory   []bool
	)

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		return h.ActivityLazy(visible.Get, func(childCtx context.Context) h.Node {
			renderCount++
			if o, ok := rx.OwnerFromContext(childCtx); ok && o != nil {
				o.OnCleanup(func() { cleanupCount++ })
			}
			vis := h.ActivityVisible(childCtx)
			rx.WatchSync(childCtx, func(tr *rx.Track) {
				visHistory = append(visHistory, vis.Get(tr))
			})
			return h.Span(h.BindText(draft.Get))
		}, h.ID("lazy-panel"))
	})

	// Before first true: never mounted, wrapper has hidden + inert.
	if renderCount != 0 {
		t.Fatalf("initial renderCount = %d, want 0", renderCount)
	}
	html := dom.HTML()
	if !strings.Contains(html, "hidden") || !strings.Contains(html, "inert") {
		t.Fatalf("initial hidden lazy activity missing hidden/inert: %s", html)
	}
	if strings.Contains(html, "lazy-init") {
		t.Fatalf("lazy activity mounted before visible became true: %s", html)
	}

	// First true: mounts once.
	visible.Set(true)
	dom.Flush()
	if renderCount != 1 {
		t.Fatalf("renderCount after first show = %d, want 1", renderCount)
	}
	html = dom.HTML()
	if strings.Contains(html, "hidden") || strings.Contains(html, "inert") {
		t.Fatalf("shown lazy activity should clear hidden/inert: %s", html)
	}
	if !strings.Contains(html, "lazy-init") {
		t.Fatalf("shown lazy activity missing content: %s", html)
	}

	draft.Set("edited")
	dom.Flush()

	// Subsequent hide: stays mounted & alive.
	visible.Set(false)
	dom.Flush()
	if renderCount != 1 || cleanupCount != 0 {
		t.Fatalf("after hide: renderCount=%d cleanupCount=%d, want 1/0", renderCount, cleanupCount)
	}
	html = dom.HTML()
	if !strings.Contains(html, "hidden") || !strings.Contains(html, "inert") || !strings.Contains(html, "edited") {
		t.Fatalf("hidden lazy activity should keep DOM and set hidden/inert: %s", html)
	}

	// Subsequent show: restores same instance without remounting.
	visible.Set(true)
	dom.Flush()
	if renderCount != 1 || cleanupCount != 0 {
		t.Fatalf("after re-show: renderCount=%d cleanupCount=%d, want 1/0", renderCount, cleanupCount)
	}
	html = dom.HTML()
	if strings.Contains(html, "hidden") || strings.Contains(html, "inert") || !strings.Contains(html, "edited") {
		t.Fatalf("re-shown lazy activity mismatch: %s", html)
	}

	if len(visHistory) != 3 || !visHistory[0] || visHistory[1] || !visHistory[2] {
		t.Fatalf("lazy visHistory = %v, want [true false true]", visHistory)
	}
}

func TestActivityNilHandlers(t *testing.T) {
	sig := rx.New(false)
	if _, ok := h.Activity(sig.Get, nil).(view.NoneNode); !ok {
		t.Fatalf("Activity(sig, nil) did not return NoneNode")
	}
	if _, ok := h.ActivityLazy(sig.Get, nil).(view.NoneNode); !ok {
		t.Fatalf("ActivityLazy(sig, nil) did not return NoneNode")
	}

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		return h.Activity(nil, func(childCtx context.Context) h.Node {
			if !h.ActivityVisible(childCtx).Peek() {
				t.Fatal("Activity(nil, ...) should default ActivityVisible to true")
			}
			return h.T("always-on")
		})
	})
	html := dom.HTML()
	if strings.Contains(html, "hidden") || strings.Contains(html, "inert") || !strings.Contains(html, "always-on") {
		t.Fatalf("Activity(nil, ...) HTML = %s", html)
	}
}

func TestDisabledWhileAndFormSubmit(t *testing.T) {
	if h.DisabledWhile(nil) != nil {
		t.Fatal("DisabledWhile(nil) must return nil")
	}

	pending := rx.New(false)
	var submits int

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		return h.Form(
			h.FormSubmit(pending.Get, func() { submits++ }),
			h.Button(h.ID("save"), h.DisabledWhile(pending.Get), h.T("Save")),
		)
	})

	html := dom.HTML()
	if strings.Contains(html, "disabled") || strings.Contains(html, `aria-busy="true"`) {
		t.Fatalf("idle form/button should not be disabled or busy: %s", html)
	}

	// Inspect submit handler directly to verify Prevent + duplicate suppression.
	formEl := h.Form(h.FormSubmit(pending.Get, func() { submits++ })).(*view.ElementNode)
	var submitHandler *view.EventHandler
	for _, it := range formEl.Items {
		if eh, ok := it.(view.EventHandler); ok && eh.Event == "submit" {
			cp := eh
			submitHandler = &cp
		}
	}
	if submitHandler == nil {
		t.Fatal("FormSubmit missing submit EventHandler")
	}
	if !submitHandler.Prevent {
		t.Fatal("FormSubmit must set Prevent=true")
	}

	submitHandler.Fn(view.EventData{Type: "submit"})
	if submits != 1 {
		t.Fatalf("submits while idle = %d, want 1", submits)
	}

	// Flip pending -> true: button disabled, aria-busy="true", duplicate submits ignored.
	pending.Set(true)
	dom.Flush()
	html = dom.HTML()
	if !strings.Contains(html, "disabled") {
		t.Fatalf("pending button missing disabled attr: %s", html)
	}
	if strings.Count(html, `aria-busy="true"`) != 2 {
		t.Fatalf("expected aria-busy=\"true\" on both form and button, got: %s", html)
	}

	submitHandler.Fn(view.EventData{Type: "submit"})
	submitHandler.Fn(view.EventData{Type: "submit"})
	if submits != 1 {
		t.Fatalf("submits while pending = %d, want 1 (duplicates suppressed)", submits)
	}

	// Flip pending -> false: re-enabled, aria-busy cleared, submit allowed again.
	pending.Set(false)
	dom.Flush()
	html = dom.HTML()
	if strings.Contains(html, "disabled") || strings.Contains(html, `aria-busy="true"`) {
		t.Fatalf("completed form/button should clear disabled and aria-busy: %s", html)
	}
	submitHandler.Fn(view.EventData{Type: "submit"})
	if submits != 2 {
		t.Fatalf("submits after pending cleared = %d, want 2", submits)
	}

	// Nil pending still wires preventDefault submit cleanly.
	var nilPendingSubmits int
	eh := h.FormSubmit(nil, func() { nilPendingSubmits++ }).(view.EventHandler)
	if !eh.Prevent {
		t.Fatal("FormSubmit(nil, fn) must set Prevent=true")
	}
	eh.Fn(view.EventData{Type: "submit"})
	if nilPendingSubmits != 1 {
		t.Fatalf("nilPendingSubmits = %d, want 1", nilPendingSubmits)
	}

	// Existing h.FormAction attribute builder remains untouched.
	attr := h.FormAction("/api/save").(view.Attr)
	if attr.Name != "formaction" || attr.Value != "/api/save" {
		t.Fatalf("FormAction(/api/save) = %#v, want formaction=/api/save", attr)
	}
}
