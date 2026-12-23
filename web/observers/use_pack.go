package observers

import (
	"context"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const defaultIdleTimeout = time.Minute

// DefaultBreakpoints defines Tailwind-compatible responsive min-width breakpoints in pixels.
var DefaultBreakpoints = map[string]int{
	"sm":  640,
	"md":  768,
	"lg":  1024,
	"xl":  1280,
	"2xl": 1536,
}

// MatchMedia returns a getter tracking the CSS media query string.
// On js/wasm it binds window.matchMedia(query) with a change listener and cleans up
// automatically on owner disposal or context cancellation. On native targets it is
// mockable via WithMocks and Mocks.SetMediaQuery.
func MatchMedia(ctx context.Context, query string) rx.Getter[bool] {
	return MediaQuery(ctx, query)
}

// ElementSize returns a getter tracking an element's content-box dimensions. It
// is ObserveResize by another name and accepts the same values.
func ElementSize(ctx context.Context, el any) rx.Getter[SizeEntry] {
	return ObserveResize(ctx, el)
}

type breakpointEntry struct {
	name string
	px   int
}

// BreakpointSet provides reactive media-query checks for a named set of min-width breakpoints.
type BreakpointSet struct {
	ctx     context.Context
	mu      sync.Mutex
	defs    map[string]int
	ordered []breakpointEntry // ascending by px, deterministic tie-break by name
	atLeast map[string]rx.Getter[bool]
	below   map[string]rx.Getter[bool]
}

// Breakpoints builds a reactive BreakpointSet from defs (min-width pixels per name).
// Passing nil uses DefaultBreakpoints.
func Breakpoints(ctx context.Context, defs map[string]int) *BreakpointSet {
	src := defs
	if src == nil {
		src = DefaultBreakpoints
	}
	cp := make(map[string]int, len(src))
	ordered := make([]breakpointEntry, 0, len(src))
	for name, px := range src {
		cp[name] = px
		ordered = append(ordered, breakpointEntry{name: name, px: px})
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].px != ordered[j].px {
			return ordered[i].px < ordered[j].px
		}
		return ordered[i].name < ordered[j].name
	})
	return &BreakpointSet{
		ctx:     ctx,
		defs:    cp,
		ordered: ordered,
		atLeast: make(map[string]rx.Getter[bool], len(cp)),
		below:   make(map[string]rx.Getter[bool], len(cp)),
	}
}

// IsAtLeast reports whether "(min-width: Npx)" matches for the named
// breakpoint. It reports false when name is not defined.
func (b *BreakpointSet) IsAtLeast(t *rx.Track, name string) bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	if sig, ok := b.atLeast[name]; ok {
		b.mu.Unlock()
		return sig(t)
	}
	px, ok := b.defs[name]
	b.mu.Unlock()
	if !ok {
		return false
	}
	sig := MatchMedia(b.ctx, minWidthQuery(px))
	b.mu.Lock()
	if existing, exists := b.atLeast[name]; exists {
		b.mu.Unlock()
		return existing(t)
	}
	b.atLeast[name] = sig
	b.mu.Unlock()
	return sig(t)
}

// IsBelow reports whether "(max-width: N-1px)" matches for the named
// breakpoint. It reports false when name is not defined or its width is <= 0.
func (b *BreakpointSet) IsBelow(t *rx.Track, name string) bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	if sig, ok := b.below[name]; ok {
		b.mu.Unlock()
		return sig(t)
	}
	px, ok := b.defs[name]
	b.mu.Unlock()
	if !ok || px <= 0 {
		return false
	}
	sig := MatchMedia(b.ctx, maxWidthQuery(px-1))
	b.mu.Lock()
	if existing, exists := b.below[name]; exists {
		b.mu.Unlock()
		return existing(t)
	}
	b.below[name] = sig
	b.mu.Unlock()
	return sig(t)
}

// Active returns the name of the largest matching breakpoint (highest min-width),
// or "" if none match. Tracks all breakpoint signals when t != nil.
func (b *BreakpointSet) Active(t *rx.Track) string {
	if b == nil || len(b.ordered) == 0 {
		return ""
	}
	active := ""
	for _, entry := range b.ordered {
		sig := rx.At(b.IsAtLeast, entry.name)
		var matched bool
		if t != nil {
			matched = sig(t)
		} else {
			matched = sig(rx.Untracked())
		}
		if matched {
			active = entry.name
		}
	}
	return active
}

func minWidthQuery(px int) string {
	return "(min-width: " + strconv.Itoa(px) + "px)"
}

func maxWidthQuery(px int) string {
	return "(max-width: " + strconv.Itoa(px) + "px)"
}

// IdleState exposes reactive user-inactivity state driven by DOM activity events
// (on js/wasm) and manual Reset calls.
type IdleState struct {
	timeout    time.Duration
	throttle   time.Duration
	isIdle     *rx.Signal[bool]
	lastActive *rx.Signal[time.Time]

	mu       sync.Mutex
	timer    *time.Timer
	gen      uint64
	lastNano int64
	disposed bool
}

func newIdleState(ctx context.Context, timeout time.Duration) *IdleState {
	if timeout <= 0 {
		timeout = defaultIdleTimeout
	}
	throttle := timeout / 4
	if throttle > 250*time.Millisecond {
		throttle = 250 * time.Millisecond
	}
	now := time.Now()
	s := &IdleState{
		timeout:    timeout,
		throttle:   throttle,
		isIdle:     rx.New(false),
		lastActive: rx.New(now),
		lastNano:   now.UnixNano(),
	}
	s.armLocked()
	registerCleanup(ctx, s.dispose)
	return s
}

func (s *IdleState) armLocked() {
	if s.disposed {
		return
	}
	if s.timer != nil {
		s.timer.Stop()
	}
	s.gen++
	myGen := s.gen
	s.timer = time.AfterFunc(s.timeout, func() {
		s.mu.Lock()
		fire := !s.disposed && s.gen == myGen
		s.mu.Unlock()
		if fire {
			s.isIdle.Set(true)
		}
	})
}

func (s *IdleState) dispose() {
	s.mu.Lock()
	s.disposed = true
	s.gen++
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	s.mu.Unlock()
}

// IsIdle reports whether the user has been inactive for at least the configured timeout.
func (s *IdleState) IsIdle(t *rx.Track) bool {
	if s == nil {
		return false
	}
	if t != nil {
		return s.isIdle.Get(t)
	}
	return s.isIdle.Peek()
}

// LastActive returns the timestamp of the most recent recorded activity or Reset.
func (s *IdleState) LastActive(t *rx.Track) time.Time {
	if s == nil {
		return time.Time{}
	}
	if t != nil {
		return s.lastActive.Get(t)
	}
	return s.lastActive.Peek()
}

// Reset marks the user as active, updates LastActive to now, and restarts the idle timer.
// Calling Reset after owner disposal is a safe no-op.
func (s *IdleState) Reset() {
	if s == nil {
		return
	}
	now := time.Now()
	s.mu.Lock()
	if s.disposed {
		s.mu.Unlock()
		return
	}
	s.lastNano = now.UnixNano()
	s.armLocked()
	s.mu.Unlock()

	s.lastActive.Set(now)
	s.isIdle.Set(false)
}

// onActivity is used by high-frequency DOM listeners on js/wasm to avoid churning timers.
func (s *IdleState) onActivity() {
	if s == nil {
		return
	}
	now := time.Now()
	nowNano := now.UnixNano()
	wasIdle := s.isIdle.Peek()

	s.mu.Lock()
	if s.disposed {
		s.mu.Unlock()
		return
	}
	if !wasIdle && s.throttle > 0 && time.Duration(nowNano-s.lastNano) < s.throttle {
		s.mu.Unlock()
		return
	}
	s.lastNano = nowNano
	s.armLocked()
	s.mu.Unlock()

	s.lastActive.Set(now)
	if wasIdle {
		s.isIdle.Set(false)
	}
}
