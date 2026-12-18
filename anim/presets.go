package anim

import (
	"context"
	"strconv"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const (
	defaultPresetDuration = 200 * time.Millisecond
	defaultPresetEasing   = "cubic-bezier(0.2, 0, 0, 1)"
	defaultSlideDistance  = 16
	defaultCollapseHeight = "1000px"
)

// SlideDirection specifies the direction content moves when entering with Slide.
type SlideDirection uint8

const (
	// SlideUp slides content upward into place on enter.
	SlideUp SlideDirection = iota
	// SlideDown slides content downward into place on enter.
	SlideDown
	// SlideLeft slides content leftward into place on enter.
	SlideLeft
	// SlideRight slides content rightward into place on enter.
	SlideRight
)

type presetConfig struct {
	duration    time.Duration
	easing      string
	distance    int
	distanceSet bool
}

// PresetOption configures Fade, Slide, Scale, and Collapse presets.
type PresetOption func(*presetConfig)

// WithDuration sets the animation duration for a transition preset.
func WithDuration(d time.Duration) PresetOption {
	return func(c *presetConfig) {
		if c != nil && d > 0 {
			c.duration = d
		}
	}
}

// WithEasing sets the CSS easing curve for a transition preset.
func WithEasing(e string) PresetOption {
	return func(c *presetConfig) {
		if c != nil && e != "" {
			c.easing = e
		}
	}
}

// WithDistance sets the pixel travel distance for Slide or max height in pixels
// for Collapse.
func WithDistance(px int) PresetOption {
	return func(c *presetConfig) {
		if c != nil && px >= 0 {
			c.distance = px
			c.distanceSet = true
		}
	}
}

func resolvePresetConfig(opts []PresetOption) presetConfig {
	cfg := presetConfig{
		duration: defaultPresetDuration,
		easing:   defaultPresetEasing,
		distance: defaultSlideDistance,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return cfg
}

// Fade returns a Strict-CSP WAAPI opacity transition preset.
func Fade(opts ...PresetOption) Transition {
	cfg := resolvePresetConfig(opts)
	return Transition{
		Enter: []Keyframe{
			{"opacity": "0"},
			{"opacity": "1"},
		},
		Exit: []Keyframe{
			{"opacity": "1"},
			{"opacity": "0"},
		},
		Duration: cfg.duration,
		Easing:   cfg.easing,
	}
}

// Slide returns a Strict-CSP WAAPI opacity + translate transition preset moving
// in dir.
func Slide(dir SlideDirection, opts ...PresetOption) Transition {
	cfg := resolvePresetConfig(opts)
	dist := strconv.Itoa(cfg.distance)

	var fromTransform, toTransform string
	switch dir {
	case SlideDown:
		fromTransform = "translateY(-" + dist + "px)"
		toTransform = "translateY(0px)"
	case SlideLeft:
		fromTransform = "translateX(" + dist + "px)"
		toTransform = "translateX(0px)"
	case SlideRight:
		fromTransform = "translateX(-" + dist + "px)"
		toTransform = "translateX(0px)"
	default: // SlideUp
		fromTransform = "translateY(" + dist + "px)"
		toTransform = "translateY(0px)"
	}

	return Transition{
		Enter: []Keyframe{
			{"opacity": "0", "transform": fromTransform},
			{"opacity": "1", "transform": toTransform},
		},
		Exit: []Keyframe{
			{"opacity": "1", "transform": toTransform},
			{"opacity": "0", "transform": fromTransform},
		},
		Duration: cfg.duration,
		Easing:   cfg.easing,
	}
}

// Scale returns a Strict-CSP WAAPI opacity + subtle scale transition preset.
func Scale(opts ...PresetOption) Transition {
	cfg := resolvePresetConfig(opts)
	return Transition{
		Enter: []Keyframe{
			{"opacity": "0", "transform": "scale(0.95)"},
			{"opacity": "1", "transform": "scale(1)"},
		},
		Exit: []Keyframe{
			{"opacity": "1", "transform": "scale(1)"},
			{"opacity": "0", "transform": "scale(0.95)"},
		},
		Duration: cfg.duration,
		Easing:   cfg.easing,
	}
}

// Collapse returns a Strict-CSP WAAPI opacity + maxHeight accordion transition
// preset. When WithDistance(px) is supplied with px > 0, that value is used as
// the expanded maxHeight.
func Collapse(opts ...PresetOption) Transition {
	cfg := resolvePresetConfig(opts)
	maxH := defaultCollapseHeight
	if cfg.distanceSet && cfg.distance > 0 {
		maxH = strconv.Itoa(cfg.distance) + "px"
	}
	return Transition{
		Enter: []Keyframe{
			{"opacity": "0", "maxHeight": "0px", "overflow": "hidden"},
			{"opacity": "1", "maxHeight": maxH, "overflow": "hidden"},
		},
		Exit: []Keyframe{
			{"opacity": "1", "maxHeight": maxH, "overflow": "hidden"},
			{"opacity": "0", "maxHeight": "0px", "overflow": "hidden"},
		},
		Duration: cfg.duration,
		Easing:   cfg.easing,
	}
}

// If declaratively mounts render(ctx) with enter/exit transition tr whenever
// when(t) is true, built directly on top of Presence so mid-exit reversal,
// inert/aria-hidden exit semantics, and ReducedMotion are handled automatically.
func If(when rx.Getter[bool], tr Transition, render func(ctx context.Context) h.Node) h.Node {
	if when == nil || render == nil {
		return h.None()
	}
	return Presence(when, tr, func(ctx context.Context, _ rx.Read[Phase]) h.Node {
		return render(ctx)
	})
}

// IfInOut declaratively mounts render(ctx) using enter.Enter for mounting and
// exit.Exit for unmounting in a single Presence call. Duration and Easing are
// taken from enter when set, falling back to exit.
func IfInOut(when rx.Getter[bool], enter Transition, exit Transition, render func(ctx context.Context) h.Node) h.Node {
	if when == nil || render == nil {
		return h.None()
	}
	dur := enter.Duration
	if dur <= 0 {
		dur = exit.Duration
	}
	easing := enter.Easing
	if easing == "" {
		easing = exit.Easing
	}
	combined := Transition{
		Enter:    enter.Enter,
		Exit:     exit.Exit,
		Duration: dur,
		Easing:   easing,
	}
	return Presence(when, combined, func(ctx context.Context, _ rx.Read[Phase]) h.Node {
		return render(ctx)
	})
}
