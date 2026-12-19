package app

import (
	"context"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/monstercameron/GoWebFrameWerks/h"
)

const (
	// IslandAttrName is the HTML attribute identifying an island root element.
	IslandAttrName = "data-fw-island"
	// IslandAttrTrigger is the HTML attribute specifying the hydration trigger mode.
	IslandAttrTrigger = "data-fw-island-trigger"
	// IslandAttrProps is the HTML attribute carrying serialized island props.
	IslandAttrProps = "data-fw-island-props"

	// MaxIslandNameLength caps island identifier lengths.
	MaxIslandNameLength = 128
	// MaxIslandPropsBytes caps serialized island props payloads at 64 KiB.
	MaxIslandPropsBytes = 64 * 1024
)

// IslandTrigger controls when a server-rendered island is hydrated on the client.
type IslandTrigger string

const (
	// IslandLoad hydrates immediately when MountIslands runs after Wasm boots.
	IslandLoad IslandTrigger = "load"
	// IslandVisible hydrates lazily via IntersectionObserver when scrolled into view.
	IslandVisible IslandTrigger = "visible"
	// IslandIdle hydrates during browser idle time via requestIdleCallback (or a short timeout fallback).
	IslandIdle IslandTrigger = "idle"
	// IslandInteraction hydrates on the first pointerdown, focusin, keydown, or click inside the island.
	IslandInteraction IslandTrigger = "interaction"
)

func normalizeIslandTrigger(trigger IslandTrigger) IslandTrigger {
	switch IslandTrigger(strings.ToLower(strings.TrimSpace(string(trigger)))) {
	case IslandLoad, "":
		return IslandLoad
	case IslandVisible:
		return IslandVisible
	case IslandIdle:
		return IslandIdle
	case IslandInteraction:
		return IslandInteraction
	default:
		return IslandLoad
	}
}

// IsValidIslandName reports whether name is non-empty, within MaxIslandNameLength,
// and consists solely of ASCII alphanumeric characters, '-', '_', or '.'.
func IsValidIslandName(name string) bool {
	if len(name) == 0 || len(name) > MaxIslandNameLength {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' {
			continue
		}
		return false
	}
	return true
}

func capIslandProps(props string) string {
	if len(props) <= MaxIslandPropsBytes {
		return props
	}
	n := MaxIslandPropsBytes
	for n > 0 && !utf8.RuneStart(props[n]) {
		n--
	}
	return props[:n]
}

// IslandRegistry maps island names to client-side mount functions for partial hydration.
type IslandRegistry struct {
	mu     sync.RWMutex
	mounts map[string]func(ctx context.Context, props string) h.Node
}

// NewIslandRegistry creates an empty IslandRegistry.
func NewIslandRegistry() *IslandRegistry {
	return &IslandRegistry{
		mounts: make(map[string]func(ctx context.Context, props string) h.Node),
	}
}

// Register associates name with mount. Invalid island names or nil mount functions are ignored.
func (r *IslandRegistry) Register(name string, mount func(ctx context.Context, props string) h.Node) {
	if r == nil || mount == nil || !IsValidIslandName(name) {
		return
	}
	r.mu.Lock()
	if r.mounts == nil {
		r.mounts = make(map[string]func(ctx context.Context, props string) h.Node)
	}
	r.mounts[name] = mount
	r.mu.Unlock()
}

// Has reports whether an island mount function is registered for name.
func (r *IslandRegistry) Has(name string) bool {
	if r == nil || !IsValidIslandName(name) {
		return false
	}
	r.mu.RLock()
	_, ok := r.mounts[name]
	r.mu.RUnlock()
	return ok
}

// Lookup returns the registered mount function for name, if present.
func (r *IslandRegistry) Lookup(name string) (func(ctx context.Context, props string) h.Node, bool) {
	if r == nil || !IsValidIslandName(name) {
		return nil, false
	}
	r.mu.RLock()
	fn, ok := r.mounts[name]
	r.mu.RUnlock()
	return fn, ok
}

// Names returns a sorted slice of all registered island names.
func (r *IslandRegistry) Names() []string {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	names := make([]string, 0, len(r.mounts))
	for name := range r.mounts {
		names = append(names, name)
	}
	r.mu.RUnlock()
	slices.Sort(names)
	return names
}

// Island wraps ssrContent in a Strict-CSP-safe island root boundary element:
//
//	<div data-fw-island="<name>" data-fw-island-trigger="<trigger>" data-fw-island-props="<props>">
//
// Static pages outside Island boundaries emit plain SSR HTML with zero Wasm work.
// If name fails IsValidIslandName, Island omits the island attributes and returns
// ssrContent (or h.None() if nil) without panicking. Props exceeding MaxIslandPropsBytes
// are truncated cleanly at a UTF-8 boundary.
func Island(name string, trigger IslandTrigger, props string, ssrContent h.Node) h.Node {
	if ssrContent == nil {
		ssrContent = h.None()
	}
	if !IsValidIslandName(name) {
		return ssrContent
	}
	trig := normalizeIslandTrigger(trigger)
	cappedProps := capIslandProps(props)
	return h.Div(
		h.Data("fw-island", name),
		h.Data("fw-island-trigger", string(trig)),
		h.Data("fw-island-props", cappedProps),
		ssrContent,
	)
}
