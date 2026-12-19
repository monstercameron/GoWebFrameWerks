package observers

import (
	"context"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/internal/pagelife"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type lifecycleHooksCtxKey struct{}

type pageHideEntry struct {
	id uint64
	fn func()
}

type beforeUnloadEntry struct {
	id uint64
	fn func() bool
}

// LifecycleHooks provides context-injectable synchronous triggers for pagehide,
// visibilitychange (hidden), and beforeunload lifecycle callbacks in tests.
//
// For application code: use app.OnBeforeUnload for synchronous state flushing
// on hide/unload, and router.GuardDirty or router.GuardAutoSave for
// unsaved-changes leave-confirmation prompts.
type LifecycleHooks struct {
	mu           sync.Mutex
	nextID       uint64
	pageHide     []pageHideEntry
	beforeUnload []beforeUnloadEntry
}

var defaultLifecycleHooks = NewLifecycleHooks()

func init() {
	pagelife.SetDefaultRegistrar(defaultLifecycleHooks)
}

// NewLifecycleHooks creates an isolated LifecycleHooks controller.
func NewLifecycleHooks() *LifecycleHooks {
	return &LifecycleHooks{}
}

// WithLifecycleHooks attaches h to ctx for OnPageHide and OnBeforeUnload.
func WithLifecycleHooks(ctx context.Context, h *LifecycleHooks) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx = context.WithValue(ctx, lifecycleHooksCtxKey{}, h)
	if h != nil {
		ctx = pagelife.WithRegistrar(ctx, h)
	}
	return ctx
}

func explicitLifecycleHooks(ctx context.Context) (*LifecycleHooks, bool) {
	if ctx == nil {
		return nil, false
	}
	h, ok := ctx.Value(lifecycleHooksCtxKey{}).(*LifecycleHooks)
	return h, ok && h != nil
}

func lifecycleHooksFromContext(ctx context.Context) *LifecycleHooks {
	if h, ok := explicitLifecycleHooks(ctx); ok {
		return h
	}
	return defaultLifecycleHooks
}

func lifecycleScopeClosed(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	if ctx.Err() != nil {
		return true
	}
	if o, ok := rx.OwnerFromContext(ctx); ok && o != nil && o.Disposed() {
		return true
	}
	return false
}

// AddPageHide implements internal/pagelife.Registrar.
func (h *LifecycleHooks) AddPageHide(ctx context.Context, fn func()) {
	h.addPageHide(ctx, fn)
}

// AddBeforeUnload implements internal/pagelife.Registrar.
func (h *LifecycleHooks) AddBeforeUnload(ctx context.Context, fn func() (prompt bool)) {
	h.addBeforeUnload(ctx, fn)
}

func (h *LifecycleHooks) addPageHide(ctx context.Context, fn func()) {
	if h == nil || fn == nil {
		return
	}
	h.mu.Lock()
	h.nextID++
	id := h.nextID
	h.pageHide = append(h.pageHide, pageHideEntry{id: id, fn: fn})
	h.mu.Unlock()

	var once sync.Once
	registerCleanup(ctx, func() {
		once.Do(func() {
			h.mu.Lock()
			for i, entry := range h.pageHide {
				if entry.id == id {
					h.pageHide = append(h.pageHide[:i], h.pageHide[i+1:]...)
					break
				}
			}
			h.mu.Unlock()
		})
	})
}

func (h *LifecycleHooks) addBeforeUnload(ctx context.Context, fn func() (prompt bool)) {
	if h == nil || fn == nil {
		return
	}
	h.mu.Lock()
	h.nextID++
	id := h.nextID
	h.beforeUnload = append(h.beforeUnload, beforeUnloadEntry{id: id, fn: fn})
	h.mu.Unlock()

	var once sync.Once
	registerCleanup(ctx, func() {
		once.Do(func() {
			h.mu.Lock()
			for i, entry := range h.beforeUnload {
				if entry.id == id {
					h.beforeUnload = append(h.beforeUnload[:i], h.beforeUnload[i+1:]...)
					break
				}
			}
			h.mu.Unlock()
		})
	})
}

// TriggerPageHide synchronously invokes all registered OnPageHide callbacks.
func (h *LifecycleHooks) TriggerPageHide() {
	if h == nil {
		return
	}
	h.mu.Lock()
	cbs := make([]func(), len(h.pageHide))
	for i, entry := range h.pageHide {
		cbs[i] = entry.fn
	}
	h.mu.Unlock()

	for _, fn := range cbs {
		fn()
	}
}

// TriggerVisibilityHidden synchronously simulates document.visibilityState
// transitioning to "hidden", invoking all registered OnPageHide callbacks.
func (h *LifecycleHooks) TriggerVisibilityHidden() {
	h.TriggerPageHide()
}

// TriggerBeforeUnload synchronously invokes all registered OnBeforeUnload
// callbacks and returns true if any callback requested a navigation prompt.
func (h *LifecycleHooks) TriggerBeforeUnload() (prompted bool) {
	if h == nil {
		return false
	}
	h.mu.Lock()
	cbs := make([]func() bool, len(h.beforeUnload))
	for i, entry := range h.beforeUnload {
		cbs[i] = entry.fn
	}
	h.mu.Unlock()

	for _, fn := range cbs {
		if fn() {
			prompted = true
		}
	}
	return prompted
}
