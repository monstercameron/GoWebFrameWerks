// Package routerbridge holds internal plumbing callbacks registered once by
// package router during init, so app and testkit can coordinate persistent
// layouts, KeepAlive focus announcements, and inactive-route listener guards
// without expanding router's public API.
package routerbridge

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Hooks holds the stateless callbacks registered once by package router's init.
type Hooks struct {
	SharedLayoutDepth           func(res any) int
	OuterLayoutOwner            func(res any) (*rx.Owner, bool)
	ApplyLayoutSlot             func(res any) bool
	RebuildFullLayout           func(res any, ctx context.Context) h.Node
	EnableLayoutOutlets         func(res any)
	ResetLayouts                func(rc any)
	DisposeNewLayouts           func(res any)
	SetOnReuseFocus             func(rc any, fn func())
	ActiveGuard                 func(ctx context.Context) func() bool
	WithPersistentLayoutContext func(ctx context.Context) context.Context
}

var hooks Hooks

// Register installs the package router hooks. It must only be called from
// package router's init function.
func Register(h Hooks) {
	hooks = h
}

// SharedLayoutDepth reports how many outer layouts were kept mounted from the
// previous route for res.
func SharedLayoutDepth(res any) int {
	if hooks.SharedLayoutDepth == nil {
		return 0
	}
	return hooks.SharedLayoutDepth(res)
}

// OuterLayoutOwner returns the DOM mount owner for res and reports whether
// that owner belongs to a persistent layout shell (true) or a leaf KeepAlive
// page (false).
func OuterLayoutOwner(res any) (*rx.Owner, bool) {
	if hooks.OuterLayoutOwner == nil {
		return nil, false
	}
	return hooks.OuterLayoutOwner(res)
}

// ApplyLayoutSlot swaps the innermost shared layout's outlet slot to display
// res's rendered inner subtree, returning false if a full remount is required.
func ApplyLayoutSlot(res any) bool {
	if hooks.ApplyLayoutSlot == nil {
		return false
	}
	return hooks.ApplyLayoutSlot(res)
}

// RebuildFullLayout disposes any stale active layouts on res's router context
// and wraps res's already-rendered inner node in a fresh full layout chain.
func RebuildFullLayout(res any, ctx context.Context) h.Node {
	if hooks.RebuildFullLayout == nil {
		return nil
	}
	return hooks.RebuildFullLayout(res, ctx)
}

// EnableLayoutOutlets enables outlet markers around each layout during SSR.
func EnableLayoutOutlets(res any) {
	if hooks.EnableLayoutOutlets != nil {
		hooks.EnableLayoutOutlets(res)
	}
}

// ResetLayouts disposes all active persistent layout frames on rc.
func ResetLayouts(rc any) {
	if hooks.ResetLayouts != nil {
		hooks.ResetLayouts(rc)
	}
}

// DisposeNewLayouts disposes any uncommitted persistent layout frames attached
// to res and clears its references to them.
func DisposeNewLayouts(res any) {
	if hooks.DisposeNewLayouts != nil {
		hooks.DisposeNewLayouts(res)
	}
}

// SetOnReuseFocus registers a callback run on same-pattern KeepAlive reuse.
func SetOnReuseFocus(rc any, fn func()) {
	if hooks.SetOnReuseFocus != nil {
		hooks.SetOnReuseFocus(rc, fn)
	}
}

// ActiveGuard returns a guard reporting whether the KeepAlive route owning ctx
// is currently active, or nil for persistent layouts and non-KeepAlive routes.
func ActiveGuard(ctx context.Context) func() bool {
	if hooks.ActiveGuard == nil {
		return nil
	}
	return hooks.ActiveGuard(ctx)
}

// WithPersistentLayoutContext marks ctx as belonging to a persistent layout
// shell so its global event listeners are not gated by a KeepAlive leaf page.
func WithPersistentLayoutContext(ctx context.Context) context.Context {
	if hooks.WithPersistentLayoutContext == nil {
		return ctx
	}
	return hooks.WithPersistentLayoutContext(ctx)
}
