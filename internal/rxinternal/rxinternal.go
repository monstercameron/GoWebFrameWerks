// Package rxinternal exposes low-level reactive runtime plumbing from package rx
// to internal framework packages (app, router, testkit) without polluting rx's public API.
package rxinternal

// Runner is a zero-closure reactive computation target used by app's DOM binding slabs.
type Runner interface {
	Run(track any) // track is concrete *rx.Track
}

// Hooks holds the internal plumbing callbacks registered by package rx during init.
type Hooks struct {
	NewChildOwners       func(parent any, n int) any
	WatchWithOwner       func(owner any, fn any)
	WatchRunnerWithOwner func(owner any, r Runner)
	SetAfterFlush        func(rt any, fn func())
	BeginMount           func(rt any)
	EndMount             func(rt any)
	DeferEffects         func(rt any, deferMode bool)
	SetBootData          func(rt any, key string, raw []byte)
	BootData             func(rt any, key string) ([]byte, bool)
}

var hooks Hooks

// Register installs package rx's internal runtime hooks.
func Register(h Hooks) {
	hooks = h
}

// NewChildOwners allocates a contiguous slab of n child *rx.Owner values under parent.
// The returned concrete value is []rx.Owner.
func NewChildOwners(parent any, n int) any {
	return hooks.NewChildOwners(parent, n)
}

// WatchWithOwner binds a synchronous reactive computation fn (func(*rx.Track)) directly to owner.
func WatchWithOwner(owner any, fn any) {
	hooks.WatchWithOwner(owner, fn)
}

// WatchRunnerWithOwner binds a zero-closure Runner computation directly to owner.
func WatchRunnerWithOwner(owner any, r Runner) {
	hooks.WatchRunnerWithOwner(owner, r)
}

// SetAfterFlush registers an optional callback invoked outside rt's lock after a flush drains.
func SetAfterFlush(rt any, fn func()) {
	hooks.SetAfterFlush(rt, fn)
}

// BeginMount defers rx.Effect executions and asynchronous Owner disposals until EndMount.
func BeginMount(rt any) {
	hooks.BeginMount(rt)
}

// EndMount re-enables rx.Effect execution, applies deferred Owner disposals, and flushes deferred effects.
func EndMount(rt any) {
	hooks.EndMount(rt)
}

// DeferEffects toggles post-mount effect deferral mode on rt without blocking Owner.Dispose.
func DeferEffects(rt any, deferMode bool) {
	hooks.DeferEffects(rt, deferMode)
}

// SetBootData stores serialized hydration payload for a Resource SSR key on rt.
func SetBootData(rt any, key string, raw []byte) {
	hooks.SetBootData(rt, key, raw)
}

// BootData retrieves and consumes serialized hydration payload for a Resource SSR key on rt.
func BootData(rt any, key string) ([]byte, bool) {
	return hooks.BootData(rt, key)
}
