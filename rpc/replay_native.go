//go:build !js || !wasm

package rpc

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"sync"
	"time"
)

// ReplayVersion is the current ReplayResult wire version written by the
// framework (2 added Code). Providers store it verbatim and never interpret it.
const ReplayVersion uint32 = 2

// ReplayKey scopes one operation by every identity that must never share a
// replay: application, tenant, issuer, subject, client, delegation mode,
// procedure and operation ID. Two keys are the same only if all fields match.
type ReplayKey struct {
	Application string
	Tenant      string
	Issuer      string
	Subject     string
	Client      string
	Delegation  string
	Method      string
	OperationID string
}

// Digest returns the canonical SHA-256 digest of the key. Each field is
// length-prefixed so no two distinct keys encode to the same bytes. Database
// providers should use it as the row key.
func (k ReplayKey) Digest() [32]byte {
	h := sha256.New()
	var n [8]byte
	for _, f := range [...]string{k.Application, k.Tenant, k.Issuer, k.Subject, k.Client, k.Delegation, k.Method, k.OperationID} {
		binary.BigEndian.PutUint64(n[:], uint64(len(f)))
		h.Write(n[:])
		h.Write([]byte(f))
	}
	var d [32]byte
	h.Sum(d[:0])
	return d
}

// ReplayDigest returns the canonical SHA-256 digest of a request payload. A
// claim for a key whose payload digest differs is a conflict.
func ReplayDigest(payload []byte) [32]byte { return sha256.Sum256(payload) }

// ReplayResult is a stored operation outcome: versioned public bytes, an HTTP
// status, the grant and approval the result was produced under, and expiry.
// Only public bytes are stored; private data must never be written here.
type ReplayResult struct {
	Version uint32
	Status  int
	// Code is the original error code of a stored 4xx outcome, replayed as is;
	// it is empty for successes.
	Code           string
	PublicBytes    []byte
	GrantDigest    [32]byte
	ApprovalDigest [32]byte
	ExpiresAt      time.Time
}

// Authorizes reports whether r may be replayed to a caller that now holds the
// given grant and approval digests. A result recorded under an earlier grant
// or approval is not replayed after access changes. A zero ExpiresAt never
// expires.
func (r ReplayResult) Authorizes(grant, approval [32]byte, now time.Time) bool {
	if !r.ExpiresAt.IsZero() && !now.Before(r.ExpiresAt) {
		return false
	}
	return subtle.ConstantTimeCompare(r.GrantDigest[:], grant[:]) == 1 &&
		subtle.ConstantTimeCompare(r.ApprovalDigest[:], approval[:]) == 1
}

// ReplayState is the outcome of ReplayStore.Claim.
type ReplayState int

const (
	// ReplayAcquired means the caller owns the claim and must run the
	// operation, then Complete and Commit or Rollback.
	ReplayAcquired ReplayState = iota
	// ReplayReplayed means a committed result exists for the same payload.
	ReplayReplayed
	// ReplayInFlight means another live claim holds the key.
	ReplayInFlight
	// ReplayConflict means the key was used with a different payload digest.
	ReplayConflict
)

// ReplayOutcome is what a Claim returns. Claim is set only for
// ReplayAcquired and Result only for ReplayReplayed.
type ReplayOutcome struct {
	State  ReplayState
	Claim  ReplayClaim
	Result *ReplayResult
}

// ReplayClaim is a claim bound to one store transaction. Complete stages the
// result, Commit makes claim and result durable together, and Rollback
// releases the claim so the key can be claimed again. After Commit or Rollback
// further calls are no-ops that return nil.
type ReplayClaim interface {
	Complete(ctx context.Context, result ReplayResult) error
	Commit(ctx context.Context) error
	Rollback(ctx context.Context) error
}

// ReplayStore claims operation keys atomically. Claim records digest and the
// claim deadline expires: an unexpired committed entry replays or conflicts, a
// live claim is in flight, and an expired or absent entry is acquired. It is
// separate from IdempotencyStore, which keeps its Get/Set contract.
type ReplayStore interface {
	Claim(ctx context.Context, key ReplayKey, digest [32]byte, expires time.Time) (ReplayOutcome, error)
}

type replayEntry struct {
	token   uint64
	digest  [32]byte
	result  ReplayResult
	ready   bool
	expires time.Time
}

// MemoryReplayStore is a concurrency-safe in-memory ReplayStore for tests and
// single-instance deployments. Durable providers implement the same contract
// inside their own transaction.
type MemoryReplayStore struct {
	mu      sync.Mutex
	next    uint64
	entries map[[32]byte]*replayEntry
	now     func() time.Time
}

// NewMemoryReplayStore returns an empty MemoryReplayStore.
func NewMemoryReplayStore() *MemoryReplayStore {
	return &MemoryReplayStore{entries: make(map[[32]byte]*replayEntry), now: time.Now}
}

// Claim implements ReplayStore.
func (s *MemoryReplayStore) Claim(ctx context.Context, key ReplayKey, digest [32]byte, expires time.Time) (ReplayOutcome, error) {
	if err := ctx.Err(); err != nil {
		return ReplayOutcome{}, err
	}
	id := key.Digest()
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.entries[id]; ok && (e.expires.IsZero() || s.now().Before(e.expires)) {
		switch {
		case e.digest != digest:
			return ReplayOutcome{State: ReplayConflict}, nil
		case e.ready:
			r := cloneReplayResult(e.result)
			return ReplayOutcome{State: ReplayReplayed, Result: &r}, nil
		default:
			return ReplayOutcome{State: ReplayInFlight}, nil
		}
	}
	s.next++
	s.entries[id] = &replayEntry{token: s.next, digest: digest, expires: expires}
	return ReplayOutcome{State: ReplayAcquired, Claim: &memoryReplayClaim{store: s, id: id, token: s.next}}, nil
}

type memoryReplayClaim struct {
	store  *MemoryReplayStore
	id     [32]byte
	token  uint64
	staged *ReplayResult
	done   bool
}

// Complete stages result; nothing is visible until Commit.
func (c *memoryReplayClaim) Complete(ctx context.Context, result ReplayResult) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r := cloneReplayResult(result)
	c.store.mu.Lock()
	c.staged = &r
	c.store.mu.Unlock()
	return nil
}

// Commit publishes the staged result. It fails if no result was staged or the
// claim was lost to expiry.
func (c *memoryReplayClaim) Commit(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.store.mu.Lock()
	defer c.store.mu.Unlock()
	if c.done {
		return nil
	}
	e, ok := c.store.entries[c.id]
	if !ok || e.token != c.token {
		c.done = true
		return ErrReplayClaimLost
	}
	if c.staged == nil {
		return ErrReplayNotCompleted
	}
	e.result = *c.staged
	e.ready = true
	if !e.result.ExpiresAt.IsZero() {
		e.expires = e.result.ExpiresAt
	}
	c.done = true
	return nil
}

// Rollback releases the claim. It ignores ctx cancellation so a canceled
// request still frees its key.
func (c *memoryReplayClaim) Rollback(context.Context) error {
	c.store.mu.Lock()
	defer c.store.mu.Unlock()
	if c.done {
		return nil
	}
	c.done = true
	if e, ok := c.store.entries[c.id]; ok && e.token == c.token && !e.ready {
		delete(c.store.entries, c.id)
	}
	return nil
}

func cloneReplayResult(r ReplayResult) ReplayResult {
	r.PublicBytes = append([]byte(nil), r.PublicBytes...)
	return r
}

type replayError string

func (e replayError) Error() string { return string(e) }

// ErrReplayClaimLost is returned by Commit when the claim expired and the key
// was claimed by another caller.
const ErrReplayClaimLost = replayError("rpc: replay claim lost")

// ErrReplayNotCompleted is returned by Commit when Complete was not called.
const ErrReplayNotCompleted = replayError("rpc: replay claim committed without a result")
