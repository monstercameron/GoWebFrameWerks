package a11y

import (
	"context"
	"math"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func formatNumber(v float64) string {
	if v == 0 {
		return "0"
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// SliderOptions configures a headless WAI-ARIA APG Slider controller.
type SliderOptions struct {
	Min         float64
	Max         float64
	Step        float64
	Value       float64
	Orientation Orientation
	Label       string
	OnChange    func(value float64)
}

// Slider manages headless WAI-ARIA APG slider state, value clamping/stepping,
// and keyboard navigation (Arrow keys, PageUp/PageDown, Home/End).
type Slider struct {
	id          string
	min         float64
	max         float64
	step        float64
	orientation Orientation
	label       string
	value       *rx.Signal[float64]
	onChange    func(value float64)
}

// NewSlider creates a new headless Slider controller with deterministic ID
// derived from ctx via UseID.
func NewSlider(ctx context.Context, opts SliderOptions) *Slider {
	minVal := opts.Min
	maxVal := opts.Max
	if minVal == 0 && maxVal == 0 {
		maxVal = 100
	}
	if maxVal < minVal {
		maxVal = minVal
	}
	step := opts.Step
	if step <= 0 {
		step = 1
	}
	s := &Slider{
		id:          UseID(ctx, "slider"),
		min:         minVal,
		max:         maxVal,
		step:        step,
		orientation: opts.Orientation,
		label:       opts.Label,
		onChange:    opts.OnChange,
	}
	s.value = rx.New(s.clamp(opts.Value))
	return s
}

func (s *Slider) clamp(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, -1) {
		if s.min == 0 {
			return 0
		}
		return s.min
	}
	if math.IsInf(v, 1) {
		if s.max == 0 {
			return 0
		}
		return s.max
	}
	if s.step > 0 && s.max > s.min {
		snapped := math.Round((v-s.min)/s.step)*s.step + s.min
		// Avoid tiny IEEE-754 drift (e.g. 0.30000000000000004) when snapping.
		v = math.Round(snapped*1e9) / 1e9
	}
	if v < s.min {
		v = s.min
	}
	if v > s.max {
		v = s.max
	}
	if v == 0 {
		return 0
	}
	return v
}

// ID returns the deterministic slider element ID.
func (s *Slider) ID() string { return s.id }

// ValueSignal returns the reactive slider value signal.
func (s *Slider) ValueSignal() *rx.Signal[float64] { return s.value }

// Value returns the current value and subscribes the track to its changes. ValueSignal returns the writable signal.
func (s *Slider) Value(t *rx.Track) float64 {
	return s.ValueSignal().Get(t)
}

// SetValue clamps and updates the slider value.
func (s *Slider) SetValue(v float64) {
	next := s.clamp(v)
	if next == s.value.Peek() {
		return
	}
	s.value.Set(next)
	if s.onChange != nil {
		s.onChange(next)
	}
}

// Percent returns the current value as a percentage in [0, 100].
func (s *Slider) Percent(t *rx.Track) float64 {
	span := s.max - s.min
	if span <= 0 {
		return 0
	}
	pct := (s.value.Get(t) - s.min) / span * 100
	return clampFloat(pct, 0, 100)
}

// HandleKeyDown processes WAI-ARIA slider keyboard navigation and reports
// whether the key was handled.
func (s *Slider) HandleKeyDown(key string) bool {
	cur := s.value.Peek()
	switch key {
	case "ArrowRight", "ArrowUp":
		s.SetValue(cur + s.step)
		return true
	case "ArrowLeft", "ArrowDown":
		s.SetValue(cur - s.step)
		return true
	case "PageUp":
		s.SetValue(cur + s.step*10)
		return true
	case "PageDown":
		s.SetValue(cur - s.step*10)
		return true
	case "Home":
		s.SetValue(s.min)
		return true
	case "End":
		s.SetValue(s.max)
		return true
	default:
		return false
	}
}

// Thumb returns a single composable h.Item with role="slider", ARIA bounds,
// reactive aria-valuenow, and keyboard handlers for the slider thumb element.
func (s *Slider) Thumb() h.Item {
	items := make([]h.Item, 0, 9)
	items = append(items,
		h.ID(s.id),
		h.Role("slider"),
		h.TabIndex(0),
		h.Aria("orientation", s.orientation.String()),
		h.Aria("valuemin", formatNumber(s.min)),
		h.Aria("valuemax", formatNumber(s.max)),
		h.BindAttr("aria-valuenow", func(t *rx.Track) string {
			return formatNumber(s.value.Get(t))
		}),
		h.OnKeyDown(func(e h.Event) {
			if hasKeyModifier(e) {
				return
			}
			if s.HandleKeyDown(e.Key()) {
				e.PreventDefault()
			}
		}),
	)
	if s.label != "" {
		items = append(items, h.Aria("label", s.label))
	}
	return h.Group(items...)
}
