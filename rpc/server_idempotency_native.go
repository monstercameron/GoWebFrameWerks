//go:build !js || !wasm

package rpc

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// IdempotencyStore persists action results keyed by scoped Idempotency-Key.
type IdempotencyStore interface {
	Get(ctx context.Context, key string) (val any, err error, ok bool)
	Set(ctx context.Context, key string, val any, err error, ttl time.Duration) error
}

type memIdempotencyEntry struct {
	val       any
	err       error
	expiresAt time.Time
}

// MemoryIdempotencyStore is a thread-safe in-memory IdempotencyStore for tests
// and single-instance deployments.
type MemoryIdempotencyStore struct {
	mu      sync.Mutex
	entries map[string]memIdempotencyEntry
}

// NewMemoryIdempotencyStore creates an empty MemoryIdempotencyStore.
func NewMemoryIdempotencyStore() *MemoryIdempotencyStore {
	return &MemoryIdempotencyStore{
		entries: make(map[string]memIdempotencyEntry),
	}
}

// Get returns a non-expired cached idempotency result.
func (s *MemoryIdempotencyStore) Get(_ context.Context, key string) (any, error, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[key]
	if !ok {
		return nil, nil, false
	}
	if !e.expiresAt.IsZero() && time.Now().After(e.expiresAt) {
		delete(s.entries, key)
		return nil, nil, false
	}
	return e.val, e.err, true
}

// Set stores an idempotency result for ttl.
func (s *MemoryIdempotencyStore) Set(_ context.Context, key string, val any, err error, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var exp time.Time
	if ttl > 0 {
		exp = time.Now().Add(ttl)
	}
	s.entries[key] = memIdempotencyEntry{
		val:       val,
		err:       err,
		expiresAt: exp,
	}
	return nil
}

// idempotencyNeverCached reports 4xx statuses that describe the caller's state
// rather than the request: 401 and 403 depend on credentials that may be renewed,
// and 409 is a conflict the client resolves and retries under the same key. The
// retry must reach the handler again, so these responses are not replayed.
func idempotencyNeverCached(status int) bool {
	return status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusConflict
}

// idemFlight is one in-flight keyed call. Duplicates wait on done and then
// return the leader's result, so the handler runs once per key at a time.
type idemFlight struct {
	done chan struct{}
	val  any
	err  error
}

// IdempotencyMiddleware replays the stored result of a call that carries an
// Idempotency-Key. A duplicate that arrives while the first call is still
// running waits for it (or for its own context) instead of running the handler
// again; that in-flight table lives in the middleware, not in a package global.
func IdempotencyMiddleware(store IdempotencyStore, ttl time.Duration) Middleware {
	var mu sync.Mutex
	inflight := make(map[string]*idemFlight)
	return func(next HandlerFunc) HandlerFunc {
		return func(ctx context.Context, call *Call, in any) (any, error) {
			if store == nil || call == nil || call.Headers == nil {
				return next(ctx, call, in)
			}
			key := strings.TrimSpace(call.Headers.Get("Idempotency-Key"))
			if key == "" {
				return next(ctx, call, in)
			}
			scoped := call.Name + ":" + key
			mu.Lock()
			if f, busy := inflight[scoped]; busy {
				mu.Unlock()
				select {
				case <-f.done:
					return f.val, f.err
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			f := &idemFlight{done: make(chan struct{})}
			inflight[scoped] = f
			mu.Unlock()

			finished := false
			defer func() {
				if !finished {
					// The handler panicked: duplicates must not see a silent success.
					f.err = errcode.New(errcode.RPCInternal, "idempotent call did not complete", nil)
				}
				mu.Lock()
				delete(inflight, scoped)
				mu.Unlock()
				close(f.done)
			}()
			if val, err, ok := store.Get(ctx, scoped); ok {
				f.val, f.err = val, err
				finished = true
				return val, err
			}
			val, err := next(ctx, call, in)
			if err == nil {
				_ = store.Set(ctx, scoped, val, nil, ttl)
			} else {
				var se *StatusError
				if errors.As(err, &se) && se != nil && se.Status >= 400 && se.Status < 500 && !idempotencyNeverCached(se.Status) {
					_ = store.Set(ctx, scoped, nil, err, ttl)
				}
			}
			f.val, f.err = val, err
			finished = true
			return val, err
		}
	}
}

// Ensure url import is used in server_native.go if needed (for query escaping helpers if shared).
var _ = url.Values{}
