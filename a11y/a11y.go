// Package a11y provides deterministic SSR/hydration ID generation, screen-reader
// live-region announcements, modal focus trapping, skip-to-content links, and
// route-transition focus management.
//
// It uses only the Go standard library plus GoWebFrameWerks core packages
// (css, h, rx) with zero reflection, fmt, regexp, or global mutable runtime state.
package a11y

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Politeness controls how aggressively screen readers announce a live-region update.
type Politeness uint8

const (
	// Polite announces the message at the next graceful opportunity
	// (aria-live="polite", role="status").
	Polite Politeness = iota
	// Assertive interrupts the user immediately
	// (aria-live="assertive", role="alert").
	Assertive
)

// Announcement records a single screen-reader live-region announcement.
type Announcement struct {
	Message    string
	Politeness Politeness
}

// FocusTrapOpts configures FocusTrap behavior.
type FocusTrapOpts struct {
	// RestoreFocus restores keyboard focus to the previously active element
	// when the focus trap is released or its owning scope is disposed.
	RestoreFocus bool
	// OnEscape is invoked when the user presses Escape while the trap is active.
	OnEscape func()
	// InertBackground marks sibling background subtrees as inert while the
	// focus trap is active, restoring them on release.
	InertBackground bool
	// InitialFocus, when non-nil and mounted/connected inside the trapped
	// container, receives focus first when the focus trap activates. When nil
	// or unmounted, focus falls back to the first tabbable descendant or the
	// trapped container itself.
	InitialFocus *h.ElRef
}

var scopeKey = rx.NewKey[*runtimeState]()

// runtimeState holds per-*rx.Runtime or per-context accessibility state.
type runtimeState struct {
	idCounter       atomic.Uint64
	cleanupOnce     atomic.Bool
	mu              sync.Mutex
	announcements   []Announcement
	routeFocusMoves []string
	nextTrapID      uint64
	activeTraps     map[uint64]*trapRecord
	platform        platformState
}

type trapRecord struct {
	id       uint64
	ref      *h.ElRef
	opts     FocusTrapOpts
	released bool
	restored bool
}

type trapStackEntry struct {
	id uint64
}

type trapStack struct {
	mu      sync.Mutex
	nextID  uint64
	entries []*trapStackEntry
}

func (ts *trapStack) push() *trapStackEntry {
	ts.mu.Lock()
	ts.nextID++
	e := &trapStackEntry{id: ts.nextID}
	ts.entries = append(ts.entries, e)
	ts.mu.Unlock()
	return e
}

func (ts *trapStack) remove(e *trapStackEntry) {
	if e == nil {
		return
	}
	ts.mu.Lock()
	for i := len(ts.entries) - 1; i >= 0; i-- {
		if ts.entries[i] == e {
			copy(ts.entries[i:], ts.entries[i+1:])
			ts.entries[len(ts.entries)-1] = nil
			ts.entries = ts.entries[:len(ts.entries)-1]
			break
		}
	}
	ts.mu.Unlock()
}

func (ts *trapStack) isTop(e *trapStackEntry) bool {
	if e == nil {
		return false
	}
	ts.mu.Lock()
	n := len(ts.entries)
	top := n > 0 && ts.entries[n-1] == e
	ts.mu.Unlock()
	return top
}

var rtRegistry = struct {
	mu sync.Mutex
	m  map[*rx.Runtime]*runtimeState
}{
	m: make(map[*rx.Runtime]*runtimeState),
}

func newRuntimeState() *runtimeState {
	return &runtimeState{
		activeTraps: make(map[uint64]*trapRecord),
	}
}

func getState(ctx context.Context) *runtimeState {
	if s, ok := rx.Use(ctx, scopeKey); ok && s != nil {
		return s
	}
	rt, ok := rx.RuntimeFromContext(ctx)
	if !ok || rt == nil {
		return nil
	}

	rtRegistry.mu.Lock()
	s := rtRegistry.m[rt]
	if s == nil {
		s = newRuntimeState()
		rtRegistry.m[rt] = s
	}
	rtRegistry.mu.Unlock()

	if o, ok := rx.OwnerFromContext(ctx); ok && o.Depth() == 0 {
		if s.cleanupOnce.CompareAndSwap(false, true) {
			o.OnCleanup(func() {
				s.dispose()
				rtRegistry.mu.Lock()
				delete(rtRegistry.m, rt)
				rtRegistry.mu.Unlock()
			})
		}
	}
	return s
}

func (s *runtimeState) dispose() {
	if s == nil {
		return
	}
	s.platform.dispose()
}

// WithContext returns a derived context carrying an isolated accessibility
// scope. Useful in unit tests or contexts without an *rx.Runtime.
func WithContext(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, ok := rx.Use(ctx, scopeKey); ok {
		return ctx
	}
	return rx.Provide(ctx, scopeKey, newRuntimeState())
}

// UseID returns a deterministic per-*rx.Runtime identifier with the given
// prefix (e.g. "field-1", "field-2"), producing identical IDs across SSR and
// client hydration. If prefix is empty, "fw" is used.
func UseID(ctx context.Context, prefix string) string {
	if prefix == "" {
		prefix = "fw"
	}
	s := getState(ctx)
	if s == nil {
		return prefix + "-1"
	}
	n := s.idCounter.Add(1)
	return prefix + "-" + strconv.FormatUint(n, 10)
}

// Announce sends msg to a screen-reader live region with the given politeness.
// Empty messages are ignored.
//
// On js/wasm, it lazily creates and updates visually-hidden aria-live regions
// in document.body (cleaned up on rootOwner disposal). On native builds (and
// across both platforms via Announcements), it records announcements into the
// per-runtime/context slice for test assertions.
func Announce(ctx context.Context, msg string, politeness Politeness) {
	if msg == "" {
		return
	}
	if s := getState(ctx); s != nil {
		s.mu.Lock()
		s.announcements = append(s.announcements, Announcement{
			Message:    msg,
			Politeness: politeness,
		})
		s.mu.Unlock()
	}
	platformAnnounce(ctx, msg, politeness)
}

// Announcements returns a copy of all announcements recorded for ctx's
// *rx.Runtime or injected accessibility scope.
func Announcements(ctx context.Context) []Announcement {
	s := getState(ctx)
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.announcements) == 0 {
		return nil
	}
	out := make([]Announcement, len(s.announcements))
	copy(out, s.announcements)
	return out
}

// FocusTrap activates a keyboard focus trap on the element referenced by ref
// and returns an idempotent release function. Release is also registered on
// ctx's *rx.Owner (if present) so listeners, inert attributes, and restored
// focus are cleaned up synchronously on disposal.
func FocusTrap(ctx context.Context, ref *h.ElRef, opts FocusTrapOpts) (release func()) {
	return platformFocusTrap(ctx, ref, opts)
}

var skipLinkStyle = css.Style(
	css.SROnly(),
	css.Focus(
		css.Position("fixed"),
		css.Top(css.Px(12)),
		css.Left(css.Px(12)),
		css.Width("auto"),
		css.Height("auto"),
		css.PaddingX(css.Px(16)),
		css.PaddingY(css.Px(8)),
		css.Margin(css.Px(0)),
		css.Overflow("visible"),
		css.RawDecl("clip", "auto"),
		css.WhiteSpace("nowrap"),
		css.ZIndex(9999),
		css.Bg("#111827"),
		css.Color("#ffffff"),
		css.Radius(css.Px(6)),
		css.FontSemibold(),
		css.TextDecoration("none"),
	),
)

// SkipLink renders an accessible visually-hidden-until-focused skip-to-content
// anchor targeting targetID.
func SkipLink(targetID, label string) h.Node {
	id := strings.TrimPrefix(targetID, "#")
	if label == "" {
		label = "Skip to main content"
	}
	return h.A(
		h.Href("#"+id),
		skipLinkStyle,
		h.Data("fw-skip-link", "1"),
		h.T(label),
	)
}

// MoveFocusOnRoute moves keyboard focus to targetSelector (falling back to
// "main, [role='main'], h1" when empty or unmatched) and announces the current
// document title on route transitions.
func MoveFocusOnRoute(ctx context.Context, targetSelector string) {
	platformMoveFocusOnRoute(ctx, targetSelector)
}
