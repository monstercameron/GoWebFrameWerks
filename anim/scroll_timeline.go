package anim

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// EasingFunc maps normalized progress t (typically in [0, 1]) to an eased value.
type EasingFunc func(t float64) float64

// EaseLinear is the identity easing curve.
func EaseLinear(t float64) float64 { return t }

// EaseInQuad accelerates quadratically from zero velocity.
func EaseInQuad(t float64) float64 { return t * t }

// EaseOutQuad decelerates quadratically to zero velocity.
func EaseOutQuad(t float64) float64 {
	u := 1 - t
	return 1 - u*u
}

// EaseInOutQuad accelerates then decelerates quadratically.
func EaseInOutQuad(t float64) float64 {
	if t < 0.5 {
		return 2 * t * t
	}
	u := -2*t + 2
	return 1 - (u*u)/2
}

// EaseInCubic accelerates cubically from zero velocity.
func EaseInCubic(t float64) float64 { return t * t * t }

// EaseOutCubic decelerates cubically to zero velocity.
func EaseOutCubic(t float64) float64 {
	u := 1 - t
	return 1 - u*u*u
}

// EaseInOutCubic accelerates then decelerates cubically.
func EaseInOutCubic(t float64) float64 {
	if t < 0.5 {
		return 4 * t * t * t
	}
	u := -2*t + 2
	return 1 - (u*u*u)/2
}

// ScrollTimelineConfig configures a scroll-driven animation timeline mapping
// scroll position in pixels [StartPx, EndPx] to normalized progress.
type ScrollTimelineConfig struct {
	StartPx float64
	EndPx   float64
	Clamp   bool
	Ease    EasingFunc
}

// DefaultScrollTimelineConfig returns a ScrollTimelineConfig for [startPx, endPx]
// with Clamp enabled by default.
func DefaultScrollTimelineConfig(startPx, endPx float64) ScrollTimelineConfig {
	return ScrollTimelineConfig{
		StartPx: startPx,
		EndPx:   endPx,
		Clamp:   true,
	}
}

// ScrollStop defines a keyframe value at a normalized timeline offset.
// Optional Ease applies an easing curve to the segment starting at this stop.
type ScrollStop struct {
	Offset float64
	Value  float64
	Ease   EasingFunc
}

// ScrollTimeline derives reactive animation progress and interpolated outputs
// from a scroll position getter.
type ScrollTimeline struct {
	cfg         ScrollTimelineConfig
	progressGet rx.Getter[float64]
}

// NewScrollTimeline creates a ScrollTimeline driven by scrollPos under ctx.
func NewScrollTimeline(ctx context.Context, scrollPos rx.Getter[float64], cfg ScrollTimelineConfig) *ScrollTimeline {
	st := &ScrollTimeline{
		cfg: cfg,
	}

	compute := func(t *rx.Track) float64 {
		pos := 0.0
		if scrollPos != nil {
			pos = scrollPos(t)
		}
		return st.evalProgress(pos)
	}

	if hasActiveOwner(ctx) {
		memo := rx.NewMemo(ctx, compute)
		st.progressGet = memo.Get
	} else {
		st.progressGet = compute
	}

	return st
}

func hasActiveOwner(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	o, ok := rx.OwnerFromContext(ctx)
	return ok && o != nil && !o.Disposed()
}

func (st *ScrollTimeline) evalProgress(pos float64) float64 {
	if !isFinite(pos) || !isFinite(st.cfg.StartPx) || !isFinite(st.cfg.EndPx) {
		return 0
	}

	var raw float64
	span := st.cfg.EndPx - st.cfg.StartPx
	if !isFinite(span) || span <= 0 {
		if pos > st.cfg.StartPx {
			raw = 1
		} else {
			raw = 0
		}
	} else {
		raw = (pos - st.cfg.StartPx) / span
		if !isFinite(raw) {
			return 0
		}
		if st.cfg.Clamp {
			raw = clampFloat(raw, 0, 1)
		}
	}

	if st.cfg.Ease != nil {
		eased := st.cfg.Ease(raw)
		if isFinite(eased) {
			raw = eased
		} else {
			return 0
		}
	}

	return raw
}

// Progress returns a reactive getter for the eased timeline progress.
func (st *ScrollTimeline) Progress() rx.Getter[float64] {
	if st == nil || st.progressGet == nil {
		return func(_ *rx.Track) float64 { return 0 }
	}
	return st.progressGet
}

// Range returns a reactive getter interpolating linearly between from and to
// using the timeline's eased progress: from + (to-from)*progress.
func (st *ScrollTimeline) Range(ctx context.Context, from, to float64) rx.Getter[float64] {
	if st == nil || !isFinite(from) || !isFinite(to) {
		return func(_ *rx.Track) float64 { return 0 }
	}
	progress := st.Progress()
	delta := to - from
	compute := func(t *rx.Track) float64 {
		p := progress(t)
		if !isFinite(p) {
			return from
		}
		v := from + delta*p
		if !isFinite(v) {
			return from
		}
		return v
	}

	if hasActiveOwner(ctx) {
		return rx.NewMemo(ctx, compute).Get
	}
	return compute
}

// Keyframes returns a reactive getter performing piecewise linear or eased
// interpolation across stops sorted by Offset ascending. Non-finite stops are
// ignored.
func (st *ScrollTimeline) Keyframes(ctx context.Context, stops []ScrollStop) rx.Getter[float64] {
	if st == nil || len(stops) == 0 {
		return func(_ *rx.Track) float64 { return 0 }
	}

	sorted := sanitizeAndSortStops(stops)
	if len(sorted) == 0 {
		return func(_ *rx.Track) float64 { return 0 }
	}
	if len(sorted) == 1 {
		v := sorted[0].Value
		return func(_ *rx.Track) float64 { return v }
	}

	progress := st.Progress()
	compute := func(t *rx.Track) float64 {
		p := progress(t)
		return evalKeyframes(p, sorted)
	}

	if hasActiveOwner(ctx) {
		return rx.NewMemo(ctx, compute).Get
	}
	return compute
}

// sanitizeAndSortStops copies finite stops and stably sorts them by Offset
// ascending using insertion sort (zero reflection / zero extra stdlib deps).
func sanitizeAndSortStops(stops []ScrollStop) []ScrollStop {
	out := make([]ScrollStop, 0, len(stops))
	for _, s := range stops {
		if isFinite(s.Offset) && isFinite(s.Value) {
			out = append(out, s)
		}
	}
	for i := 1; i < len(out); i++ {
		cur := out[i]
		j := i - 1
		for j >= 0 && out[j].Offset > cur.Offset {
			out[j+1] = out[j]
			j--
		}
		out[j+1] = cur
	}
	return out
}

func evalKeyframes(p float64, sorted []ScrollStop) float64 {
	if !isFinite(p) || p <= sorted[0].Offset {
		return sorted[0].Value
	}
	last := len(sorted) - 1
	if p >= sorted[last].Offset {
		return sorted[last].Value
	}

	// Find the segment [sorted[i], sorted[i+1]] enclosing p.
	for i := 0; i < last; i++ {
		a := sorted[i]
		b := sorted[i+1]
		if p <= b.Offset {
			span := b.Offset - a.Offset
			if span <= 0 {
				return b.Value
			}
			localT := (p - a.Offset) / span
			if a.Ease != nil {
				eased := a.Ease(localT)
				if isFinite(eased) {
					localT = eased
				}
			}
			v := a.Value + (b.Value-a.Value)*localT
			if !isFinite(v) {
				return a.Value
			}
			return v
		}
	}

	return sorted[last].Value
}
