// Package observers provides reactive wrappers around browser observer APIs
// (IntersectionObserver, ResizeObserver, MutationObserver, matchMedia,
// prefers-reduced-motion, prefers-color-scheme, prefers-contrast, viewport
// size, visual viewport, window focus, and Page Visibility) with context-injectable mocks
// on native/SSR targets.
package observers

import (
	"context"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const (
	reducedMotionQuery = "(prefers-reduced-motion: reduce)"
	prefersDarkQuery   = "(prefers-color-scheme: dark)"
	highContrastQuery  = "(prefers-contrast: more)"
)

// IntersectionEntry holds the latest intersection state for an observed element.
type IntersectionEntry struct {
	IsIntersecting bool
	Ratio          float64
}

// IntersectionOpts configures ObserveIntersection.
type IntersectionOpts struct {
	// Root is the scroll container to compare with: the same kinds of value as
	// the element. Nil is the viewport.
	Root       any
	RootMargin string
	Thresholds []float64
}

// SizeEntry holds the latest content-box dimensions for an observed element.
type SizeEntry struct {
	Width  float64
	Height float64
}

// MutationOpts configures ObserveMutation.
type MutationOpts struct {
	ChildList       bool
	Attributes      bool
	CharacterData   bool
	Subtree         bool
	AttributeFilter []string
}

// ReducedMotion returns a getter that is true when
// "(prefers-reduced-motion: reduce)" matches.
func ReducedMotion(ctx context.Context) rx.Getter[bool] {
	return MediaQuery(ctx, reducedMotionQuery)
}

// PrefersDark returns a getter that is true when
// "(prefers-color-scheme: dark)" matches.
func PrefersDark(ctx context.Context) rx.Getter[bool] {
	return MediaQuery(ctx, prefersDarkQuery)
}

// PrefersHighContrast returns a getter that is true when
// "(prefers-contrast: more)" matches.
func PrefersHighContrast(ctx context.Context) rx.Getter[bool] {
	return MediaQuery(ctx, highContrastQuery)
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
