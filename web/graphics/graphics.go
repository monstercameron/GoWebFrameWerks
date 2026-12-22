// Package graphics provides a shared RequestAnimationFrame scheduler, typed
// Web Animations API (WAAPI) helpers, View Transitions support, and a lightweight
// Canvas2D drawing context handle.
package graphics

import (
	"errors"
	"time"
)

// MaxFrameDeltaMs is the upper bound (50ms) applied to animation frame deltas
// so tab backgrounding or GC pauses never cause physics/spring explosions.
const MaxFrameDeltaMs = 50.0

// ErrInvalidCanvas indicates a nil, non-canvas, or unsupported element was passed to NewCanvas2D.
var ErrInvalidCanvas = errors.New("graphics: invalid canvas element")

// ClampDeltaMs clamps dtMs to the range [0, MaxFrameDeltaMs].
func ClampDeltaMs(dtMs float64) float64 {
	if dtMs < 0 {
		return 0
	}
	if dtMs > MaxFrameDeltaMs {
		return MaxFrameDeltaMs
	}
	return dtMs
}

// Keyframe maps CSS property names (camelCase or kebab-case) to CSS values for WAAPI.
type Keyframe map[string]string

// AnimOptions configures a WAAPI animation started via Animate.
type AnimOptions struct {
	// Duration is the animation length. Zero or negative defaults to 0ms.
	Duration time.Duration
	// Easing is the CSS timing function (e.g. "ease-out", "cubic-bezier(...)").
	Easing string
	// Fill is the WAAPI fill mode ("none", "forwards", "backwards", "both").
	Fill string
	// Composite is the WAAPI composite operation ("replace", "add", "accumulate").
	Composite string
	// Delay is the wait before the animation starts. The element keeps its own
	// style meanwhile, unless Fill is "backwards" or "both": then it shows the
	// first keyframe. Zero or negative starts at once.
	Delay time.Duration
}

type subscriber struct {
	id       uint64
	fn       func(dtMs float64) (keepAlive bool)
	canceled bool
}
