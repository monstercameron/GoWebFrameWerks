package router_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/observers"
)

func newGuardTestRouter(t *testing.T, initial string) (context.Context, *rx.Owner, *router.Context, *observers.LifecycleHooks) {
	t.Helper()
	mux := router.New()
	mux.Handle("/edit", func(context.Context, *router.Context) h.Node { return h.T("edit") })
	mux.Handle("/other", func(context.Context, *router.Context) h.Node { return h.T("other") })
	mux.Handle("/next", func(context.Context, *router.Context) h.Node { return h.T("next") })

	hooks := observers.NewLifecycleHooks()
	baseCtx := observers.WithLifecycleHooks(context.Background(), hooks)
	rootCtx, owner := rx.NewRootContext(baseCtx)
	t.Cleanup(owner.Dispose)

	rc := router.NewContext(mux, router.Location{Path: initial})
	ctx := router.WithContext(rootCtx, rc)
	return ctx, owner, rc, hooks
}

func TestGuardDirtyBlocksWhenDirtyAndAllowsWhenClean(t *testing.T) {
	ctx, _, rc, hooks := newGuardTestRouter(t, "/edit")
	dirty := rx.New(false)

	unreg := router.GuardDirty(ctx, dirty.Get)
	defer unreg()

	// Clean: beforeunload does not prompt and navigation succeeds.
	if hooks.TriggerBeforeUnload() {
		t.Fatal("expected beforeunload=false when clean")
	}

	dirty.Set(true)
	if !hooks.TriggerBeforeUnload() {
		t.Fatal("expected beforeunload=true when dirty with default options")
	}

	// Default native confirm blocks leaving while dirty.
	rc.Navigate("/other")
	if got := rc.Path(rx.Untracked()); got != "/edit" {
		t.Fatalf("dirty navigation should be blocked, got path %q", got)
	}

	// Clearing dirty state lets navigation and unload proceed.
	dirty.Set(false)
	if hooks.TriggerBeforeUnload() {
		t.Fatal("expected beforeunload=false after clearing dirty")
	}
	rc.Navigate("/other")
	if got := rc.Path(rx.Untracked()); got != "/other" {
		t.Fatalf("clean navigation should commit to /other, got %q", got)
	}
}

func TestGuardDirtyCustomConfirmMessageAndUnregister(t *testing.T) {
	ctx, _, rc, hooks := newGuardTestRouter(t, "/edit")
	dirty := rx.New(true)

	var seenMsg string
	allow := false
	unreg := router.GuardDirty(ctx, dirty.Get, router.DirtyLeaveOptions{
		Message:             "Discard draft?",
		IncludeBeforeUnload: true,
		Confirm: func(msg string) bool {
			seenMsg = msg
			return allow
		},
	})

	rc.Navigate("/other")
	if seenMsg != "Discard draft?" {
		t.Fatalf("confirm msg=%q, want %q", seenMsg, "Discard draft?")
	}
	if got := rc.Path(rx.Untracked()); got != "/edit" {
		t.Fatalf("Confirm=false should block navigation, got %q", got)
	}
	if !hooks.TriggerBeforeUnload() {
		t.Fatal("expected beforeunload=true when IncludeBeforeUnload=true")
	}

	// Explicit unregister immediately disables both leave guard and beforeunload.
	unreg()
	unreg() // idempotent
	if hooks.TriggerBeforeUnload() {
		t.Fatal("expected beforeunload=false after unregister")
	}
	rc.Navigate("/other")
	if got := rc.Path(rx.Untracked()); got != "/other" {
		t.Fatalf("navigation after unregister should commit to /other, got %q", got)
	}

	// IncludeBeforeUnload: false skips beforeunload while keeping leave guard.
	allow = true
	unreg2 := router.GuardDirty(ctx, dirty.Get, router.DirtyLeaveOptions{
		IncludeBeforeUnload: false,
		Confirm: func(msg string) bool {
			seenMsg = msg
			return allow
		},
	})
	defer unreg2()

	if hooks.TriggerBeforeUnload() {
		t.Fatal("expected beforeunload=false when IncludeBeforeUnload=false")
	}
	rc.Navigate("/next")
	if seenMsg != router.DefaultDirtyLeaveMessage {
		t.Fatalf("default confirm msg=%q, want %q", seenMsg, router.DefaultDirtyLeaveMessage)
	}
	if got := rc.Path(rx.Untracked()); got != "/next" {
		t.Fatalf("Confirm=true should allow navigation to /next, got %q", got)
	}
}

func TestGuardDirtyAutoCleanupOnOwnerDisposeAndCancel(t *testing.T) {
	ctx, _, rc, hooks := newGuardTestRouter(t, "/edit")
	dirty := rx.New(true)

	// Nil getter returns safe no-op.
	router.GuardDirty(ctx, nil)()

	// Owner disposal cleans up leave guard and beforeunload.
	childCtx, childOwner := rx.NewRootContext(ctx)
	childCtx = router.WithContext(childCtx, rc)
	router.GuardDirty(childCtx, dirty.Get)

	if !hooks.TriggerBeforeUnload() {
		t.Fatal("expected active beforeunload before owner disposal")
	}
	childOwner.Dispose()
	if hooks.TriggerBeforeUnload() {
		t.Fatal("expected beforeunload cleaned up after owner disposal")
	}
	rc.Navigate("/other")
	if got := rc.Path(rx.Untracked()); got != "/other" {
		t.Fatalf("expected navigation allowed after owner disposal, got %q", got)
	}

	// Context cancellation cleans up leave guard and beforeunload.
	cancelCtx, cancel := context.WithCancel(ctx)
	router.GuardDirty(cancelCtx, dirty.Get)
	if !hooks.TriggerBeforeUnload() {
		t.Fatal("expected active beforeunload before cancel")
	}
	cancel()
	// Give context.AfterFunc goroutine a brief moment to run.
	deadline := time.Now().Add(time.Second)
	for hooks.TriggerBeforeUnload() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if hooks.TriggerBeforeUnload() {
		t.Fatal("expected beforeunload cleaned up after ctx cancel")
	}
	rc.Navigate("/next")
	if got := rc.Path(rx.Untracked()); got != "/next" {
		t.Fatalf("expected navigation allowed after ctx cancel, got %q", got)
	}
}

func TestGuardAutoSaveProtectsUnsavedSavingErrorAndAllowsAfterSave(t *testing.T) {
	ctx, _, rc, hooks := newGuardTestRouter(t, "/edit")

	// Nil controller returns safe no-op.
	router.GuardAutoSave[string](ctx, nil)()

	draft := rx.New("initial")
	var shouldFail atomic.Bool
	saveStarted := make(chan struct{}, 4)
	allowSaveFinish := make(chan struct{})

	auto := rx.AutoSave(ctx, draft.Get, 20*time.Millisecond, func(_ context.Context, _ string) error {
		select {
		case saveStarted <- struct{}{}:
		default:
		}
		<-allowSaveFinish
		if shouldFail.Load() {
			return errors.New("save failed")
		}
		return nil
	})

	unreg := router.GuardAutoSave(ctx, auto)
	defer unreg()

	// 1. Clean baseline -> allowed.
	if hooks.TriggerBeforeUnload() {
		t.Fatal("expected clean AutoSave to allow beforeunload")
	}

	// 2. Edit -> AutoSaveUnsaved -> blocked.
	shouldFail.Store(true)
	draft.Set("edited-1")
	if !hooks.TriggerBeforeUnload() {
		t.Fatal("expected unsaved AutoSave to prompt beforeunload")
	}
	rc.Navigate("/other")
	if got := rc.Path(rx.Untracked()); got != "/edit" {
		t.Fatalf("unsaved AutoSave should block navigation, got %q", got)
	}

	// 3. Debounce fires -> AutoSaveSaving -> still blocked.
	select {
	case <-saveStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for AutoSave to start saving")
	}
	if !hooks.TriggerBeforeUnload() {
		t.Fatal("expected in-flight saving AutoSave to prompt beforeunload")
	}
	rc.Navigate("/other")
	if got := rc.Path(rx.Untracked()); got != "/edit" {
		t.Fatalf("saving AutoSave should block navigation, got %q", got)
	}

	// 4. Release save with error -> AutoSaveError -> still blocked.
	close(allowSaveFinish)
	deadline := time.Now().Add(2 * time.Second)
	for auto.Status(rx.Untracked()) != rx.AutoSaveError && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if auto.Status(rx.Untracked()) != rx.AutoSaveError {
		t.Fatalf("status=%v, want AutoSaveError", auto.Status(rx.Untracked()))
	}
	if !hooks.TriggerBeforeUnload() {
		t.Fatal("expected failed AutoSave to prompt beforeunload")
	}
	rc.Navigate("/other")
	if got := rc.Path(rx.Untracked()); got != "/edit" {
		t.Fatalf("errored AutoSave should block navigation, got %q", got)
	}

	// 5. Retry save successfully -> AutoSaveSaved -> navigation & unload allowed!
	shouldFail.Store(false)
	auto.SaveNow()
	if auto.Status(rx.Untracked()) != rx.AutoSaveSaved || auto.IsDirty(rx.Untracked()) {
		t.Fatalf("expected clean AutoSaveSaved after SaveNow, status=%v dirty=%v", auto.Status(rx.Untracked()), auto.IsDirty(rx.Untracked()))
	}
	if hooks.TriggerBeforeUnload() {
		t.Fatal("expected saved AutoSave to allow beforeunload")
	}
	rc.Navigate("/other")
	if got := rc.Path(rx.Untracked()); got != "/other" {
		t.Fatalf("saved AutoSave should allow navigation to /other, got %q", got)
	}
}

func TestDefaultDirtyLeaveOptions(t *testing.T) {
	opts := router.DefaultDirtyLeaveOptions()
	if opts.Message != router.DefaultDirtyLeaveMessage {
		t.Fatalf("DefaultDirtyLeaveOptions().Message = %q, want %q", opts.Message, router.DefaultDirtyLeaveMessage)
	}
	if !opts.IncludeBeforeUnload {
		t.Fatal("DefaultDirtyLeaveOptions().IncludeBeforeUnload = false, want true")
	}
	if opts.Confirm != nil {
		t.Fatal("DefaultDirtyLeaveOptions().Confirm should default to nil")
	}
}
