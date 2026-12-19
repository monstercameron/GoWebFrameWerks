package router

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/monstercameron/GoWebFrameWerks/internal/pagelife"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// DefaultDirtyLeaveMessage is the default confirmation prompt shown when a
// user attempts to navigate away from a route with unsaved changes.
const DefaultDirtyLeaveMessage = "You have unsaved changes. Leave anyway?"

// DirtyLeaveOptions configures GuardDirty and GuardAutoSave navigation and
// browser unload protection.
type DirtyLeaveOptions struct {
	// Message is passed to Confirm (or window.confirm on Wasm) when leaving a
	// dirty route. Defaults to DefaultDirtyLeaveMessage when empty.
	Message string
	// Confirm optionally overrides the leave confirmation prompt (for custom
	// dialogs or headless/native tests). When nil, browser Wasm builds call
	// window.confirm(Message) and native builds block navigation while dirty.
	Confirm func(msg string) bool
	// IncludeBeforeUnload controls whether a browser beforeunload prompt is also
	// registered via web/observers.OnBeforeUnload. When no DirtyLeaveOptions are
	// passed to GuardDirty/GuardAutoSave, IncludeBeforeUnload defaults to true.
	IncludeBeforeUnload bool
}

// DefaultDirtyLeaveOptions returns DirtyLeaveOptions populated with the
// default confirmation message and IncludeBeforeUnload enabled.
func DefaultDirtyLeaveOptions() DirtyLeaveOptions {
	return DirtyLeaveOptions{
		Message:             DefaultDirtyLeaveMessage,
		IncludeBeforeUnload: true,
	}
}

// GuardDirty registers a route leave guard on ctx's *router.Context and
// (when IncludeBeforeUnload is enabled, the default when opts is omitted) a
// browser beforeunload handler via web/observers.OnBeforeUnload.
//
// While isDirty reports true:
//   - In-app navigations (Context.Navigate, Link clicks, Back/Forward) invoke
//     Confirm(Message) (or window.confirm on Wasm) and cancel navigation unless
//     it returns true.
//   - Browser reload/tab-close triggers the native beforeunload prompt.
//
// The returned unregister function immediately disables and removes both
// guards and is safe to call multiple times. Guards are also automatically
// cleaned up when ctx's rx.Owner is disposed or ctx is cancelled.
func GuardDirty(ctx context.Context, isDirty rx.Getter[bool], opts ...DirtyLeaveOptions) (unregister func()) {
	noop := func() {}
	if isDirty == nil {
		return noop
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return noop
	}
	owner, _ := rx.OwnerFromContext(ctx)
	if owner != nil && owner.Disposed() {
		return noop
	}

	msg := DefaultDirtyLeaveMessage
	includeBeforeUnload := len(opts) == 0
	var confirmFn func(string) bool
	for _, o := range opts {
		if o.Message != "" {
			msg = o.Message
		}
		if o.Confirm != nil {
			confirmFn = o.Confirm
		}
		includeBeforeUnload = o.IncludeBeforeUnload
	}
	if confirmFn == nil {
		confirmFn = defaultDirtyConfirm
	}

	var active atomic.Bool
	active.Store(true)

	checkDirty := func() bool {
		return isDirty(rx.Untracked())
	}

	isAlive := func() bool {
		if !active.Load() {
			return false
		}
		if ctx.Err() != nil {
			return false
		}
		if owner != nil && owner.Disposed() {
			return false
		}
		return true
	}

	rc := From(ctx)
	var guardID uint64
	if rc != nil {
		guardID = rc.addLeaveGuard(func(_ Location) bool {
			if !isAlive() {
				return true
			}
			if !checkDirty() {
				return true
			}
			return confirmFn(msg)
		})
	}

	var buCancel context.CancelFunc
	if includeBeforeUnload {
		var buCtx context.Context
		buCtx, buCancel = context.WithCancel(ctx)
		pagelife.OnBeforeUnload(buCtx, func() bool {
			if !isAlive() {
				return false
			}
			return checkDirty()
		})
	}

	var (
		once      sync.Once
		stopMu    sync.Mutex
		stopAfter func() bool
	)

	unreg := func() {
		once.Do(func() {
			active.Store(false)

			stopMu.Lock()
			stop := stopAfter
			stopAfter = nil
			stopMu.Unlock()
			if stop != nil {
				stop()
			}

			if rc != nil && guardID != 0 {
				rc.removeLeaveGuard(guardID)
			}
			if buCancel != nil {
				buCancel()
			}
		})
	}

	if ctx.Done() != nil {
		stop := context.AfterFunc(ctx, unreg)
		stopMu.Lock()
		stopAfter = stop
		stopMu.Unlock()
		if ctx.Err() != nil {
			unreg()
			return unreg
		}
	}
	if owner != nil {
		owner.OnCleanup(unreg)
	}

	return unreg
}

// GuardAutoSave protects an active rx.AutoSaveController from accidental route
// navigation or browser tab close while changes are unsaved, saving, or failed.
// Once AutoSave reaches AutoSaveSaved or AutoSaveIdle with Dirty() == false,
// navigation proceeds without prompting.
func GuardAutoSave[T any](ctx context.Context, auto *rx.AutoSaveController[T], opts ...DirtyLeaveOptions) (unregister func()) {
	if auto == nil {
		return func() {}
	}
	dirtyGetter := auto.Dirty()
	statusSig := auto.Status()
	return GuardDirty(ctx, func(t *rx.Track) bool {
		if dirtyGetter(t) {
			return true
		}
		st := statusSig.Get(t)
		return st == rx.AutoSaveUnsaved || st == rx.AutoSaveSaving || st == rx.AutoSaveError
	}, opts...)
}
