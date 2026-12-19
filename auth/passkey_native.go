//go:build !js || !wasm

package auth

import (
	"container/list"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"sync"
	"time"
)

const (
	defaultChallengeTTL        = 5 * time.Minute
	defaultChallengeMaxEntries = 10000
	challengeSizeBytes         = 32
)

// PasskeySupported reports whether browser passkey APIs are available.
// On native (non-js/wasm) targets this always returns false.
func PasskeySupported() bool {
	return false
}

// CreatePasskey returns ErrPasskeyUnsupported on native (non-js/wasm) targets.
func CreatePasskey(ctx context.Context, opts PasskeyCreateOptions) (*PasskeyAttestation, error) {
	return nil, ErrPasskeyUnsupported
}

// RequestPasskey returns ErrPasskeyUnsupported on native (non-js/wasm) targets.
func RequestPasskey(ctx context.Context, opts PasskeyRequestOptions) (*PasskeyAssertion, error) {
	return nil, ErrPasskeyUnsupported
}

type challengeEntry struct {
	userKey   string
	challenge []byte
	expiresAt time.Time
	elem      *list.Element
}

// ChallengeStore manages single-use, time-bounded CSPRNG WebAuthn challenges
// with bounded in-memory capacity.
type ChallengeStore struct {
	ttl        time.Duration
	maxEntries int
	now        func() time.Time

	mu      sync.Mutex
	entries map[string]*challengeEntry
	order   *list.List // front = newest, back = oldest
}

// NewChallengeStore constructs a thread-safe ChallengeStore with the given TTL
// (defaults to 5m when <= 0) and maximum capacity (defaults to 10000 when <= 0).
func NewChallengeStore(ttl time.Duration, maxEntries int) *ChallengeStore {
	if ttl <= 0 {
		ttl = defaultChallengeTTL
	}
	if maxEntries <= 0 {
		maxEntries = defaultChallengeMaxEntries
	}
	return &ChallengeStore{
		ttl:        ttl,
		maxEntries: maxEntries,
		now:        time.Now,
		entries:    make(map[string]*challengeEntry),
		order:      list.New(),
	}
}

func (s *ChallengeStore) currentTime() time.Time {
	if s != nil && s.now != nil {
		return s.now()
	}
	return time.Now()
}

// Issue generates a fresh 32-byte CSPRNG challenge for userKey, stores it with
// the store's configured TTL (replacing any prior unused challenge for userKey),
// and returns a copy of the challenge bytes.
func (s *ChallengeStore) Issue(userKey string) ([]byte, error) {
	if s == nil || userKey == "" {
		return nil, ErrPasskeyInvalid
	}
	challenge := make([]byte, challengeSizeBytes)
	if _, err := rand.Read(challenge); err != nil {
		return nil, err
	}

	now := s.currentTime()
	expiresAt := now.Add(s.ttl)

	s.mu.Lock()
	defer s.mu.Unlock()

	if existing, ok := s.entries[userKey]; ok {
		existing.challenge = challenge
		existing.expiresAt = expiresAt
		s.order.MoveToFront(existing.elem)
	} else {
		s.evictForCapacityLocked(now)
		entry := &challengeEntry{
			userKey:   userKey,
			challenge: challenge,
			expiresAt: expiresAt,
		}
		entry.elem = s.order.PushFront(entry)
		s.entries[userKey] = entry
	}

	return cloneBytes(challenge), nil
}

// Consume verifies challenge against the stored challenge for userKey using
// constant-time comparison, enforcing expiry and one-time consumption.
//
// Returns ErrChallengeNotFound if no challenge is stored for userKey (including
// replay attempts after a prior successful Consume), ErrChallengeExpired if the
// challenge has passed its TTL, or ErrPasskeyInvalid if the challenge bytes do
// not match.
func (s *ChallengeStore) Consume(userKey string, challenge []byte) error {
	if s == nil || userKey == "" {
		return ErrChallengeNotFound
	}
	now := s.currentTime()

	s.mu.Lock()
	defer s.mu.Unlock()

	entry, ok := s.entries[userKey]
	if !ok {
		return ErrChallengeNotFound
	}
	if !now.Before(entry.expiresAt) {
		s.order.Remove(entry.elem)
		delete(s.entries, userKey)
		return ErrChallengeExpired
	}
	if len(challenge) == 0 || subtle.ConstantTimeCompare(entry.challenge, challenge) != 1 {
		return ErrPasskeyInvalid
	}

	s.order.Remove(entry.elem)
	delete(s.entries, userKey)
	return nil
}

// Len returns the number of challenges currently tracked in memory.
func (s *ChallengeStore) Len() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	n := len(s.entries)
	s.mu.Unlock()
	return n
}

// Prune removes all expired challenges and returns the count removed.
func (s *ChallengeStore) Prune() int {
	if s == nil {
		return 0
	}
	now := s.currentTime()
	s.mu.Lock()
	removed := s.pruneLocked(now)
	s.mu.Unlock()
	return removed
}

func (s *ChallengeStore) pruneLocked(now time.Time) int {
	removed := 0
	for elem := s.order.Back(); elem != nil; {
		prev := elem.Prev()
		entry := elem.Value.(*challengeEntry)
		if !now.Before(entry.expiresAt) {
			s.order.Remove(elem)
			delete(s.entries, entry.userKey)
			removed++
		}
		elem = prev
	}
	return removed
}

func (s *ChallengeStore) evictForCapacityLocked(now time.Time) {
	if len(s.entries) < s.maxEntries {
		return
	}
	s.pruneLocked(now)
	for len(s.entries) >= s.maxEntries {
		oldest := s.order.Back()
		if oldest == nil {
			break
		}
		entry := oldest.Value.(*challengeEntry)
		s.order.Remove(oldest)
		delete(s.entries, entry.userKey)
	}
}

// NewPasskeyCreateOptions constructs validated PasskeyCreateOptions with
// sensible WebAuthn defaults (60s timeout, preferred resident key and user verification).
func NewPasskeyCreateOptions(rp PasskeyRP, user PasskeyUser, challenge []byte, excludeCredentials ...PasskeyDescriptor) (PasskeyCreateOptions, error) {
	if user.DisplayName == "" {
		user.DisplayName = user.Name
	}
	opts := PasskeyCreateOptions{
		RP: rp,
		User: PasskeyUser{
			ID:          cloneBytes(user.ID),
			Name:        user.Name,
			DisplayName: user.DisplayName,
		},
		Challenge:          cloneBytes(challenge),
		TimeoutMS:          defaultPasskeyTimeoutMS,
		ExcludeCredentials: clonePasskeyDescriptors(excludeCredentials),
		ResidentKey:        "preferred",
		UserVerification:   "preferred",
	}
	if err := ValidatePasskeyCreateOptions(opts); err != nil {
		return PasskeyCreateOptions{}, err
	}
	return opts, nil
}

// NewPasskeyRequestOptions constructs validated PasskeyRequestOptions with
// sensible WebAuthn defaults (60s timeout, preferred user verification).
func NewPasskeyRequestOptions(rpID string, challenge []byte, allowCredentials ...PasskeyDescriptor) (PasskeyRequestOptions, error) {
	opts := PasskeyRequestOptions{
		RPID:             rpID,
		Challenge:        cloneBytes(challenge),
		TimeoutMS:        defaultPasskeyTimeoutMS,
		AllowCredentials: clonePasskeyDescriptors(allowCredentials),
		UserVerification: "preferred",
	}
	if err := ValidatePasskeyRequestOptions(opts); err != nil {
		return PasskeyRequestOptions{}, err
	}
	return opts, nil
}

// BuildCreateOptions issues a fresh challenge for userKey and returns validated
// PasskeyCreateOptions ready to send to the client.
func (s *ChallengeStore) BuildCreateOptions(userKey string, rp PasskeyRP, user PasskeyUser, excludeCredentials ...PasskeyDescriptor) (PasskeyCreateOptions, error) {
	if s == nil || userKey == "" {
		return PasskeyCreateOptions{}, ErrPasskeyInvalid
	}
	// Validate caller options before allocating/storing a challenge.
	preview := PasskeyCreateOptions{
		RP:                 rp,
		User:               user,
		Challenge:          make([]byte, challengeSizeBytes),
		TimeoutMS:          defaultPasskeyTimeoutMS,
		ExcludeCredentials: excludeCredentials,
		ResidentKey:        "preferred",
		UserVerification:   "preferred",
	}
	if err := ValidatePasskeyCreateOptions(preview); err != nil {
		return PasskeyCreateOptions{}, err
	}
	challenge, err := s.Issue(userKey)
	if err != nil {
		return PasskeyCreateOptions{}, err
	}
	return NewPasskeyCreateOptions(rp, user, challenge, excludeCredentials...)
}

// BuildRequestOptions issues a fresh challenge for userKey and returns validated
// PasskeyRequestOptions ready to send to the client.
func (s *ChallengeStore) BuildRequestOptions(userKey string, rpID string, allowCredentials ...PasskeyDescriptor) (PasskeyRequestOptions, error) {
	if s == nil || userKey == "" {
		return PasskeyRequestOptions{}, ErrPasskeyInvalid
	}
	if err := validatePasskeyDescriptors(allowCredentials); err != nil {
		return PasskeyRequestOptions{}, err
	}
	challenge, err := s.Issue(userKey)
	if err != nil {
		return PasskeyRequestOptions{}, err
	}
	return NewPasskeyRequestOptions(rpID, challenge, allowCredentials...)
}

type collectedClientData struct {
	Type        string `json:"type"`
	Challenge   string `json:"challenge"`
	Origin      string `json:"origin"`
	CrossOrigin bool   `json:"crossOrigin"`
}

// VerifyClientDataJSON parses and validates a WebAuthn CollectedClientData JSON
// payload per W3C WebAuthn Level 2/3:
//   - expectedType must be "webauthn.create" or "webauthn.get" and match data.type
//   - data.origin must exactly equal expectedOrigin
//   - data.challenge must decode as unpadded base64url and match expectedChallenge
//     in constant time
//   - data.crossOrigin must not be true
func VerifyClientDataJSON(clientDataJSON []byte, expectedType, expectedOrigin string, expectedChallenge []byte) error {
	if len(clientDataJSON) == 0 || expectedOrigin == "" || len(expectedChallenge) == 0 {
		return ErrPasskeyInvalid
	}
	if expectedType != WebAuthnTypeCreate && expectedType != WebAuthnTypeGet {
		return ErrPasskeyInvalid
	}

	var data collectedClientData
	if err := json.Unmarshal(clientDataJSON, &data); err != nil {
		return ErrPasskeyInvalid
	}

	if data.Type != expectedType {
		return ErrPasskeyInvalid
	}
	if data.Origin != expectedOrigin {
		return ErrPasskeyInvalid
	}
	if data.CrossOrigin {
		return ErrPasskeyInvalid
	}
	if data.Challenge == "" {
		return ErrPasskeyInvalid
	}

	decodedChallenge, err := DecodeBase64URL(data.Challenge)
	if err != nil {
		return ErrPasskeyInvalid
	}
	expectedB64 := EncodeBase64URL(expectedChallenge)
	if subtle.ConstantTimeCompare(decodedChallenge, expectedChallenge) != 1 ||
		subtle.ConstantTimeCompare([]byte(data.Challenge), []byte(expectedB64)) != 1 {
		return ErrPasskeyInvalid
	}
	return nil
}
