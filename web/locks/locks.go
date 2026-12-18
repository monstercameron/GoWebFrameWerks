// Package locks provides a cross-tab Web Locks API wrapper backed by
// navigator.locks on js/wasm (with graceful fallback to an in-process
// readers/writer lock manager when navigator.locks is unavailable or blocked)
// and a deterministic in-process named readers/writer lock manager on native
// and SSR targets.
package locks

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// Mode specifies whether a lock is acquired exclusively or shared among readers.
type Mode string

const (
	// ModeExclusive grants exclusive ownership of the named lock.
	ModeExclusive Mode = "exclusive"
	// ModeShared allows multiple concurrent holders of the named lock while
	// excluding exclusive holders.
	ModeShared Mode = "shared"
)

// Options configures a lock acquisition via Request.
type Options struct {
	// Mode selects exclusive (default when empty) or shared lock acquisition.
	Mode Mode
	// IfAvailable requests the lock only if it can be granted immediately
	// without waiting. If the lock is unavailable, Request returns
	// ErrLockUnavailable without invoking the callback.
	IfAvailable bool
	// Steal breaks any currently held locks with the same name and acquires
	// the lock exclusively. Steal requires ModeExclusive and cannot be
	// combined with IfAvailable.
	Steal bool
}

// LockInfo describes a held or pending lock returned by Query.
type LockInfo struct {
	Name     string
	Mode     Mode
	ClientID string
}

// Snapshot is a point-in-time view of held and pending locks returned by Query.
type Snapshot struct {
	Held    []LockInfo
	Pending []LockInfo
}

var (
	// ErrLockUnavailable is returned by Request when Options.IfAvailable is true
	// and the requested lock cannot be acquired immediately.
	ErrLockUnavailable = errors.New("locks: lock is unavailable")
	// ErrUnsupported indicates that the browser Web Locks API is not supported
	// in the current environment.
	ErrUnsupported = errors.New("locks: Web Locks API is not supported")
	// ErrInvalidName is returned when a lock name is empty.
	ErrInvalidName = errors.New("locks: lock name must not be empty")
	// ErrInvalidOptions is returned when Options contains an invalid combination
	// of fields (for example Steal with IfAvailable or ModeShared).
	ErrInvalidOptions = errors.New("locks: invalid lock options")
)

type managerContextKey struct{}

var (
	nextManagerID  atomic.Uint64
	defaultManager = NewManager()
)

// Supported reports whether the browser Web Locks API (navigator.locks) is
// available in the current runtime. On native/SSR targets Supported returns
// false, while Request and Query continue to operate against an in-process
// named readers/writer lock manager.
func Supported() bool {
	return supportedPlatform()
}

// Request acquires the named lock with opts, invokes fn with a lock-scoped
// context while the lock is held, and releases the lock when fn returns.
//
// If ctx is cancelled while waiting for the lock, Request stops waiting and
// returns ctx.Err(). If ctx carries an isolated *Manager via WithManager,
// Request executes against that manager.
func Request(ctx context.Context, name string, opts Options, fn func(context.Context) error) error {
	ctx, normOpts, err := validateRequest(ctx, name, opts, fn)
	if err != nil {
		return err
	}
	return requestPlatform(ctx, name, normOpts, fn)
}

// Query returns a snapshot of currently held and pending locks.
// If ctx carries an isolated *Manager via WithManager, Query inspects that manager.
func Query(ctx context.Context) (Snapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	return queryPlatform(ctx)
}

func validateRequest(ctx context.Context, name string, opts Options, fn func(context.Context) error) (context.Context, Options, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if name == "" {
		return ctx, opts, ErrInvalidName
	}
	if fn == nil {
		return ctx, opts, ErrInvalidOptions
	}
	if opts.Mode == "" {
		opts.Mode = ModeExclusive
	}
	if opts.Mode != ModeExclusive && opts.Mode != ModeShared {
		return ctx, opts, ErrInvalidOptions
	}
	if opts.Steal && (opts.IfAvailable || opts.Mode != ModeExclusive) {
		return ctx, opts, ErrInvalidOptions
	}
	if err := ctx.Err(); err != nil {
		return ctx, opts, err
	}
	return ctx, opts, nil
}

// Manager is an in-process named readers/writer lock manager implementing
// Web Locks API semantics (ModeShared, ModeExclusive, IfAvailable, Steal,
// FIFO fairness, context cancellation, and Query snapshots).
//
// Use NewManager with WithManager to isolate lock namespaces across parallel
// tests or multi-tenant SSR requests.
type Manager struct {
	clientID string
	mu       sync.Mutex
	locks    map[string]*lockState
}

type lockState struct {
	held    []*lockEntry
	pending []*lockWaiter
}

type lockEntry struct {
	name     string
	mode     Mode
	clientID string
	cancel   context.CancelFunc
	stolen   bool
	released bool
}

type lockWaiter struct {
	name     string
	mode     Mode
	clientID string
	cancel   context.CancelFunc
	granted  chan struct{}
	entry    *lockEntry
}

// NewManager creates an isolated in-process lock manager.
func NewManager() *Manager {
	id := nextManagerID.Add(1)
	return &Manager{
		clientID: "local-" + strconv.FormatUint(id, 10),
		locks:    make(map[string]*lockState),
	}
}

// WithManager returns a derived context that scopes Request and Query calls to
// the provided Manager instead of the default process-wide or browser lock
// manager. Passing nil returns ctx unchanged (or context.Background() if ctx
// is nil).
func WithManager(ctx context.Context, m *Manager) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if m == nil {
		return ctx
	}
	return context.WithValue(ctx, managerContextKey{}, m)
}

func managerFromContext(ctx context.Context) *Manager {
	if ctx == nil {
		return nil
	}
	m, _ := ctx.Value(managerContextKey{}).(*Manager)
	return m
}

// Request acquires the named lock on m and runs fn while holding it.
func (m *Manager) Request(ctx context.Context, name string, opts Options, fn func(context.Context) error) error {
	ctx, normOpts, err := validateRequest(ctx, name, opts, fn)
	if err != nil {
		return err
	}

	lockCtx, cancelLock := context.WithCancel(ctx)
	var entry *lockEntry

	m.mu.Lock()
	state := m.locks[name]
	if state == nil {
		state = &lockState{}
		m.locks[name] = state
	}

	switch {
	case normOpts.Steal:
		for _, h := range state.held {
			h.stolen = true
			if h.cancel != nil {
				h.cancel()
			}
		}
		state.held = nil
		entry = &lockEntry{
			name:     name,
			mode:     ModeExclusive,
			clientID: m.clientID,
			cancel:   cancelLock,
		}
		state.held = append(state.held, entry)
		m.mu.Unlock()

	case canGrantImmediately(state, normOpts.Mode):
		entry = &lockEntry{
			name:     name,
			mode:     normOpts.Mode,
			clientID: m.clientID,
			cancel:   cancelLock,
		}
		state.held = append(state.held, entry)
		m.mu.Unlock()

	case normOpts.IfAvailable:
		if len(state.held) == 0 && len(state.pending) == 0 {
			delete(m.locks, name)
		}
		m.mu.Unlock()
		cancelLock()
		return ErrLockUnavailable

	default:
		waiter := &lockWaiter{
			name:     name,
			mode:     normOpts.Mode,
			clientID: m.clientID,
			cancel:   cancelLock,
			granted:  make(chan struct{}),
		}
		state.pending = append(state.pending, waiter)
		m.mu.Unlock()

		select {
		case <-waiter.granted:
			entry = waiter.entry
		case <-ctx.Done():
			m.mu.Lock()
			if waiter.entry != nil {
				// Raced with grant just as ctx cancelled: release immediately.
				m.releaseLocked(waiter.entry)
				m.mu.Unlock()
				cancelLock()
				return ctx.Err()
			}
			removePendingLocked(state, waiter)
			m.drainLocked(name, state)
			m.mu.Unlock()
			cancelLock()
			return ctx.Err()
		}
	}

	defer func() {
		cancelLock()
		m.release(entry)
	}()

	return fn(lockCtx)
}

// Query returns a point-in-time snapshot of held and pending locks on m.
func (m *Manager) Query(ctx context.Context) (Snapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}

	m.mu.Lock()
	names := make([]string, 0, len(m.locks))
	for name := range m.locks {
		names = append(names, name)
	}
	slices.SortFunc(names, strings.Compare)

	var snap Snapshot
	for _, name := range names {
		state := m.locks[name]
		for _, h := range state.held {
			snap.Held = append(snap.Held, LockInfo{
				Name:     h.name,
				Mode:     h.mode,
				ClientID: h.clientID,
			})
		}
		for _, p := range state.pending {
			snap.Pending = append(snap.Pending, LockInfo{
				Name:     p.name,
				Mode:     p.mode,
				ClientID: p.clientID,
			})
		}
	}
	m.mu.Unlock()
	return snap, nil
}

func canGrantImmediately(state *lockState, mode Mode) bool {
	if len(state.pending) > 0 {
		return false
	}
	if len(state.held) == 0 {
		return true
	}
	return mode == ModeShared && state.held[0].mode == ModeShared
}

func (m *Manager) release(entry *lockEntry) {
	m.mu.Lock()
	m.releaseLocked(entry)
	m.mu.Unlock()
}

func (m *Manager) releaseLocked(entry *lockEntry) {
	if entry == nil || entry.stolen || entry.released {
		return
	}
	entry.released = true
	state := m.locks[entry.name]
	if state == nil {
		return
	}
	for i, h := range state.held {
		if h == entry {
			state.held = append(state.held[:i], state.held[i+1:]...)
			break
		}
	}
	m.drainLocked(entry.name, state)
}

func removePendingLocked(state *lockState, target *lockWaiter) {
	for i, w := range state.pending {
		if w == target {
			state.pending = append(state.pending[:i], state.pending[i+1:]...)
			return
		}
	}
}

func (m *Manager) drainLocked(name string, state *lockState) {
	for len(state.pending) > 0 {
		w := state.pending[0]
		grantable := len(state.held) == 0 || (w.mode == ModeShared && state.held[0].mode == ModeShared)
		if !grantable {
			break
		}
		state.pending = state.pending[1:]
		entry := &lockEntry{
			name:     w.name,
			mode:     w.mode,
			clientID: w.clientID,
			cancel:   w.cancel,
		}
		w.entry = entry
		state.held = append(state.held, entry)
		close(w.granted)
	}
	if len(state.held) == 0 && len(state.pending) == 0 {
		delete(m.locks, name)
	}
}
