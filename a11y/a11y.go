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

// OverlayRootAttr is the attribute that keeps a portal target such as
// <div id="portal-root" data-fw-a11y-overlay-root> out of the inert background
// of a modal FocusTrap. A listbox or menu that a widget inside the modal
// renders into that target through h.Portal stays reachable by pointer and
// assistive technology; without the attribute the target is inert while the
// modal is open, as every other sibling of the dialog is.
const OverlayRootAttr = "data-fw-a11y-overlay-root"

// FocusTrapOpts configures FocusTrap behavior.
type FocusTrapOpts struct {
	// RestoreFocus restores keyboard focus to the previously active element
	// when the focus trap is released or its owning scope is disposed.
	RestoreFocus bool
	// OnEscape is invoked when the user presses Escape while the trap is active.
	OnEscape func()
	// InertBackground marks sibling background subtrees outside the trapped
	// element (walking ancestors up to document.body, skipping <script>, <style>,
	// <link>, [data-fw-a11y-live] and OverlayRootAttr elements) with inert and aria-hidden="true" while
	// the focus trap is active. Uses ref-counting so nested traps preserve the
	// background state until the last trap releases.
	InertBackground bool
	// LockScroll sets overflow: hidden on document.body and
	// document.documentElement while the focus trap is active. Uses ref-counting
	// so nested traps restore original overflow values only when the last trap
	// releases.
	LockScroll bool
	// InitialFocus, when non-nil and mounted/connected inside the trapped
	// container, receives focus first when the focus trap activates. It can be
	// any focusable element, including a container with h.TabIndex(-1). When
	// nil, unmounted or disabled, focus falls back to the first tabbable
	// descendant or the trapped container itself.
	InitialFocus *h.ElRef
	// Also names further elements that belong to the trap although they are
	// drawn elsewhere. Tab goes from the last focusable element of the trapped
	// one to the first of Also[0], and so on, then round to the start; Shift+Tab
	// goes the other way. They stay out of the inert background. An element
	// that is not in the page is passed over. For parts that the code of the
	// trap does not know, such as a toast, see TrapPart.
	Also []*h.ElRef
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
	// trapParts are the elements registered with TrapPart, and trapRefresh
	// tells every open trap that they changed.
	trapParts   []*trapPart
	trapRefresh map[uint64]func()
	platform    platformState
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

type inertSnapshot struct {
	hadAriaHidden bool
	ariaHidden    string
	wasInert      bool
}

type inertRefEntry[T any] struct {
	node     T
	count    int
	snapshot inertSnapshot
}

// inertRefCounter ref-counts elements marked inert + aria-hidden="true" by
// nested focus traps so each element's original state is only restored once
// the last trap covering it releases.
type inertRefCounter[T any] struct {
	mu      sync.Mutex
	equal   func(a, b T) bool
	entries []inertRefEntry[T]
}

// acquire increments the ref-count for node. When the count transitions 0 -> 1,
// it calls read to snapshot node's original state and returns (snapshot, true).
func (c *inertRefCounter[T]) acquire(node T, read func(T) inertSnapshot) (inertSnapshot, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := range c.entries {
		if c.equal(c.entries[i].node, node) {
			c.entries[i].count++
			return c.entries[i].snapshot, false
		}
	}
	snap := read(node)
	c.entries = append(c.entries, inertRefEntry[T]{
		node:     node,
		count:    1,
		snapshot: snap,
	})
	return snap, true
}

// release decrements the ref-count for node. When the count transitions 1 -> 0,
// it removes the entry and returns (snapshot, true) so the caller can restore
// the element's original state.
func (c *inertRefCounter[T]) release(node T) (inertSnapshot, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := range c.entries {
		if c.equal(c.entries[i].node, node) {
			c.entries[i].count--
			if c.entries[i].count <= 0 {
				snap := c.entries[i].snapshot
				last := len(c.entries) - 1
				c.entries[i] = c.entries[last]
				var zero inertRefEntry[T]
				c.entries[last] = zero
				c.entries = c.entries[:last]
				return snap, true
			}
			return c.entries[i].snapshot, false
		}
	}
	return inertSnapshot{}, false
}

func (c *inertRefCounter[T]) activeCount() int {
	c.mu.Lock()
	n := len(c.entries)
	c.mu.Unlock()
	return n
}

type scrollLockSnapshot struct {
	bodyOverflow string
	docOverflow  string
}

// scrollLockCounter ref-counts document scroll-locks across nested focus traps
// so original body and documentElement overflow styles are restored only when
// the last locking trap releases.
type scrollLockCounter struct {
	mu       sync.Mutex
	count    int
	snapshot scrollLockSnapshot
}

// acquire increments the lock count. When transitioning 0 -> 1, it calls read
// to capture original overflow styles and returns (snapshot, true).
func (c *scrollLockCounter) acquire(read func() scrollLockSnapshot) (scrollLockSnapshot, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.count == 0 {
		c.snapshot = read()
		c.count = 1
		return c.snapshot, true
	}
	c.count++
	return c.snapshot, false
}

// release decrements the lock count. When transitioning 1 -> 0, it clears the
// snapshot and returns (snapshot, true) so the caller can restore overflow.
func (c *scrollLockCounter) release() (scrollLockSnapshot, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.count <= 0 {
		return scrollLockSnapshot{}, false
	}
	c.count--
	if c.count == 0 {
		snap := c.snapshot
		c.snapshot = scrollLockSnapshot{}
		return snap, true
	}
	return c.snapshot, false
}

func (c *scrollLockCounter) activeCount() int {
	c.mu.Lock()
	n := c.count
	c.mu.Unlock()
	return n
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

// FocusFirst focuses the first focusable descendant inside ref, falling back
// to focusing ref itself if ref is focusable. Returns true if focus was moved.
// Safe no-op returning false on nil/unmounted refs or native builds.
func FocusFirst(ref *h.ElRef) bool {
	return platformFocusFirst(ref)
}

var visuallyHiddenStyle = css.Style(
	css.Position("absolute"),
	css.Width(css.Px(1)),
	css.Height(css.Px(1)),
	css.Padding(css.Px(0)),
	css.Margin(css.Px(-1)),
	css.Overflow("hidden"),
	css.RawDecl("clip", "rect(0, 0, 0, 0)"),
	css.RawDecl("clip-path", "inset(50%)"),
	css.WhiteSpace("nowrap"),
	css.Border("0"),
)

// VisuallyHidden returns a package-cached, CSP-safe scoped CSS style item that
// hides content visually while keeping it accessible to screen readers without
// emitting inline style attributes or requiring css/tw.
func VisuallyHidden() h.Item {
	return visuallyHiddenStyle
}

var skipLinkStyle = css.Style(
	css.SROnly(),
	css.Focus(
		css.Position("fixed"),
		css.Top(css.Px(12)),
		css.Left(css.Px(12)),
		css.Width("auto"),
		css.Height("auto"),
		css.PaddingX(css.Length(skipLinkPadX)),
		css.PaddingY(css.Length(skipLinkPadY)),
		css.Margin(css.Px(0)),
		css.Overflow("visible"),
		css.RawDecl("clip", "auto"),
		css.WhiteSpace("nowrap"),
		css.ZIndex(9999),
		css.Bg(skipLinkBg),
		css.Color(skipLinkFg),
		css.Radius(css.Length(skipLinkRadius)),
		css.FontSemibold(),
		css.TextDecoration("none"),
	),
)

// The focused skip link reads the theme tokens that the app defines with
// css.NewTokens or css.RootVars, so it follows the theme and dark mode. Each
// reference carries the value the link had before theming as its fallback, so
// an app without those tokens sees the same link as before. --fw-fg and --fw-bg
// are the ink and paper pair: the link inverts in a dark theme, where --fw-fg
// is light.
const (
	skipLinkBg     = "var(--fw-fg, #111827)"
	skipLinkFg     = "var(--fw-bg, #ffffff)"
	skipLinkRadius = "var(--fw-radius-sm, 6px)"
	skipLinkPadX   = "var(--fw-space-md, 16px)"
	skipLinkPadY   = "var(--fw-space-sm, 8px)"
)

// SkipLink renders an accessible visually-hidden-until-focused skip-to-content
// anchor targeting targetID. Its focused colors, radius and padding come from
// the --fw-fg, --fw-bg, --fw-radius-sm and --fw-space-sm/md theme tokens, with
// the pre-theme values as fallbacks.
func SkipLink(targetID, label string) h.Node {
	return SkipLinkWith(targetID, label, nil)
}

// SkipLinkWith is SkipLink with an extra css.Style override, such as
// css.Style(css.Focus(css.Bg("var(--brand)"))) or a bare css.Rule. The override
// is applied after the default style, so its declarations win. A nil override
// gives the same output as SkipLink.
func SkipLinkWith(targetID, label string, override h.Item) h.Node {
	id := strings.TrimPrefix(targetID, "#")
	if label == "" {
		label = "Skip to main content"
	}
	return h.A(
		h.Href("#"+id),
		skipLinkStyle,
		override,
		h.Data("fw-skip-link", "1"),
		h.T(label),
	)
}

// SkipLinkFn renders the same anchor as SkipLink, with the label read
// reactively on every evaluation. Use it when the label follows a live locale
// switch: label is called with the tracked read, so any signal it reads
// (for example an i18n.BindT getter) updates the text in place. A nil label
// falls back to the English default used by SkipLink.
func SkipLinkFn(targetID string, label rx.Getter[string]) h.Node {
	id := strings.TrimPrefix(targetID, "#")
	if label == nil {
		label = func(*rx.Track) string { return "Skip to main content" }
	}
	return h.A(
		h.Href("#"+id),
		skipLinkStyle,
		h.Data("fw-skip-link", "1"),
		h.Text(label),
	)
}

// MoveFocusOnRoute moves keyboard focus to targetSelector (falling back to
// "main, [role='main'], h1" when empty or unmatched) and announces the current
// document title on route transitions.
func MoveFocusOnRoute(ctx context.Context, targetSelector string) {
	platformMoveFocusOnRoute(ctx, targetSelector)
}
