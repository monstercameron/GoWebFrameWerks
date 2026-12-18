package app

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

type enhanceConfig struct {
	interactionEvents []string
	onViewport        bool
	rootMargin        string
}

// EnhanceOption configures progressive enhancement behavior for Enhance.
type EnhanceOption func(*enhanceConfig)

// EnhanceOnInteraction defers invoking the enhance callback for each matched
// element until one of the given DOM events fires on that element for the first
// time (defaulting to "click", "focusin", and "pointerdown" when no events are passed).
func EnhanceOnInteraction(events ...string) EnhanceOption {
	return func(c *enhanceConfig) {
		if len(events) == 0 {
			c.interactionEvents = append(c.interactionEvents, "click", "focusin", "pointerdown")
			return
		}
		for _, ev := range events {
			if ev != "" {
				c.interactionEvents = append(c.interactionEvents, ev)
			}
		}
	}
}

// EnhanceOnViewport defers invoking the enhance callback for each matched
// element until it enters the viewport (observed via IntersectionObserver on
// js/wasm with the optional CSS rootMargin, e.g. "200px").
func EnhanceOnViewport(rootMargin string) EnhanceOption {
	return func(c *enhanceConfig) {
		c.onViewport = true
		c.rootMargin = rootMargin
	}
}

// EnhanceRoot abstracts a document/container root for Enhance on non-Wasm hosts
// (implemented by *testkit.TestDOM for native unit tests).
type EnhanceRoot interface {
	QueryAllHandles(selector string) []view.ElementHandle
}

type enhanceRootKey struct{}

// WithEnhanceRoot attaches an EnhanceRoot to ctx so Enhance can discover and
// enhance elements in native Go tests without a browser DOM.
func WithEnhanceRoot(ctx context.Context, root EnhanceRoot) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, enhanceRootKey{}, root)
}

func enhanceRootFromContext(ctx context.Context) (EnhanceRoot, bool) {
	if ctx == nil {
		return nil, false
	}
	r, ok := ctx.Value(enhanceRootKey{}).(EnhanceRoot)
	return r, ok && r != nil
}

func buildEnhanceConfig(opts []EnhanceOption) enhanceConfig {
	var cfg enhanceConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return cfg
}

// Enhance progressively enhances every DOM element matching selector without
// mounting a full SPA root. Each matched element receives its own child rx.Owner
// and a bound *h.ElRef. Calling the returned dispose function disposes all child
// owners and removes any pending lazy listeners or observers.
func Enhance(ctx context.Context, selector string, fn func(elCtx context.Context, el *h.ElRef), opts ...EnhanceOption) (count int, dispose func()) {
	if selector == "" || fn == nil {
		return 0, func() {}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cfg := buildEnhanceConfig(opts)
	return enhanceImpl(ctx, selector, fn, cfg)
}
