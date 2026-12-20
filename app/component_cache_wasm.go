//go:build js && wasm

package app

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// ComponentCache is the js/wasm counterpart of the server's SSR fragment cache.
// Components are rendered on the client, so nothing is cached and every method
// is a no-op. The type exists so shared code compiles on both targets.
type ComponentCache struct{}

// NewComponentCache returns an empty ComponentCache on js/wasm. maxEntries is ignored.
func NewComponentCache(maxEntries int) *ComponentCache {
	return &ComponentCache{}
}

// WithComponentCache returns ctx unchanged on js/wasm, because no cache is attached.
func WithComponentCache(ctx context.Context, cache *ComponentCache) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// ComponentCacheFromContext reports that no cache is attached on js/wasm.
func ComponentCacheFromContext(ctx context.Context) (*ComponentCache, bool) {
	return nil, false
}

// RevalidateTag evicts nothing on js/wasm and returns 0.
func (c *ComponentCache) RevalidateTag(tags ...string) int {
	return 0
}

// Purge is a no-op on js/wasm.
func (c *ComponentCache) Purge() {}

// Stats returns zero counters on js/wasm.
func (c *ComponentCache) Stats() ComponentCacheStats {
	return ComponentCacheStats{}
}

// RevalidateTag evicts nothing on js/wasm and returns 0.
func RevalidateTag(ctx context.Context, tags ...string) int {
	return 0
}

// CacheComponent renders the component directly on js/wasm. The client has no
// SSR fragment cache, which matches the server path with no cache attached, so
// opts are ignored.
func CacheComponent(ctx context.Context, key string, render func(context.Context) h.Node, opts ...CacheOption) h.Node {
	if render == nil {
		return h.None()
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return render(ctx)
}

// CacheHole mounts render on js/wasm, or fallback when render is nil. Hole
// markers exist only in server PPR shells, so none are emitted here.
func CacheHole(name string, fallback h.Node, render func(context.Context) h.Node) h.Node {
	return &view.AwaitNode{
		Key: "ppr:" + name,
		Poll: func(ctx context.Context, _ view.TrackToken) (bool, error, h.Node) {
			if render == nil {
				return true, nil, fallback
			}
			return true, nil, render(ctx)
		},
	}
}
