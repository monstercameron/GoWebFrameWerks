//go:build !js || !wasm

package auth

import (
	"context"
	"sync"
	"time"
)

// SessionStore persists server-side sessions keyed by Session.ID.
type SessionStore[U any] interface {
	Get(ctx context.Context, id string) (Session[U], bool, error)
	Put(ctx context.Context, s Session[U]) error
	Delete(ctx context.Context, id string) error
}

// MemorySessionStore is a thread-safe in-memory SessionStore[U] with expiry pruning.
type MemorySessionStore[U any] struct {
	mu      sync.Mutex
	entries map[string]Session[U]
	now     func() time.Time
	ops     uint64
}

// NewMemorySessionStore constructs an empty MemorySessionStore[U].
func NewMemorySessionStore[U any]() *MemorySessionStore[U] {
	return &MemorySessionStore[U]{
		entries: make(map[string]Session[U]),
		now:     time.Now,
	}
}

func (m *MemorySessionStore[U]) currentTime() time.Time {
	if m != nil && m.now != nil {
		return m.now()
	}
	return time.Now()
}

// Get retrieves the session with the given id, returning (zero, false, nil) if
// absent or expired (pruning expired entries on access).
func (m *MemorySessionStore[U]) Get(ctx context.Context, id string) (Session[U], bool, error) {
	var zero Session[U]
	if ctx != nil && ctx.Err() != nil {
		return zero, false, ctx.Err()
	}
	if m == nil || id == "" {
		return zero, false, nil
	}
	now := m.currentTime()
	m.mu.Lock()
	defer m.mu.Unlock()
	sess, ok := m.entries[id]
	if !ok {
		return zero, false, nil
	}
	if !sess.ExpiresAt.IsZero() && !now.Before(sess.ExpiresAt) {
		delete(m.entries, id)
		return zero, false, nil
	}
	return sess, true, nil
}

// Put stores or updates s keyed by s.ID and periodically prunes expired sessions.
func (m *MemorySessionStore[U]) Put(ctx context.Context, s Session[U]) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if s.ID == "" {
		return ErrInvalidSessionID
	}
	now := m.currentTime()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entries == nil {
		m.entries = make(map[string]Session[U])
	}
	m.ops++
	if m.ops%64 == 0 {
		m.pruneLocked(now)
	}
	if !s.ExpiresAt.IsZero() && !now.Before(s.ExpiresAt) {
		delete(m.entries, s.ID)
		return nil
	}
	m.entries[s.ID] = s
	return nil
}

// Delete removes the session with the given id.
func (m *MemorySessionStore[U]) Delete(ctx context.Context, id string) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if m == nil || id == "" {
		return nil
	}
	m.mu.Lock()
	delete(m.entries, id)
	m.mu.Unlock()
	return nil
}

// Prune removes all expired entries and returns the count removed.
func (m *MemorySessionStore[U]) Prune() int {
	if m == nil {
		return 0
	}
	now := m.currentTime()
	m.mu.Lock()
	removed := m.pruneLocked(now)
	m.mu.Unlock()
	return removed
}

// Len returns the number of currently stored (including not-yet-pruned) entries.
func (m *MemorySessionStore[U]) Len() int {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	n := len(m.entries)
	m.mu.Unlock()
	return n
}

func (m *MemorySessionStore[U]) pruneLocked(now time.Time) int {
	removed := 0
	for id, sess := range m.entries {
		if !sess.ExpiresAt.IsZero() && !now.Before(sess.ExpiresAt) {
			delete(m.entries, id)
			removed++
		}
	}
	return removed
}
