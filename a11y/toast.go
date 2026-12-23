package a11y

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// ToastLevel classifies the semantic severity of a toast notification.
type ToastLevel uint8

const (
	// ToastInfo represents an informational notification (polite live region).
	ToastInfo ToastLevel = iota
	// ToastSuccess represents a success confirmation (polite live region).
	ToastSuccess
	// ToastWarning represents a non-fatal warning (polite live region).
	ToastWarning
	// ToastError represents an error alert (assertive live region, role="alert").
	ToastError
)

// String returns the canonical lowercase level name.
func (l ToastLevel) String() string {
	switch l {
	case ToastSuccess:
		return "success"
	case ToastWarning:
		return "warning"
	case ToastError:
		return "error"
	default:
		return "info"
	}
}

// ToastItem describes an individual notification managed by ToastManager.
type ToastItem struct {
	ID      string
	Title   string
	Message string
	Level   ToastLevel
	// Duration overrides the manager's default auto-dismiss duration when > 0.
	// When == 0, the manager's default duration is used.
	// When < 0, the toast persists until explicitly dismissed.
	Duration time.Duration
}

type toastConfig struct {
	maxToasts       int
	defaultDuration time.Duration
	regionLabel     string
}

const defaultToastDuration = 5 * time.Second

// ToastOption configures a ToastManager created via NewToastManager.
type ToastOption func(*toastConfig)

// WithMaxToasts caps the maximum number of visible toasts retained at once.
// When pushing exceeds n (n > 0), the oldest toasts are evicted and their
// pending timers are cancelled. Values <= 0 disable the cap.
func WithMaxToasts(n int) ToastOption {
	return func(c *toastConfig) {
		c.maxToasts = n
	}
}

// WithDefaultDuration sets the default auto-dismiss duration for toasts whose
// ToastItem.Duration is 0. A duration <= 0 disables automatic dismissal by default.
func WithDefaultDuration(d time.Duration) ToastOption {
	return func(c *toastConfig) {
		c.defaultDuration = d
	}
}

// WithRegionLabel sets the accessible label for the toast live region.
func WithRegionLabel(label string) ToastOption {
	return func(c *toastConfig) {
		c.regionLabel = label
	}
}

// ToastManager coordinates reactive toast notifications with owner-scoped
// auto-dismiss timers and screen-reader live-region announcements via Announce.
type ToastManager struct {
	ctx             context.Context
	id              string
	maxToasts       int
	defaultDuration time.Duration
	regionLabel     string
	items           *rx.Signal[[]ToastItem]
	keyedItems      *rx.KeyedList[string, ToastItem]

	mu         sync.Mutex
	list       []ToastItem
	timers     map[string]func()
	publishing bool
	dirty      bool
	disposed   bool
}

// NewToastManager creates a new ToastManager bound to ctx's reactive Owner
// (when present) so all pending auto-dismiss timers are cleaned up on disposal.
func NewToastManager(ctx context.Context, opts ...ToastOption) *ToastManager {
	cfg := toastConfig{
		defaultDuration: defaultToastDuration,
		regionLabel:     "Notifications",
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	tm := &ToastManager{
		ctx:             ctx,
		id:              UseID(ctx, "toast-region"),
		maxToasts:       cfg.maxToasts,
		defaultDuration: cfg.defaultDuration,
		regionLabel:     cfg.regionLabel,
		items:           rx.NewEqual[[]ToastItem](nil, slices.Equal[[]ToastItem]),
		keyedItems:      rx.NewKeyedListEqual[string](nil, func(item ToastItem) string { return item.ID }, func(a, b ToastItem) bool { return a == b }),
		timers:          make(map[string]func()),
	}

	if o, ok := rx.OwnerFromContext(ctx); ok && o != nil {
		o.OnCleanup(tm.dispose)
	}
	return tm
}

// ID returns the deterministic toast region element ID.
func (tm *ToastManager) ID() string { return tm.id }

func (tm *ToastManager) dispose() {
	tm.mu.Lock()
	if tm.disposed {
		tm.mu.Unlock()
		return
	}
	tm.disposed = true
	cancels := make([]func(), 0, len(tm.timers))
	for id, fn := range tm.timers {
		if fn != nil {
			cancels = append(cancels, fn)
		}
		delete(tm.timers, id)
	}
	tm.mu.Unlock()

	for _, cancel := range cancels {
		cancel()
	}
}

func (tm *ToastManager) publish() {
	for {
		tm.mu.Lock()
		if tm.publishing {
			tm.dirty = true
			tm.mu.Unlock()
			return
		}
		tm.publishing = true
		tm.dirty = false
		var snap []ToastItem
		if len(tm.list) > 0 {
			snap = make([]ToastItem, len(tm.list))
			copy(snap, tm.list)
		}
		tm.mu.Unlock()

		tm.items.Set(snap)
		tm.keyedItems.SetAll(snap)

		tm.mu.Lock()
		if !tm.dirty {
			tm.publishing = false
			tm.mu.Unlock()
			return
		}
		tm.publishing = false
		tm.mu.Unlock()
	}
}

// KeyedItems returns the manager's reactive keyed toast collection. Its stable
// IDs let list renderers retain row state and animate insertions and removals.
func (tm *ToastManager) KeyedItems() *rx.KeyedList[string, ToastItem] {
	return tm.keyedItems
}

func toastAnnouncementText(item ToastItem) string {
	switch {
	case item.Title != "" && item.Message != "":
		return item.Title + ": " + item.Message
	case item.Title != "":
		return item.Title
	default:
		return item.Message
	}
}

// Push adds item to the toast list, assigns a deterministic ID if item.ID is
// empty, schedules owner-scoped auto-dismissal via rx.After when duration > 0,
// and announces the toast via Announce (Assertive for ToastError, Polite otherwise).
// Returns the assigned toast ID.
func (tm *ToastManager) Push(item ToastItem) string {
	if item.ID == "" {
		item.ID = UseID(tm.ctx, "toast")
	}

	dur := item.Duration
	if dur == 0 {
		dur = tm.defaultDuration
	}

	var evictedCancels []func()
	tm.mu.Lock()
	if tm.disposed {
		tm.mu.Unlock()
		return item.ID
	}

	// Replace any existing timer if caller reused an explicit ID.
	if prevCancel, ok := tm.timers[item.ID]; ok {
		if prevCancel != nil {
			evictedCancels = append(evictedCancels, prevCancel)
		}
		delete(tm.timers, item.ID)
	}
	for i := range tm.list {
		if tm.list[i].ID == item.ID {
			tm.list = append(tm.list[:i], tm.list[i+1:]...)
			break
		}
	}

	tm.list = append(tm.list, item)
	if tm.maxToasts > 0 && len(tm.list) > tm.maxToasts {
		excess := len(tm.list) - tm.maxToasts
		for i := 0; i < excess; i++ {
			evictedID := tm.list[i].ID
			if fn, ok := tm.timers[evictedID]; ok {
				if fn != nil {
					evictedCancels = append(evictedCancels, fn)
				}
				delete(tm.timers, evictedID)
			}
		}
		tm.list = append([]ToastItem(nil), tm.list[excess:]...)
	}
	tm.mu.Unlock()

	for _, cancel := range evictedCancels {
		cancel()
	}

	if dur > 0 {
		id := item.ID
		cancel := rx.After(tm.ctx, dur, func() {
			tm.Dismiss(id)
		})
		tm.mu.Lock()
		stillPresent := !tm.disposed
		if stillPresent {
			found := false
			for i := range tm.list {
				if tm.list[i].ID == id {
					found = true
					break
				}
			}
			stillPresent = found
		}
		if stillPresent {
			tm.timers[id] = cancel
			tm.mu.Unlock()
		} else {
			tm.mu.Unlock()
			cancel()
		}
	}

	tm.publish()

	if msg := toastAnnouncementText(item); msg != "" {
		politeness := Polite
		if item.Level == ToastError {
			politeness = Assertive
		}
		Announce(tm.ctx, msg, politeness)
	}

	return item.ID
}

// Dismiss removes the toast with the given ID and cancels its pending timer.
func (tm *ToastManager) Dismiss(id string) {
	if id == "" {
		return
	}
	var cancel func()
	removed := false

	tm.mu.Lock()
	if fn, ok := tm.timers[id]; ok {
		cancel = fn
		delete(tm.timers, id)
	}
	for i := range tm.list {
		if tm.list[i].ID == id {
			tm.list = append(tm.list[:i], tm.list[i+1:]...)
			removed = true
			break
		}
	}
	tm.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if removed {
		tm.publish()
	}
}

// Clear removes all active toasts and cancels all pending auto-dismiss timers.
func (tm *ToastManager) Clear() {
	tm.mu.Lock()
	hadItems := len(tm.list) > 0
	tm.list = nil
	cancels := make([]func(), 0, len(tm.timers))
	for id, fn := range tm.timers {
		if fn != nil {
			cancels = append(cancels, fn)
		}
		delete(tm.timers, id)
	}
	tm.mu.Unlock()

	for _, cancel := range cancels {
		cancel()
	}
	if hadItems {
		tm.publish()
	}
}

// Items returns a snapshot copy of currently active toasts.
func (tm *ToastManager) Items(t *rx.Track) []ToastItem {
	cur := tm.items.Get(t)
	if len(cur) == 0 {
		return nil
	}
	out := make([]ToastItem, len(cur))
	copy(out, cur)
	return out
}

// Region returns a single composable h.Item wiring WAI-ARIA notification
// region semantics onto the toast viewport container. The region is a TrapPart:
// the buttons of a toast stay in reach of the keyboard while a dialog is open.
func (tm *ToastManager) Region() h.Item {
	return h.Group(
		h.ID(tm.id),
		h.Role("region"),
		h.Aria("label", tm.regionLabel),
		h.Aria("live", "polite"),
		h.OnMount(func(ctx context.Context, el *h.ElRef) { TrapPart(ctx, el) }),
	)
}

// Toast returns a single composable h.Item wiring WAI-ARIA role and
// live-region semantics for an individual toast element (role="alert" for
// ToastError, role="status" otherwise).
func (tm *ToastManager) Toast(item ToastItem) h.Item {
	role := "status"
	live := "polite"
	if item.Level == ToastError {
		role = "alert"
		live = "assertive"
	}
	attrs := make([]h.Item, 0, 5)
	if item.ID != "" {
		attrs = append(attrs, h.ID(item.ID))
	}
	attrs = append(attrs,
		h.Role(role),
		h.Aria("live", live),
		h.Aria("atomic", "true"),
		h.Data("toast-level", item.Level.String()),
	)
	return h.Group(attrs...)
}
