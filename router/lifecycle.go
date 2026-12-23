package router

import (
	"context"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// lifecycleController decouples Context/MatchResult from *routeLifecycle so
// apps that never call OnActivate, OnDeactivate, Loaded, KeepAlive, or
// WithKeepAliveCache dead-code-eliminate routeLifecycle and its methods in Wasm.
type lifecycleController interface {
	activate()
	deactivate()
	clear()
	isKeepAlive() bool
	setKeepAlive(bool)
	getRevalidator() func(context.Context) error
}

type lifecycleHook struct {
	id uint64
	fn func()
}

type routeLifecycle struct {
	mu          sync.Mutex
	pageOwner   *rx.Owner
	nextID      uint64
	onActivate  []lifecycleHook
	onDeact     []lifecycleHook
	active      bool
	disposed    bool
	keepAlive   bool
	revalidator func(context.Context) error
}

func newRouteLifecycle(pageOwner *rx.Owner, keepAlive bool) *routeLifecycle {
	return &routeLifecycle{
		pageOwner: pageOwner,
		keepAlive: keepAlive,
	}
}

func ensureRouteLifecycle(ctx context.Context) *routeLifecycle {
	rc := From(ctx)
	if rc == nil {
		return nil
	}
	// If rc is currently rendering a route (either a per-request scope or a
	// direct Render call), attach lazily to rc.renderLC.
	rc.mu.Lock()
	if rc.rendering {
		if lc, ok := rc.renderLC.(*routeLifecycle); ok && lc != nil {
			rc.mu.Unlock()
			return lc
		}
		po := rc.renderOwner
		if po == nil {
			po, _ = rx.OwnerFromContext(ctx)
		}
		lc := newRouteLifecycle(po, rc.renderKeepAlive)
		rc.renderLC = lc
		rc.mu.Unlock()
		return lc
	}
	rc.mu.Unlock()

	live := rc.target()
	if live == nil {
		return nil
	}
	live.mu.Lock()
	if lc, ok := live.activeLifecycle.(*routeLifecycle); ok && lc != nil {
		live.mu.Unlock()
		return lc
	}
	if live.activePageOwner != nil && !live.activePageOwner.Disposed() {
		lc := newRouteLifecycle(live.activePageOwner, live.keepAlivePattern != "")
		lc.active = true
		live.activeLifecycle = lc
		po := live.activePageOwner
		live.mu.Unlock()
		po.OnCleanup(func() {
			lc.deactivate()
			lc.clear()
		})
		return lc
	}
	live.mu.Unlock()
	return nil
}

func (lc *routeLifecycle) setKeepAlive(v bool) {
	if lc == nil {
		return
	}
	lc.mu.Lock()
	lc.keepAlive = v
	lc.mu.Unlock()
}

func (lc *routeLifecycle) isKeepAlive() bool {
	if lc == nil {
		return false
	}
	lc.mu.Lock()
	v := lc.keepAlive
	lc.mu.Unlock()
	return v
}

func (lc *routeLifecycle) setRevalidator(fn func(context.Context) error) {
	if lc == nil {
		return
	}
	lc.mu.Lock()
	lc.revalidator = fn
	lc.mu.Unlock()
}

func (lc *routeLifecycle) getRevalidator() func(context.Context) error {
	if lc == nil {
		return nil
	}
	lc.mu.Lock()
	fn := lc.revalidator
	lc.mu.Unlock()
	return fn
}

func (lc *routeLifecycle) addActivate(fn func()) (id uint64, fireNow bool) {
	lc.mu.Lock()
	if lc.disposed {
		lc.mu.Unlock()
		return 0, false
	}
	lc.nextID++
	id = lc.nextID
	lc.onActivate = append(lc.onActivate, lifecycleHook{id: id, fn: fn})
	fireNow = lc.active
	lc.mu.Unlock()
	return id, fireNow
}

func (lc *routeLifecycle) removeActivate(id uint64) {
	if id == 0 {
		return
	}
	lc.mu.Lock()
	for i := range lc.onActivate {
		if lc.onActivate[i].id == id {
			copy(lc.onActivate[i:], lc.onActivate[i+1:])
			lc.onActivate[len(lc.onActivate)-1] = lifecycleHook{}
			lc.onActivate = lc.onActivate[:len(lc.onActivate)-1]
			break
		}
	}
	lc.mu.Unlock()
}

func (lc *routeLifecycle) addDeactivate(fn func()) uint64 {
	lc.mu.Lock()
	if lc.disposed {
		lc.mu.Unlock()
		return 0
	}
	lc.nextID++
	id := lc.nextID
	lc.onDeact = append(lc.onDeact, lifecycleHook{id: id, fn: fn})
	lc.mu.Unlock()
	return id
}

func (lc *routeLifecycle) removeDeactivate(id uint64) {
	if id == 0 {
		return
	}
	lc.mu.Lock()
	for i := range lc.onDeact {
		if lc.onDeact[i].id == id {
			copy(lc.onDeact[i:], lc.onDeact[i+1:])
			lc.onDeact[len(lc.onDeact)-1] = lifecycleHook{}
			lc.onDeact = lc.onDeact[:len(lc.onDeact)-1]
			break
		}
	}
	lc.mu.Unlock()
}

func (lc *routeLifecycle) activate() {
	if lc == nil {
		return
	}
	lc.mu.Lock()
	if lc.disposed || lc.active {
		lc.mu.Unlock()
		return
	}
	lc.active = true
	snap := make([]lifecycleHook, len(lc.onActivate))
	copy(snap, lc.onActivate)
	lc.mu.Unlock()
	for _, h := range snap {
		if h.fn != nil {
			h.fn()
		}
	}
}

func (lc *routeLifecycle) deactivate() {
	if lc == nil {
		return
	}
	lc.mu.Lock()
	if !lc.active {
		lc.mu.Unlock()
		return
	}
	lc.active = false
	snap := make([]lifecycleHook, len(lc.onDeact))
	copy(snap, lc.onDeact)
	lc.mu.Unlock()
	for _, h := range snap {
		if h.fn != nil {
			h.fn()
		}
	}
}

func (lc *routeLifecycle) clear() {
	if lc == nil {
		return
	}
	lc.mu.Lock()
	lc.disposed = true
	lc.active = false
	lc.onActivate = nil
	lc.onDeact = nil
	lc.revalidator = nil
	lc.mu.Unlock()
}

func (lc *routeLifecycle) isActive() bool {
	if lc == nil {
		return true
	}
	lc.mu.Lock()
	v := lc.active && !lc.disposed
	lc.mu.Unlock()
	return v
}

// activeGuard returns a function reporting whether the KeepAlive route owning
// ctx is currently active, or nil when ctx does not belong to a KeepAlive route
// (including persistent layout shells and non-KeepAlive routes). Global
// listeners such as h.Shortcut use this so inactive KeepAlive routes do not
// handle document or window events in the background.
func activeGuard(ctx context.Context) func() bool {
	if isPersistentLayoutContext(ctx) {
		return nil
	}
	rc := From(ctx)
	if rc == nil {
		return nil
	}
	rc.mu.Lock()
	rendering := rc.rendering
	renderKA := rc.renderKeepAlive
	rc.mu.Unlock()
	if rendering {
		if !renderKA {
			return nil
		}
		lc := ensureRouteLifecycle(ctx)
		if lc == nil {
			return nil
		}
		return lc.isActive
	}
	live := rc.target()
	if live == nil {
		return nil
	}
	live.mu.Lock()
	lc, ok := live.activeLifecycle.(*routeLifecycle)
	live.mu.Unlock()
	if !ok || lc == nil || !lc.isKeepAlive() {
		return nil
	}
	return lc.isActive
}

type keepAliveEntry struct {
	pattern   string
	owner     *rx.Owner
	domOwner  *rx.Owner
	node      h.Node
	layoutIDs []uint64
	lc        lifecycleController
}
