// Package observers provides reactive wrappers around browser observer APIs
// (IntersectionObserver, ResizeObserver, MutationObserver, matchMedia,
// prefers-reduced-motion, and Page Visibility) with context-injectable mocks
// on native/SSR targets.
package observers

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const reducedMotionQuery = "(prefers-reduced-motion: reduce)"

// IntersectionEntry holds the latest intersection state for an observed element.
type IntersectionEntry struct {
	IsIntersecting bool
	Ratio          float64
}

// IntersectionOpts configures ObserveIntersection.
type IntersectionOpts struct {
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

// ReducedMotion returns a reactive rx.Read[bool] that is true when
// "(prefers-reduced-motion: reduce)" matches.
func ReducedMotion(ctx context.Context) rx.Read[bool] {
	return MediaQuery(ctx, reducedMotionQuery)
}

func registerCleanup(ctx context.Context, fn func()) {
	if fn == nil || ctx == nil {
		return
	}
	if o, ok := rx.OwnerFromContext(ctx); ok && o != nil {
		o.OnCleanup(fn)
		return
	}
	if ctx.Done() != nil {
		context.AfterFunc(ctx, fn)
	}
}
