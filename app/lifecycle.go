package app

import (
	"context"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/internal/pagelife"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type beforeUnloadEntry struct {
	id  uint64
	ctx context.Context
	fn  func()
}

type beforeUnloadRegistry struct {
	mu        sync.Mutex
	nextID    uint64
	entries   []beforeUnloadEntry
	wired     bool
	wireOwner *rx.Owner
}

var (
	beforeUnloadMu         sync.Mutex
	beforeUnloadRegistries map[*rx.Runtime]*beforeUnloadRegistry
	defaultBeforeUnloadReg beforeUnloadRegistry
)

func getBeforeUnloadRegistry(rt *rx.Runtime, create bool) *beforeUnloadRegistry {
	if rt == nil {
		return &defaultBeforeUnloadReg
	}
	beforeUnloadMu.Lock()
	reg := beforeUnloadRegistries[rt]
	if reg == nil && create {
		if beforeUnloadRegistries == nil {
			beforeUnloadRegistries = make(map[*rx.Runtime]*beforeUnloadRegistry)
		}
		reg = &beforeUnloadRegistry{}
		beforeUnloadRegistries[rt] = reg
	}
	beforeUnloadMu.Unlock()
	return reg
}

func cleanupEmptyBeforeUnloadRegistry(rt *rx.Runtime, reg *beforeUnloadRegistry) {
	if rt == nil || reg == nil {
		return
	}
	beforeUnloadMu.Lock()
	if cur := beforeUnloadRegistries[rt]; cur == reg {
		reg.mu.Lock()
		empty := len(reg.entries) == 0 && !reg.wired
		reg.mu.Unlock()
		if empty {
			delete(beforeUnloadRegistries, rt)
		}
	}
	beforeUnloadMu.Unlock()
}

func (r *beforeUnloadRegistry) flush() {
	if r == nil {
		return
	}
	r.mu.Lock()
	snapshot := make([]beforeUnloadEntry, len(r.entries))
	copy(snapshot, r.entries)
	r.mu.Unlock()

	for _, entry := range snapshot {
		runBeforeUnloadCallback(entry.ctx, entry.fn)
	}
}

func runBeforeUnloadCallback(ctx context.Context, fn func()) {
	if fn == nil {
		return
	}
	defer func() {
		if rec := recover(); rec != nil {
			if ctx != nil {
				if owner, ok := rx.OwnerFromContext(ctx); ok && owner != nil && !owner.Disposed() && ctx.Err() == nil {
					owner.ReportError(&PanicError{Value: rec, Stack: captureStack()})
				}
			}
		}
	}()
	fn()
}

// OnBeforeUnload registers fn to run synchronously when the page is being
// hidden or unloaded (wired automatically to observers.OnPageHide and
// observers.OnBeforeUnload on first registration for ctx's runtime).
//
// Use app.OnBeforeUnload for synchronous last-chance state flushing (such as
// persisting a storage.Draft to localStorage or queuing a beacon); it never
// triggers a browser leave-confirmation prompt and recovers panics per callback
// so remaining flush hooks still execute.
//
// For unsaved-changes leave-confirmation prompts (covering both in-app route
// transitions and browser unload), use router.GuardDirty or router.GuardAutoSave
// instead of calling the low-level web/observers.OnBeforeUnload(ctx, func() bool)
// primitive directly.
//
// The returned cancel function unregisters fn immediately and is safe to call
// multiple times. Registration is also automatically cleaned up when ctx's
// rx.Owner disposes or ctx is cancelled.
//
// Deprecated: app.OnBeforeUnload shares its name with web/observers.OnBeforeUnload
// (which has signature func(context.Context, func() bool) func()). Use
// web/observers.OnBeforeUnload for browser leave-confirmation prompts,
// router.GuardDirty / router.GuardAutoSave for unsaved-changes route and unload
// guards, or web/observers.OnPageHide for synchronous teardown/flush hooks.
// Will be removed in v2.0.0.
func OnBeforeUnload(ctx context.Context, fn func()) (cancel func()) {
	noop := func() {}
	if fn == nil {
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

	rt, _ := rx.RuntimeFromContext(ctx)

	var reg *beforeUnloadRegistry
	var id uint64
	var wireCtx context.Context
	var shouldWire bool

	// Hold beforeUnloadMu across registry lookup/creation and reg.mu append
	// (matching cleanupEmptyBeforeUnloadRegistry's lock order) so a concurrent
	// cleanup cannot delete reg from beforeUnloadRegistries before this entry
	// is appended.
	beforeUnloadMu.Lock()
	if rt == nil {
		reg = &defaultBeforeUnloadReg
	} else {
		reg = beforeUnloadRegistries[rt]
		if reg == nil {
			if beforeUnloadRegistries == nil {
				beforeUnloadRegistries = make(map[*rx.Runtime]*beforeUnloadRegistry)
			}
			reg = &beforeUnloadRegistry{}
			beforeUnloadRegistries[rt] = reg
		}
	}
	reg.mu.Lock()
	reg.nextID++
	id = reg.nextID
	reg.entries = append(reg.entries, beforeUnloadEntry{
		id:  id,
		ctx: ctx,
		fn:  fn,
	})
	if !reg.wired {
		_, wireOwner := rx.NewRootContext(context.Background())
		wireCtx = rx.WithOwner(context.WithoutCancel(ctx), wireOwner)
		reg.wired = true
		reg.wireOwner = wireOwner
		shouldWire = true
	}
	reg.mu.Unlock()
	beforeUnloadMu.Unlock()

	if shouldWire {
		pagelife.OnPageHide(wireCtx, func() {
			reg.flush()
		})
		pagelife.OnBeforeUnload(wireCtx, func() bool {
			reg.flush()
			return false
		})
	}

	var once sync.Once
	var stopAfter func() bool
	var stopMu sync.Mutex

	unregister := func() {
		once.Do(func() {
			stopMu.Lock()
			stop := stopAfter
			stopAfter = nil
			stopMu.Unlock()
			if stop != nil {
				stop()
			}

			var ownerToDispose *rx.Owner
			reg.mu.Lock()
			for i, entry := range reg.entries {
				if entry.id == id {
					reg.entries = append(reg.entries[:i], reg.entries[i+1:]...)
					break
				}
			}
			if len(reg.entries) == 0 && reg.wired {
				ownerToDispose = reg.wireOwner
				reg.wireOwner = nil
				reg.wired = false
			}
			reg.mu.Unlock()

			if ownerToDispose != nil {
				ownerToDispose.Dispose()
			}
			cleanupEmptyBeforeUnloadRegistry(rt, reg)
		})
	}

	if ctx.Done() != nil {
		stop := context.AfterFunc(ctx, unregister)
		stopMu.Lock()
		stopAfter = stop
		stopMu.Unlock()
		if ctx.Err() != nil {
			unregister()
			return unregister
		}
	}
	if owner != nil {
		owner.OnCleanup(unregister)
	}

	return unregister
}

// FlushBeforeUnload synchronously runs all currently registered OnBeforeUnload
// callbacks for ctx's runtime in registration order, recovering any panic in
// individual callbacks so remaining callbacks still execute.
func FlushBeforeUnload(ctx context.Context) {
	var rt *rx.Runtime
	if ctx != nil {
		rt, _ = rx.RuntimeFromContext(ctx)
	}
	reg := getBeforeUnloadRegistry(rt, false)
	if reg == nil {
		return
	}
	reg.flush()
}
