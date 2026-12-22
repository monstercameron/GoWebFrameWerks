package h

import (
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// EventOption configures DOM event listener behavior.
type EventOption interface {
	applyEvent(*eventConfig)
}

type eventOptionFn func(*eventConfig)

func (f eventOptionFn) applyEvent(c *eventConfig) { f(c) }

type eventConfig struct {
	prevent      bool
	allowDefault bool
	stop         bool
	passive      bool
	capture      bool
	debounce     time.Duration
	throttle     time.Duration
	leadingOnly  bool
	skipEditable bool
}

// Prevent calls preventDefault() synchronously in the native event tick.
func Prevent() EventOption {
	return eventOptionFn(func(c *eventConfig) { c.prevent = true })
}

// AllowDefault opts out of default preventDefault() behavior on event handlers.
func AllowDefault() EventOption {
	return eventOptionFn(func(c *eventConfig) { c.allowDefault = true })
}

// Stop calls stopPropagation() synchronously in the native event tick.
func Stop() EventOption {
	return eventOptionFn(func(c *eventConfig) { c.stop = true })
}

// SkipEditable makes Shortcut ignore keydown events whose target is editable
// (an input, textarea, select, or a node inside a contenteditable host). An
// ignored event is neither prevented, nor stopped, nor passed to the handler,
// so the key still reaches the field. It has no effect on other handlers.
func SkipEditable() EventOption {
	return eventOptionFn(func(c *eventConfig) { c.skipEditable = true })
}

// Debounce delays invoking fn until d has elapsed since the last event. On
// native builds a delayed Shortcut handler runs on a timer goroutine, not the
// goroutine that delivered the event, so state it shares must be synchronised
// (signals already are).
func Debounce(d time.Duration) EventOption {
	return eventOptionFn(func(c *eventConfig) { c.debounce = d })
}

// Throttle limits invoking fn to at most once per d interval.
func Throttle(d time.Duration) EventOption {
	return eventOptionFn(func(c *eventConfig) { c.throttle = d })
}

// ThrottleLeadingOnly invokes the handler immediately, then drops activations
// until d has elapsed. Unlike Throttle, it never schedules a trailing call.
func ThrottleLeadingOnly(d time.Duration) EventOption {
	return eventOptionFn(func(c *eventConfig) {
		c.throttle = d
		c.leadingOnly = true
	})
}

// Passive marks the event listener as passive.
func Passive() EventOption {
	return eventOptionFn(func(c *eventConfig) { c.passive = true })
}

// Capture attaches the event listener in the capture phase.
func Capture() EventOption {
	return eventOptionFn(func(c *eventConfig) { c.capture = true })
}

func buildEventHandler(name string, fn func(Event), defaultPrevent bool, opts []EventOption) Item {
	if fn == nil || name == "" {
		return nil
	}
	cfg := eventConfig{prevent: defaultPrevent}
	for _, opt := range opts {
		if opt != nil {
			opt.applyEvent(&cfg)
		}
	}
	return view.EventHandler{
		Event: name,
		Fn: func(d view.EventData) {
			fn(Event{data: d})
		},
		Prevent:     cfg.prevent && !cfg.allowDefault,
		Stop:        cfg.stop,
		Passive:     cfg.passive,
		Capture:     cfg.capture,
		Debounce:    cfg.debounce,
		Throttle:    cfg.throttle,
		LeadingOnly: cfg.leadingOnly,
	}
}
