// Package rxinternal exposes low-level reactive runtime plumbing from package rx
// to internal framework packages (app, router, testkit) without polluting rx's public API.
package rxinternal

import (
	"context"
	"sync"
)

// Hooks holds the internal plumbing callbacks registered by package rx during init.
//
// The table is immutable wiring, not runtime state: it holds only stateless
// function values that take their *rx.Runtime or *rx.Owner as an argument, so
// every Runtime and App in the process shares it safely. It is written exactly
// once, by Register from package rx's init function, which the Go runtime
// completes before any importer's init or main starts; after that it is only
// read, so no lock is needed. Never call Register from anywhere else, and
// never store per-Runtime or per-App state in a hook's closure.
type Hooks struct {
	NewChildOwners func(parent any, n int) any
	WatchWithOwner func(owner any, fn any)
	SetAfterFlush  func(rt any, fn func())
	SetFlushWatch  func(rt any, fn func(active bool))
	BeginMount     func(rt any)
	EndMount       func(rt any)
	DeferEffects   func(rt any, deferMode bool)
	SetBootData    func(rt any, key string, raw []byte)
	BootData       func(rt any, key string) ([]byte, bool)

	EnableBootRecording func(rt any)
	DrainBootRecords    func(rt any) map[string][]byte
}

var hooks Hooks

// Register installs package rx's internal runtime hooks. It must be called only
// from package rx's init function; see Hooks for why that makes the table safe
// to read without synchronisation.
func Register(h Hooks) {
	hooks = h
}

// NewChildOwners allocates a contiguous slab of n child *rx.Owner values under parent.
// The returned concrete value is []rx.Owner.
func NewChildOwners(parent any, n int) any {
	if hooks.NewChildOwners == nil {
		return nil
	}
	return hooks.NewChildOwners(parent, n)
}

// WatchWithOwner binds a synchronous reactive computation fn (func(*rx.Track)) directly to owner.
func WatchWithOwner(owner any, fn any) {
	if hooks.WatchWithOwner == nil {
		return
	}
	hooks.WatchWithOwner(owner, fn)
}

// SetAfterFlush registers an optional callback invoked outside rt's lock after a flush drains.
func SetAfterFlush(rt any, fn func()) {
	if hooks.SetAfterFlush == nil {
		return
	}
	hooks.SetAfterFlush(rt, fn)
}

// SetFlushWatch registers an optional callback that is told when a flush of rt
// starts and ends, on the goroutine that flushes. It runs under rt's lock, so it
// must return quickly and must not call into package rx. Package testkit uses it
// to know that a page is being drawn.
func SetFlushWatch(rt any, fn func(active bool)) {
	if hooks.SetFlushWatch == nil {
		return
	}
	hooks.SetFlushWatch(rt, fn)
}

// BeginMount defers rx.Effect executions and asynchronous Owner disposals until EndMount.
func BeginMount(rt any) {
	if hooks.BeginMount == nil {
		return
	}
	hooks.BeginMount(rt)
}

// EndMount re-enables rx.Effect execution, applies deferred Owner disposals, and flushes deferred effects.
func EndMount(rt any) {
	if hooks.EndMount == nil {
		return
	}
	hooks.EndMount(rt)
}

// DeferEffects toggles post-mount effect deferral mode on rt without blocking Owner.Dispose.
func DeferEffects(rt any, deferMode bool) {
	if hooks.DeferEffects == nil {
		return
	}
	hooks.DeferEffects(rt, deferMode)
}

// SetBootData stores serialized hydration payload for a Resource SSR key on rt.
func SetBootData(rt any, key string, raw []byte) {
	if hooks.SetBootData == nil {
		return
	}
	hooks.SetBootData(rt, key, raw)
}

// BootData retrieves and consumes serialized hydration payload for a Resource SSR key on rt.
func BootData(rt any, key string) ([]byte, bool) {
	if hooks.BootData == nil {
		return nil, false
	}
	return hooks.BootData(rt, key)
}

// EnableBootRecording makes rt collect the encoded payloads of keyed, codec-bearing
// rx.Resource values that resolve on it, for SSR boot replay. Server-only; a no-op on js/wasm.
func EnableBootRecording(rt any) {
	if hooks.EnableBootRecording == nil {
		return
	}
	hooks.EnableBootRecording(rt)
}

// DrainBootRecords returns and clears the payloads recorded on rt since the previous call.
func DrainBootRecords(rt any) map[string][]byte {
	if hooks.DrainBootRecords == nil {
		return nil
	}
	return hooks.DrainBootRecords(rt)
}

type lazyPersistKey struct{}

// LazyPersistSource carries a deferred raw __fw_persist__ wire payload on a
// context so app hydration does not force-link rx.PersistBag.DecodeWire into
// Wasm bundles that never call rx.Persist / rx.PersistString / rx.PersistBagFromContext.
type LazyPersistSource struct {
	Raw     string
	OnError func(error)
	Once    sync.Once
	Decoded any
}

// WithLazyPersistSource attaches src to ctx for lazy PersistBag decoding.
func WithLazyPersistSource(ctx context.Context, src *LazyPersistSource) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, lazyPersistKey{}, src)
}

// LazyPersistSourceFromContext returns the deferred persist source attached to ctx, if any.
func LazyPersistSourceFromContext(ctx context.Context) (*LazyPersistSource, bool) {
	if ctx == nil {
		return nil, false
	}
	src, ok := ctx.Value(lazyPersistKey{}).(*LazyPersistSource)
	return src, ok && src != nil
}
