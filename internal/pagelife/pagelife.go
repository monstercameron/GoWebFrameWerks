// Package pagelife provides shared pagehide and beforeunload lifecycle hooks
// with context-injectable test triggers, allowing app, router, and
// web/observers to interoperate without pulling web/observers (and its
// breakpoint/media/sort dependencies) into minimal Wasm apps.
package pagelife

import (
	"context"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Registrar receives pagehide and beforeunload callback registrations from
// context-injected lifecycle hook controllers (such as web/observers.LifecycleHooks).
//
// A Registrar is always carried by a context (WithRegistrar), so the hooks of
// one App or test never leak into another: there is no process-wide default.
type Registrar interface {
	AddPageHide(ctx context.Context, fn func())
	AddBeforeUnload(ctx context.Context, fn func() (prompt bool))
}

type registrarCtxKey struct{}

// WithRegistrar binds r to ctx so OnPageHide and OnBeforeUnload forward
// registrations to r.
func WithRegistrar(ctx context.Context, r Registrar) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, registrarCtxKey{}, r)
}

func explicitRegistrar(ctx context.Context) (Registrar, bool) {
	if ctx == nil {
		return nil, false
	}
	r, ok := ctx.Value(registrarCtxKey{}).(Registrar)
	return r, ok && r != nil
}

func scopeClosed(ctx context.Context) bool {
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

func registerCleanup(ctx context.Context, fn func()) {
	if fn == nil || ctx == nil {
		return
	}
	var once sync.Once
	run := func() {
		once.Do(fn)
	}
	var stopAfter func() bool
	if ctx.Done() != nil {
		stopAfter = context.AfterFunc(ctx, run)
	}
	if o, ok := rx.OwnerFromContext(ctx); ok && o != nil {
		o.OnCleanup(func() {
			if stopAfter != nil {
				stopAfter()
			}
			run()
		})
	}
}
