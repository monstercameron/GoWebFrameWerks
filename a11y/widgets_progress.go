package a11y

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// ProgressOptions configures a headless WAI-ARIA ProgressBar controller.
type ProgressOptions struct {
	Min           float64
	Max           float64
	Value         float64
	Indeterminate bool
	Label         string
}

// ProgressBar manages headless WAI-ARIA progressbar state and attributes.
type ProgressBar struct {
	id            string
	min           float64
	max           float64
	label         string
	value         *rx.Signal[float64]
	indeterminate *rx.Signal[bool]
}

// NewProgressBar creates a new headless ProgressBar controller with a
// deterministic ID derived from ctx via UseID.
func NewProgressBar(ctx context.Context, opts ProgressOptions) *ProgressBar {
	minVal := opts.Min
	maxVal := opts.Max
	if minVal == 0 && maxVal == 0 {
		maxVal = 100
	}
	if maxVal < minVal {
		maxVal = minVal
	}
	return &ProgressBar{
		id:            UseID(ctx, "progress"),
		min:           minVal,
		max:           maxVal,
		label:         opts.Label,
		value:         rx.New(clampFloat(opts.Value, minVal, maxVal)),
		indeterminate: rx.New(opts.Indeterminate),
	}
}

// ID returns the deterministic progressbar element ID.
func (p *ProgressBar) ID() string { return p.id }

// ValueSignal returns the reactive progress value signal.
func (p *ProgressBar) ValueSignal() *rx.Signal[float64] { return p.value }

// Value returns the current value and subscribes the track to its changes. ValueSignal returns the writable signal.
func (p *ProgressBar) Value(t *rx.Track) float64 {
	return p.ValueSignal().Get(t)
}

// IndeterminateSignal returns the reactive indeterminate-mode signal.
func (p *ProgressBar) IndeterminateSignal() *rx.Signal[bool] { return p.indeterminate }

// IsIndeterminate reports whether indeterminate is set and subscribes the track to its changes. IndeterminateSignal returns the writable signal.
func (p *ProgressBar) IsIndeterminate(t *rx.Track) bool {
	return p.IndeterminateSignal().Get(t)
}

// Percent returns progress in [0, 100], or 0 when indeterminate or degenerate.
func (p *ProgressBar) Percent(t *rx.Track) float64 {
	if p.indeterminate.Get(t) {
		return 0
	}
	span := p.max - p.min
	if span <= 0 {
		return 0
	}
	return clampFloat((p.value.Get(t)-p.min)/span*100, 0, 100)
}

// Bar returns a single composable h.Item with role="progressbar" and reactive
// aria-valuenow (omitted while indeterminate).
func (p *ProgressBar) Bar() h.Item {
	items := make([]h.Item, 0, 6)
	items = append(items,
		h.ID(p.id),
		h.Role("progressbar"),
		h.Aria("valuemin", formatNumber(p.min)),
		h.Aria("valuemax", formatNumber(p.max)),
		h.BindAttr("aria-valuenow", func(t *rx.Track) string {
			if p.indeterminate.Get(t) {
				return ""
			}
			return formatNumber(clampFloat(p.value.Get(t), p.min, p.max))
		}),
	)
	if p.label != "" {
		items = append(items, h.Aria("label", p.label))
	}
	return h.Group(items...)
}
