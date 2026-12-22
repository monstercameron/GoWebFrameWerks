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
	exitDur     time.Duration
	exitEasing  string
	delay       time.Duration
	exitDelay   time.Duration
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

// WithExitDuration sets the exit animation duration of a transition preset,
// leaving the enter duration to WithDuration. A non-positive d is ignored, and
// the exit then uses the enter duration.
func WithExitDuration(d time.Duration) PresetOption {
	return func(c *presetConfig) {
		if c != nil && d > 0 {
			c.exitDur = d
		}
	}
}

// WithExitEasing sets the CSS easing curve of the exit animation of a
// transition preset, leaving the enter easing to WithEasing. An empty e is
// ignored, and the exit then uses the enter easing.
func WithExitEasing(e string) PresetOption {
	return func(c *presetConfig) {
		if c != nil && e != "" {
			c.exitEasing = e
		}
	}
}

// WithDelay sets the wait before the enter animation of a transition preset, for
// example to start list items one after the other. A non-positive d is ignored.
func WithDelay(d time.Duration) PresetOption {
	return func(c *presetConfig) {
		if c != nil && d > 0 {
			c.delay = d
		}
	}
}

// WithExitDelay sets the wait before the exit animation of a transition preset.
// A non-positive d is ignored, and the exit then starts at once.
func WithExitDelay(d time.Duration) PresetOption {
	return func(c *presetConfig) {
		if c != nil && d > 0 {
			c.exitDelay = d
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
		Duration:     cfg.duration,
		Easing:       cfg.easing,
		ExitDuration: cfg.exitDur,
		ExitEasing:   cfg.exitEasing,
		Delay:        cfg.delay,
		ExitDelay:    cfg.exitDelay,
	}
}

// Slide returns a Strict-CSP WAAPI opacity + translate transition preset moving
// in dir. It animates the CSS translate property, which composes with the
// element's transform and its left/top placement (for example a
// PositionOverlay popup) instead of replacing them.
func Slide(dir SlideDirection, opts ...PresetOption) Transition {
	cfg := resolvePresetConfig(opts)
	dist := strconv.Itoa(cfg.distance)

	var fromTransform, toTransform string
	switch dir {
	case SlideDown:
		fromTransform = "0px -" + dist + "px"
		toTransform = "0px 0px"
	case SlideLeft:
		fromTransform = dist + "px 0px"
		toTransform = "0px 0px"
	case SlideRight:
		fromTransform = "-" + dist + "px 0px"
		toTransform = "0px 0px"
	default: // SlideUp
		fromTransform = "0px " + dist + "px"
		toTransform = "0px 0px"
	}

	return Transition{
		Enter: []Keyframe{
			{"opacity": "0", "translate": fromTransform},
			{"opacity": "1", "translate": toTransform},
		},
		Exit: []Keyframe{
			{"opacity": "1", "translate": toTransform},
			{"opacity": "0", "translate": fromTransform},
		},
		Duration:     cfg.duration,
		Easing:       cfg.easing,
		ExitDuration: cfg.exitDur,
		ExitEasing:   cfg.exitEasing,
		Delay:        cfg.delay,
		ExitDelay:    cfg.exitDelay,
	}
}

// Scale returns a Strict-CSP WAAPI opacity + subtle scale transition preset. It
// animates the CSS scale property, which composes with the element's transform
// and its left/top placement (for example a PositionOverlay popup) instead of
// replacing them.
func Scale(opts ...PresetOption) Transition {
	cfg := resolvePresetConfig(opts)
	return Transition{
		Enter: []Keyframe{
			{"opacity": "0", "scale": "0.95"},
			{"opacity": "1", "scale": "1"},
		},
		Exit: []Keyframe{
			{"opacity": "1", "scale": "1"},
			{"opacity": "0", "scale": "0.95"},
		},
		Duration:     cfg.duration,
		Easing:       cfg.easing,
		ExitDuration: cfg.exitDur,
		ExitEasing:   cfg.exitEasing,
		Delay:        cfg.delay,
		ExitDelay:    cfg.exitDelay,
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
		Duration:     cfg.duration,
		Easing:       cfg.easing,
		ExitDuration: cfg.exitDur,
		ExitEasing:   cfg.exitEasing,
		Delay:        cfg.delay,
		ExitDelay:    cfg.exitDelay,
	}
}

// If declaratively mounts render(ctx) with enter/exit transition tr whenever
// when(t) is true, built directly on top of Presence so mid-exit reversal,
// inert/aria-hidden exit semantics, and ReducedMotion are handled automatically.
// The Slide and Scale presets compose with the element's own transform, and a
// finished enter animation is released; see Presence.
func If(when rx.Getter[bool], tr Transition, render func(ctx context.Context) h.Node) h.Node {
	if when == nil || render == nil {
		return h.None()
	}
	return Presence(when, tr, func(ctx context.Context, _ rx.Read[Phase]) h.Node {
		return render(ctx)
	})
}

// IfInOut declaratively mounts render(ctx) using enter.Enter for mounting and
// exit.Exit for unmounting in a single Presence call.
//
// Each direction keeps its own timing. The enter animation uses enter's
// Duration and Easing, falling back to exit's when enter sets none. The exit
// animation uses exit's exit timing (ExitDuration and ExitEasing, else
// Duration and Easing), falling back to enter's exit timing and then to
// enter's enter timing when exit sets none. A transition that sets only one
// timing therefore applies it to both directions, as before.
// Delays do not fall back: the enter animation waits for enter's Delay, and the
// exit animation for exit's ExitDelay, or its Delay when that is not set.
func IfInOut(when rx.Getter[bool], enter Transition, exit Transition, render func(ctx context.Context) h.Node) h.Node {
	if when == nil || render == nil {
		return h.None()
	}
	combined := combineInOut(enter, exit)
	return Presence(when, combined, func(ctx context.Context, _ rx.Read[Phase]) h.Node {
		return render(ctx)
	})
}

// combineInOut builds the single Transition IfInOut hands to Presence.
func combineInOut(enter, exit Transition) Transition {
	in := enter.enterTiming()
	if in.duration <= 0 {
		in.duration = exit.enterTiming().duration
	}
	if in.easing == "" {
		in.easing = exit.enterTiming().easing
	}
	out := exit.exitTiming()
	if out.delay <= 0 {
		out.delay = exit.Delay
	}
	if out.duration <= 0 {
		out.duration = enter.exitTiming().duration
	}
	if out.easing == "" {
		out.easing = enter.exitTiming().easing
	}
	return Transition{
		Enter:        enter.Enter,
		Exit:         exit.Exit,
		Duration:     in.duration,
		Easing:       in.easing,
		ExitDuration: out.duration,
		ExitEasing:   out.easing,
		Delay:        in.delay,
		ExitDelay:    out.delay,
	}
}
