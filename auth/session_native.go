//go:build !js || !wasm

package auth

import (
	"container/list"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	defaultCookieName = "fw_session"
	defaultCookieTTL  = 24 * time.Hour
	defaultCookiePath = "/"
	minSecretBytes    = 32
	maxCookieBytes    = 4096

	defaultLockoutMaxAttempts = 5
	defaultLockoutWindow      = 15 * time.Minute
	defaultLockoutBase        = time.Minute
	defaultLockoutMax         = time.Hour
	defaultLockoutMaxEntries  = 10000
)

var (
	// ErrInvalidSecret is returned when a cookie signing secret is shorter than 32 bytes.
	ErrInvalidSecret = errors.New("auth: cookie secret must be at least 32 bytes")
	// ErrInvalidToken is returned when a session cookie token is malformed or truncated.
	ErrInvalidToken = errors.New("auth: invalid session token")
	// ErrInvalidSignature is returned when HMAC-SHA256 verification fails.
	ErrInvalidSignature = errors.New("auth: invalid session signature")
	// ErrSessionExpired is returned when a decoded session is past ExpiresAt.
	ErrSessionExpired = errors.New("auth: session expired")
	// ErrCookieTooLarge is returned when an encoded or received session token exceeds 4096 bytes.
	ErrCookieTooLarge = errors.New("auth: session cookie exceeds 4096 bytes")
	// ErrInvalidSessionID is returned when storing a session with an empty ID.
	ErrInvalidSessionID = errors.New("auth: session ID must not be empty")
)

// CookieConfig configures HMAC-SHA256 signed HTTP session cookies.
type CookieConfig struct {
	// Name is the cookie name. Defaults to "fw_session".
	Name string
	// Secret is the primary HMAC-SHA256 signing key (minimum 32 bytes).
	Secret []byte
	// PreviousSecrets are optional prior signing keys (minimum 32 bytes each)
	// accepted during Decode/FromRequest for zero-downtime key rotation.
	PreviousSecrets [][]byte
	// TTL is the default session lifetime when Session.ExpiresAt is zero.
	// Defaults to 24h.
	TTL time.Duration
	// Path is the cookie Path attribute. Defaults to "/".
	Path string
	// Domain is the optional cookie Domain attribute.
	Domain string
	// SameSite is the cookie SameSite mode. Defaults to http.SameSiteLaxMode.
	SameSite http.SameSite
	// InsecureHTTP opts out of the Secure cookie flag for localhost HTTP
	// development only. Defaults to false (Secure: true).
	InsecureHTTP bool
	// Now optionally overrides the clock for deterministic testing.
	Now func() time.Time
}

// CookieCodec encodes, signs, verifies, and manages HTTP cookies for Session[U].
type CookieCodec[U any] struct {
	name            string
	secret          []byte
	previousSecrets [][]byte
	ttl             time.Duration
	path            string
	domain          string
	sameSite        http.SameSite
	insecureHTTP    bool
	now             func() time.Time
}

// NewCookieCodec validates cfg and constructs a CookieCodec[U].
func NewCookieCodec[U any](cfg CookieConfig) (*CookieCodec[U], error) {
	if len(cfg.Secret) < minSecretBytes {
		return nil, ErrInvalidSecret
	}
	prev := make([][]byte, 0, len(cfg.PreviousSecrets))
	for _, k := range cfg.PreviousSecrets {
		if len(k) < minSecretBytes {
			return nil, ErrInvalidSecret
		}
		cp := make([]byte, len(k))
		copy(cp, k)
		prev = append(prev, cp)
	}

	secretCopy := make([]byte, len(cfg.Secret))
	copy(secretCopy, cfg.Secret)

	name := cfg.Name
	if name == "" {
		name = defaultCookieName
	}
	ttl := cfg.TTL
	if ttl <= 0 {
		ttl = defaultCookieTTL
	}
	cookiePath := cfg.Path
	if cookiePath == "" {
		cookiePath = defaultCookiePath
	}
	sameSite := cfg.SameSite
	if sameSite == 0 || sameSite == http.SameSiteDefaultMode {
		sameSite = http.SameSiteLaxMode
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	return &CookieCodec[U]{
		name:            name,
		secret:          secretCopy,
		previousSecrets: prev,
		ttl:             ttl,
		path:            cookiePath,
		domain:          cfg.Domain,
		sameSite:        sameSite,
		insecureHTTP:    cfg.InsecureHTTP,
		now:             nowFn,
	}, nil
}

func (c *CookieCodec[U]) currentTime() time.Time {
	if c != nil && c.now != nil {
		return c.now()
	}
	return time.Now()
}

func signPayloadB64(secret []byte, payloadB64 string) []byte {
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(payloadB64))
	return mac.Sum(nil)
}

// Encode serializes s as JSON and signs it with HMAC-SHA256 in the wire format:
// base64url(payloadJSON) + "." + base64url(HMAC-SHA256(secret, payloadB64)).
// If s.ExpiresAt is zero, it defaults to now + cfg.TTL.
func (c *CookieCodec[U]) Encode(s Session[U]) (string, error) {
	if c == nil || len(c.secret) < minSecretBytes {
		return "", ErrInvalidSecret
	}
	if s.ExpiresAt.IsZero() && c.ttl > 0 {
		s.ExpiresAt = c.currentTime().Add(c.ttl)
	}
	payloadJSON, err := json.Marshal(s)
	if err != nil {
		return "", err
	}
	payloadB64 := base64.RawURLEncoding.EncodeToString(payloadJSON)
	sig := signPayloadB64(c.secret, payloadB64)
	sigB64 := base64.RawURLEncoding.EncodeToString(sig)

	token := payloadB64 + "." + sigB64
	if len(token) > maxCookieBytes {
		return "", ErrCookieTooLarge
	}
	return token, nil
}

// Decode verifies the HMAC-SHA256 signature (in constant time via hmac.Equal,
// trying Secret and then PreviousSecrets), rejects oversized, malformed,
// truncated, tampered, or expired tokens, and returns the decoded Session[U].
func (c *CookieCodec[U]) Decode(val string) (Session[U], error) {
	var zero Session[U]
	if c == nil || len(c.secret) < minSecretBytes {
		return zero, ErrInvalidSecret
	}
	if len(val) > maxCookieBytes {
		return zero, ErrCookieTooLarge
	}
	if val == "" {
		return zero, ErrInvalidToken
	}

	payloadB64, sigB64, ok := strings.Cut(val, ".")
	if !ok || payloadB64 == "" || sigB64 == "" || strings.Contains(sigB64, ".") {
		return zero, ErrInvalidToken
	}

	sigBytes, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil || len(sigBytes) != sha256.Size {
		return zero, ErrInvalidToken
	}

	verified := hmac.Equal(sigBytes, signPayloadB64(c.secret, payloadB64))
	if !verified {
		for _, prev := range c.previousSecrets {
			if hmac.Equal(sigBytes, signPayloadB64(prev, payloadB64)) {
				verified = true
				break
			}
		}
	}
	if !verified {
		return zero, ErrInvalidSignature
	}

	payloadJSON, err := base64.RawURLEncoding.DecodeString(payloadB64)
	if err != nil {
		return zero, ErrInvalidToken
	}

	var sess Session[U]
	if err := json.Unmarshal(payloadJSON, &sess); err != nil {
		return zero, ErrInvalidToken
	}

	if !sess.ExpiresAt.IsZero() && !c.currentTime().Before(sess.ExpiresAt) {
		return zero, ErrSessionExpired
	}
	return sess, nil
}

// SetCookie signs s and writes an HttpOnly, SameSite, Secure (unless
// InsecureHTTP is true) session cookie to w.
func (c *CookieCodec[U]) SetCookie(w http.ResponseWriter, s Session[U]) error {
	if c == nil || len(c.secret) < minSecretBytes {
		return ErrInvalidSecret
	}
	now := c.currentTime()
	if s.ExpiresAt.IsZero() && c.ttl > 0 {
		s.ExpiresAt = now.Add(c.ttl)
	}
	val, err := c.Encode(s)
	if err != nil {
		return err
	}

	d := s.ExpiresAt.Sub(now)
	maxAge := int(d / time.Second)
	if d > 0 && maxAge == 0 {
		maxAge = 1
	} else if d <= 0 {
		maxAge = -1
	}

	http.SetCookie(w, &http.Cookie{
		Name:     c.name,
		Value:    val,
		Path:     c.path,
		Domain:   c.domain,
		Expires:  s.ExpiresAt.UTC(),
		MaxAge:   maxAge,
		Secure:   !c.insecureHTTP,
		HttpOnly: true,
		SameSite: c.sameSite,
	})
	return nil
}

// ClearCookie expires and clears the session cookie on w.
func (c *CookieCodec[U]) ClearCookie(w http.ResponseWriter) {
	if c == nil || w == nil {
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     c.name,
		Value:    "",
		Path:     c.path,
		Domain:   c.domain,
		Expires:  time.Unix(0, 0).UTC(),
		MaxAge:   -1,
		Secure:   !c.insecureHTTP,
		HttpOnly: true,
		SameSite: c.sameSite,
	})
}

// FromRequest reads and verifies the session cookie from r.
func (c *CookieCodec[U]) FromRequest(r *http.Request) (Session[U], bool) {
	var zero Session[U]
	if c == nil || r == nil {
		return zero, false
	}
	cookie, err := r.Cookie(c.name)
	if err != nil || cookie == nil {
		return zero, false
	}
	sess, err := c.Decode(cookie.Value)
	if err != nil {
		return zero, false
	}
	return sess, true
}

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

// LockoutConfig configures brute-force / failed-login AccountLockout behavior.
type LockoutConfig struct {
	// MaxAttempts is the number of failures within Window that triggers a lockout.
	// Defaults to 5 when <= 0.
	MaxAttempts int
	// Window is the rolling duration in which failures accumulate before resetting.
	// Defaults to 15m when <= 0.
	Window time.Duration
	// BaseLockout is the initial lockout duration upon reaching MaxAttempts.
	// Defaults to 1m when <= 0.
	BaseLockout time.Duration
	// MaxLockout caps exponential backoff lockout durations.
	// Defaults to 1h when <= 0 (or BaseLockout if BaseLockout > MaxLockout).
	MaxLockout time.Duration
	// MaxEntries bounds the maximum number of keys tracked in memory.
	// Defaults to 10000 when <= 0.
	MaxEntries int
	// Now optionally overrides the clock for deterministic testing.
	Now func() time.Time
}

type lockoutEntry struct {
	key          string
	attempts     int
	windowStart  time.Time
	lockoutCount int
	lockedUntil  time.Time
	lastSeen     time.Time
	elem         *list.Element
}

// AccountLockout is a thread-safe, memory-bounded brute-force failed-login
// tracker with exponential backoff lockouts.
type AccountLockout struct {
	maxAttempts int
	window      time.Duration
	baseLockout time.Duration
	maxLockout  time.Duration
	maxEntries  int
	now         func() time.Time

	mu      sync.Mutex
	entries map[string]*lockoutEntry
	order   *list.List // front = most recently touched, back = oldest
}

// NewAccountLockout constructs an AccountLockout with normalized defaults.
func NewAccountLockout(cfg LockoutConfig) *AccountLockout {
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = defaultLockoutMaxAttempts
	}
	if cfg.Window <= 0 {
		cfg.Window = defaultLockoutWindow
	}
	if cfg.BaseLockout <= 0 {
		cfg.BaseLockout = defaultLockoutBase
	}
	if cfg.MaxLockout <= 0 {
		cfg.MaxLockout = defaultLockoutMax
	}
	if cfg.MaxLockout < cfg.BaseLockout {
		cfg.MaxLockout = cfg.BaseLockout
	}
	if cfg.MaxEntries <= 0 {
		cfg.MaxEntries = defaultLockoutMaxEntries
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &AccountLockout{
		maxAttempts: cfg.MaxAttempts,
		window:      cfg.Window,
		baseLockout: cfg.BaseLockout,
		maxLockout:  cfg.MaxLockout,
		maxEntries:  cfg.MaxEntries,
		now:         nowFn,
		entries:     make(map[string]*lockoutEntry),
		order:       list.New(),
	}
}

// Check reports whether key is currently locked out and the remaining duration
// until it may retry.
func (a *AccountLockout) Check(key string) (locked bool, retryAfter time.Duration) {
	if a == nil || key == "" {
		return false, 0
	}
	now := a.now()
	a.mu.Lock()
	defer a.mu.Unlock()

	entry, ok := a.entries[key]
	if !ok {
		return false, 0
	}
	if !entry.lockedUntil.IsZero() && now.Before(entry.lockedUntil) {
		return true, entry.lockedUntil.Sub(now)
	}
	if a.isEntryExpiredLocked(entry, now) {
		a.order.Remove(entry.elem)
		delete(a.entries, key)
	}
	return false, 0
}

// RecordFailure records a failed authentication attempt for key. Once
// MaxAttempts failures occur within Window, key is locked with exponential
// backoff starting at BaseLockout and capped at MaxLockout.
func (a *AccountLockout) RecordFailure(key string) (locked bool, retryAfter time.Duration) {
	if a == nil || key == "" {
		return false, 0
	}
	now := a.now()
	a.mu.Lock()
	defer a.mu.Unlock()

	entry, ok := a.entries[key]
	if ok {
		// If currently locked, keep active lockout without weakening it.
		if !entry.lockedUntil.IsZero() && now.Before(entry.lockedUntil) {
			entry.lastSeen = now
			a.order.MoveToFront(entry.elem)
			return true, entry.lockedUntil.Sub(now)
		}
		if a.isEntryExpiredLocked(entry, now) {
			entry.attempts = 0
			entry.lockoutCount = 0
			entry.lockedUntil = time.Time{}
			entry.windowStart = now
		}
		entry.lastSeen = now
		a.order.MoveToFront(entry.elem)
	} else {
		a.evictForCapacityLocked(now)
		entry = &lockoutEntry{
			key:         key,
			windowStart: now,
			lastSeen:    now,
		}
		entry.elem = a.order.PushFront(entry)
		a.entries[key] = entry
	}

	entry.attempts++
	if entry.attempts >= a.maxAttempts {
		entry.lockoutCount++
		dur := a.lockoutDuration(entry.lockoutCount)
		entry.lockedUntil = now.Add(dur)
		return true, dur
	}
	return false, 0
}

// RecordSuccess clears all failure and lockout state for key.
func (a *AccountLockout) RecordSuccess(key string) {
	if a == nil || key == "" {
		return
	}
	a.mu.Lock()
	if entry, ok := a.entries[key]; ok {
		a.order.Remove(entry.elem)
		delete(a.entries, key)
	}
	a.mu.Unlock()
}

// Len returns the number of keys currently tracked in memory.
func (a *AccountLockout) Len() int {
	if a == nil {
		return 0
	}
	a.mu.Lock()
	n := len(a.entries)
	a.mu.Unlock()
	return n
}

func (a *AccountLockout) isEntryExpiredLocked(entry *lockoutEntry, now time.Time) bool {
	if !entry.lockedUntil.IsZero() {
		if now.Before(entry.lockedUntil) {
			return false
		}
		return !now.Before(entry.lockedUntil.Add(a.window))
	}
	return !now.Before(entry.windowStart.Add(a.window))
}

func (a *AccountLockout) evictForCapacityLocked(now time.Time) {
	if len(a.entries) < a.maxEntries {
		return
	}
	for elem := a.order.Back(); elem != nil; {
		prev := elem.Prev()
		entry := elem.Value.(*lockoutEntry)
		if a.isEntryExpiredLocked(entry, now) {
			a.order.Remove(elem)
			delete(a.entries, entry.key)
		}
		elem = prev
	}
	for len(a.entries) >= a.maxEntries {
		oldest := a.order.Back()
		if oldest == nil {
			break
		}
		entry := oldest.Value.(*lockoutEntry)
		a.order.Remove(oldest)
		delete(a.entries, entry.key)
	}
}

func (a *AccountLockout) lockoutDuration(lockoutCount int) time.Duration {
	d := a.baseLockout
	for i := 1; i < lockoutCount; i++ {
		if d >= a.maxLockout || d > a.maxLockout/2 {
			return a.maxLockout
		}
		d *= 2
	}
	if d > a.maxLockout {
		return a.maxLockout
	}
	return d
}
