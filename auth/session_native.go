//go:build !js || !wasm

package auth

import (
	"container/list"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/ratelimit"
)

const (
	defaultCookieName  = "fw_session"
	defaultCookieTTL   = 24 * time.Hour
	defaultCookiePath  = "/"
	minSecretBytes     = 32
	maxCookieBytes     = 4096
	cookieTokenVersion = "v2"
	cookieAEADDomain   = "fw-cookie-session-aes256gcm-v1:"

	defaultLockoutMaxAttempts = 5
	defaultLockoutWindow      = 15 * time.Minute
	defaultLockoutBase        = time.Minute
	defaultLockoutMax         = time.Hour
	defaultLockoutMaxEntries  = 10000
	defaultLockoutIPRate      = 1.0
	defaultLockoutIPBurst     = 10
	noIPLockoutBucket         = "__no_ip__"
)

var (
	// ErrInvalidSecret is returned when a cookie key secret is shorter than 32 bytes.
	ErrInvalidSecret = errors.New("auth: cookie secret must be at least 32 bytes")
	// ErrInvalidToken is returned when a session cookie token is malformed or truncated.
	ErrInvalidToken = errors.New("auth: invalid session token")
	// ErrInvalidSignature is returned when AEAD authentication fails or the token is tampered/unencrypted.
	ErrInvalidSignature = errors.New("auth: invalid session signature")
	// ErrSessionExpired is returned when a decoded session is past ExpiresAt.
	ErrSessionExpired = errors.New("auth: session expired")
	// ErrSessionRevoked is returned when a session has been revoked or removed from its SessionStore.
	ErrSessionRevoked = errors.New("auth: session revoked")
	// ErrCookieTooLarge is returned when an encoded or received session token exceeds 4096 bytes.
	ErrCookieTooLarge = errors.New("auth: session cookie exceeds 4096 bytes")
	// ErrInvalidSessionID is returned when storing or revoking a session with an empty ID.
	ErrInvalidSessionID = errors.New("auth: session ID must not be empty")
)

// CookieConfig configures AES-256-GCM authenticated-encrypted HTTP session cookies.
type CookieConfig struct {
	// Name is the cookie name. Defaults to "fw_session".
	Name string
	// Secret is the primary secret key material (minimum 32 bytes) from which
	// the AES-256-GCM key is derived via domain-separated SHA-256.
	Secret []byte
	// PreviousSecrets are optional prior secrets (minimum 32 bytes each)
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
	// Logger optionally receives structured security events (invalid/tampered
	// cookie signatures, expired tokens, revoked sessions).
	Logger *slog.Logger
}

// CookieCodec encrypts, authenticates, verifies, and manages HTTP cookies for
// Session[U] using AES-256-GCM.
//
// Bind a SessionStore[U] via WithSessionStore to enable server-side session
// tracking and immediate revocation on Logout/Revoke/store.Delete; even without
// a store, Revoke and Logout invalidate stolen cookies in memory until expiry.
type CookieCodec[U any] struct {
	name          string
	aead          cipher.AEAD
	previousAEADs []cipher.AEAD
	ttl           time.Duration
	path          string
	domain        string
	sameSite      http.SameSite
	insecureHTTP  bool
	now           func() time.Time
	logger        atomic.Pointer[slog.Logger]

	storeMu   sync.RWMutex
	store     SessionStore[U]
	revoked   map[string]time.Time
	revokeOps uint64
}

func deriveCookieAEAD(secret []byte) (cipher.AEAD, error) {
	var (
		aead cipher.AEAD
		err  error
	)
	runSecret(func() {
		h := sha256.New()
		_, _ = h.Write([]byte(cookieAEADDomain))
		_, _ = h.Write(secret)
		key := h.Sum(nil) // 32 bytes -> AES-256
		var block cipher.Block
		block, err = aes.NewCipher(key)
		if err != nil {
			return
		}
		aead, err = cipher.NewGCM(block)
	})
	return aead, err
}

// NewCookieCodec validates cfg and constructs an AES-256-GCM CookieCodec[U].
func NewCookieCodec[U any](cfg CookieConfig) (*CookieCodec[U], error) {
	if len(cfg.Secret) < minSecretBytes {
		return nil, ErrInvalidSecret
	}
	primaryAEAD, err := deriveCookieAEAD(cfg.Secret)
	if err != nil {
		return nil, err
	}
	prevAEADs := make([]cipher.AEAD, 0, len(cfg.PreviousSecrets))
	for _, k := range cfg.PreviousSecrets {
		if len(k) < minSecretBytes {
			return nil, ErrInvalidSecret
		}
		a, err := deriveCookieAEAD(k)
		if err != nil {
			return nil, err
		}
		prevAEADs = append(prevAEADs, a)
	}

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

	codec := &CookieCodec[U]{
		name:          name,
		aead:          primaryAEAD,
		previousAEADs: prevAEADs,
		ttl:           ttl,
		path:          cookiePath,
		domain:        cfg.Domain,
		sameSite:      sameSite,
		insecureHTTP:  cfg.InsecureHTTP,
		now:           nowFn,
	}
	codec.SetLogger(cfg.Logger)
	return codec, nil
}

// SetLogger attaches or clears a structured *slog.Logger for cookie session
// security rejection events. It is safe for concurrent use.
func (c *CookieCodec[U]) SetLogger(l *slog.Logger) {
	if c == nil {
		return
	}
	c.logger.Store(l)
}

func hashSubject(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}

func retryAfterSec(d time.Duration) int {
	if d <= 0 {
		return 0
	}
	secs := int(d / time.Second)
	if d%time.Second != 0 {
		secs++
	}
	return secs
}

func sessionRejectReason(err error) string {
	switch {
	case errors.Is(err, ErrInvalidSignature):
		return "invalid_signature"
	case errors.Is(err, ErrSessionRevoked):
		return "revoked"
	case errors.Is(err, ErrSessionExpired):
		return "expired"
	case errors.Is(err, ErrCookieTooLarge):
		return "cookie_too_large"
	case errors.Is(err, ErrInvalidToken):
		return "invalid_token"
	default:
		return "error"
	}
}

func (c *CookieCodec[U]) logRejected(ctx context.Context, reason, sessionID string) {
	if c == nil {
		return
	}
	l := c.logger.Load()
	if l == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if sessionID != "" {
		l.WarnContext(ctx, "auth session rejected",
			"event", "auth_session_rejected",
			"reason", reason,
			"cookie", c.name,
			"session_hash", hashSubject(sessionID),
		)
		return
	}
	l.WarnContext(ctx, "auth session rejected",
		"event", "auth_session_rejected",
		"reason", reason,
		"cookie", c.name,
	)
}

// WithSessionStore binds a server-side SessionStore[U] to c and returns c.
// When configured, SetCookie/SetCookieContext persists the session in store,
// FromRequest/VerifyRequest verifies the session still exists and has not been
// revoked or expired in store, and Revoke/Logout deletes it from store so
// stolen cookies are immediately invalidated.
func (c *CookieCodec[U]) WithSessionStore(store SessionStore[U]) *CookieCodec[U] {
	if c == nil {
		return nil
	}
	c.storeMu.Lock()
	c.store = store
	c.storeMu.Unlock()
	return c
}

func (c *CookieCodec[U]) sessionStore() SessionStore[U] {
	if c == nil {
		return nil
	}
	c.storeMu.RLock()
	st := c.store
	c.storeMu.RUnlock()
	return st
}

func (c *CookieCodec[U]) currentTime() time.Time {
	if c != nil && c.now != nil {
		return c.now()
	}
	return time.Now()
}

// Encode serializes s as JSON and seals it with AES-256-GCM using a fresh
// 12-byte CSPRNG nonce in the opaque wire format:
// "v2." + base64url(nonce || ciphertext || tag).
// If s.ExpiresAt is zero, it defaults to now + cfg.TTL.
func (c *CookieCodec[U]) Encode(s Session[U]) (string, error) {
	if c == nil || c.aead == nil {
		return "", ErrInvalidSecret
	}
	if s.ExpiresAt.IsZero() && c.ttl > 0 {
		s.ExpiresAt = c.currentTime().Add(c.ttl)
	}
	payloadJSON, err := json.Marshal(s)
	if err != nil {
		return "", err
	}

	nonceSize := c.aead.NonceSize()
	buf := make([]byte, nonceSize, nonceSize+len(payloadJSON)+c.aead.Overhead())
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	var sealed []byte
	runSecret(func() {
		sealed = c.aead.Seal(buf, buf[:nonceSize], payloadJSON, []byte(cookieTokenVersion))
	})

	token := cookieTokenVersion + "." + base64.RawURLEncoding.EncodeToString(sealed)
	if len(token) > maxCookieBytes {
		return "", ErrCookieTooLarge
	}
	return token, nil
}

// Decode decrypts and authenticates an AES-256-GCM session token (trying
// Secret and then PreviousSecrets), rejects oversized, malformed, truncated,
// plaintext/unencrypted, tampered, or expired tokens, and returns the decoded
// Session[U].
// isBase64URLToken checks that s is non-empty and contains only raw base64url
// alphabet bytes. Go's encoding/base64 ignores embedded CR/LF even in Strict mode.
func isBase64URLToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		b := s[i]
		if (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '-' || b == '_' {
			continue
		}
		return false
	}
	return true
}

func (c *CookieCodec[U]) Decode(val string) (Session[U], error) {
	sess, err := c.decode(val)
	if err != nil {
		c.logRejected(context.Background(), sessionRejectReason(err), "")
	}
	return sess, err
}

func (c *CookieCodec[U]) decode(val string) (Session[U], error) {
	var zero Session[U]
	if c == nil || c.aead == nil {
		return zero, ErrInvalidSecret
	}
	if len(val) > maxCookieBytes {
		return zero, ErrCookieTooLarge
	}
	if val == "" {
		return zero, ErrInvalidToken
	}

	prefix, bodyB64, ok := strings.Cut(val, ".")
	if !ok || prefix == "" || bodyB64 == "" || strings.Contains(bodyB64, ".") {
		return zero, ErrInvalidToken
	}

	if !isBase64URLToken(bodyB64) {
		return zero, ErrInvalidToken
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(bodyB64)
	if err != nil || len(raw) < c.aead.NonceSize()+c.aead.Overhead() {
		return zero, ErrInvalidToken
	}
	if prefix != cookieTokenVersion {
		return zero, ErrInvalidSignature
	}

	nonceSize := c.aead.NonceSize()
	nonce := raw[:nonceSize]
	ciphertext := raw[nonceSize:]
	aad := []byte(cookieTokenVersion)

	var (
		payloadJSON []byte
		openErr     error
	)
	runSecret(func() {
		payloadJSON, openErr = c.aead.Open(nil, nonce, ciphertext, aad)
		if openErr != nil {
			for _, prev := range c.previousAEADs {
				payloadJSON, openErr = prev.Open(nil, nonce, ciphertext, aad)
				if openErr == nil {
					break
				}
			}
		}
	})
	if openErr != nil {
		return zero, ErrInvalidSignature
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

// SetCookie encrypts s, persists it in the configured SessionStore (if any),
// and writes an HttpOnly, SameSite, Secure (unless InsecureHTTP is true)
// session cookie to w.
func (c *CookieCodec[U]) SetCookie(w http.ResponseWriter, s Session[U]) error {
	return c.SetCookieContext(context.Background(), w, s)
}

// SetCookieContext behaves like SetCookie while propagating ctx to any bound
// SessionStore.
func (c *CookieCodec[U]) SetCookieContext(ctx context.Context, w http.ResponseWriter, s Session[U]) error {
	if c == nil || c.aead == nil {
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

	if store := c.sessionStore(); store != nil {
		if s.ID == "" {
			return ErrInvalidSessionID
		}
		if err := store.Put(ctx, s); err != nil {
			return err
		}
	}
	if s.ID != "" {
		c.clearRevocation(s.ID)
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
// To also revoke the session server-side so a stolen cookie can no longer be
// replayed, use Logout(w, r) or Revoke(ctx, sessionID).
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

// Revoke immediately invalidates sessionID so subsequent FromRequest and
// VerifyRequest calls reject any previously issued cookie bearing that ID.
// When a SessionStore is bound, Revoke deletes sessionID from the store;
// otherwise it records sessionID in the codec's in-memory revocation table
// until the codec's TTL elapses.
func (c *CookieCodec[U]) Revoke(ctx context.Context, sessionID string) error {
	if c == nil {
		return ErrInvalidSecret
	}
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if sessionID == "" {
		return ErrInvalidSessionID
	}
	if store := c.sessionStore(); store != nil {
		if err := store.Delete(ctx, sessionID); err != nil {
			return err
		}
		return nil
	}
	c.recordRevocation(sessionID, c.currentTime().Add(c.ttl))
	return nil
}

// Logout clears the session cookie on w and immediately revokes the session
// carried by r (if present and valid) so a stolen copy of the cookie cannot
// be replayed.
func (c *CookieCodec[U]) Logout(w http.ResponseWriter, r *http.Request) error {
	if c == nil {
		return nil
	}
	c.ClearCookie(w)
	if r == nil {
		return nil
	}
	cookie, err := r.Cookie(c.name)
	if err != nil || cookie == nil {
		return nil
	}
	sess, err := c.decode(cookie.Value)
	if err != nil || sess.ID == "" {
		return nil
	}
	if store := c.sessionStore(); store != nil {
		return store.Delete(r.Context(), sess.ID)
	}
	until := sess.ExpiresAt
	now := c.currentTime()
	if until.IsZero() || !now.Before(until) {
		until = now.Add(c.ttl)
	}
	c.recordRevocation(sess.ID, until)
	return nil
}

func (c *CookieCodec[U]) recordRevocation(sessionID string, until time.Time) {
	now := c.currentTime()
	c.storeMu.Lock()
	defer c.storeMu.Unlock()
	if c.revoked == nil {
		c.revoked = make(map[string]time.Time)
	}
	c.revokeOps++
	if c.revokeOps%64 == 0 {
		for id, exp := range c.revoked {
			if !now.Before(exp) {
				delete(c.revoked, id)
			}
		}
	}
	c.revoked[sessionID] = until
}

func (c *CookieCodec[U]) clearRevocation(sessionID string) {
	c.storeMu.Lock()
	if c.revoked != nil {
		delete(c.revoked, sessionID)
	}
	c.storeMu.Unlock()
}

func (c *CookieCodec[U]) isRevoked(sessionID string, now time.Time) bool {
	if sessionID == "" {
		return false
	}
	c.storeMu.Lock()
	defer c.storeMu.Unlock()
	if c.revoked == nil {
		return false
	}
	exp, ok := c.revoked[sessionID]
	if !ok {
		return false
	}
	if !now.Before(exp) {
		delete(c.revoked, sessionID)
		return false
	}
	return true
}

// VerifyRequest reads, decrypts, and validates the session cookie from r,
// returning a typed error (ErrInvalidToken, ErrInvalidSignature,
// ErrSessionExpired, ErrSessionRevoked, etc.) on failure.
// When a SessionStore is bound, VerifyRequest confirms the session still
// exists and is unexpired in the store.
func (c *CookieCodec[U]) VerifyRequest(r *http.Request) (Session[U], error) {
	var zero Session[U]
	if c == nil || r == nil {
		return zero, ErrInvalidToken
	}
	cookie, err := r.Cookie(c.name)
	if err != nil || cookie == nil {
		return zero, ErrInvalidToken
	}
	sess, err := c.decode(cookie.Value)
	if err != nil {
		c.logRejected(r.Context(), sessionRejectReason(err), "")
		return zero, err
	}
	now := c.currentTime()
	if c.isRevoked(sess.ID, now) {
		c.logRejected(r.Context(), "revoked", sess.ID)
		return zero, ErrSessionRevoked
	}
	if store := c.sessionStore(); store != nil {
		if sess.ID == "" {
			c.logRejected(r.Context(), "revoked", "")
			return zero, ErrSessionRevoked
		}
		stored, ok, err := store.Get(r.Context(), sess.ID)
		if err != nil {
			return zero, err
		}
		if !ok {
			c.logRejected(r.Context(), "revoked", sess.ID)
			return zero, ErrSessionRevoked
		}
		if !stored.ExpiresAt.IsZero() && !now.Before(stored.ExpiresAt) {
			c.logRejected(r.Context(), "expired", sess.ID)
			return zero, ErrSessionExpired
		}
		return stored, nil
	}
	return sess, nil
}

// FromRequest reads, decrypts, and verifies the session cookie from r
// (including revocation and bound SessionStore validation).
func (c *CookieCodec[U]) FromRequest(r *http.Request) (Session[U], bool) {
	sess, err := c.VerifyRequest(r)
	if err != nil {
		var zero Session[U]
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

// LockoutFullTablePolicy controls how AccountLockout handles unknown account
// keys when all MaxEntries slots are occupied by actively locked entries.
// Actively locked accounts are never evicted under any policy (SEC-6).
type LockoutFullTablePolicy int

const (
	// LockoutFallbackIP (default) preserves all actively locked accounts while
	// preventing site-wide login denial of service: unknown keys under full-table
	// saturation are NOT globally locked out; instead per-IP rate limiting (with
	// IPv6 /64 grouping) throttles flooding IPs via CheckIP / RecordFailureIP /
	// CheckRequest / RecordFailureRequest while legitimate users on normal IPs
	// can still log in (SEC-12).
	LockoutFallbackIP LockoutFullTablePolicy = iota
	// LockoutFailOpen preserves all actively locked accounts and allows unknown
	// keys without global lockout or IP fallback throttling when the table is
	// 100% full of actively locked entries.
	LockoutFailOpen
	// LockoutFailClosed preserves all actively locked accounts and fails closed
	// for unknown keys until the earliest active lockout expires. Intended as an
	// explicit opt-in for high-security single-tenant deployments.
	LockoutFailClosed
)

// LockoutConfig configures brute-force / failed-login AccountLockout behavior.
//
// In production, call CheckRequest / RecordFailureRequest (or CheckIP /
// RecordFailureIP) so per-IP rate limiting throttles table-flooding IPs without
// locking out legitimate users under full-table saturation.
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
	// Actively locked entries are never evicted to make room for new keys;
	// FullTablePolicy controls how unknown keys are handled when all slots are
	// actively locked.
	MaxEntries int
	// FullTablePolicy controls behavior for unknown keys when all MaxEntries
	// slots are actively locked. Defaults to LockoutFallbackIP (zero value).
	FullTablePolicy LockoutFullTablePolicy
	// IPRate is the steady-state per-IP token refill rate (attempts/second)
	// used by LockoutFallbackIP. Defaults to 1.0 when <= 0.
	IPRate float64
	// IPBurst is the per-IP failure/fallback burst allowed before throttling
	// under LockoutFallbackIP. Defaults to 10 (or 2*MaxAttempts if larger) when <= 0.
	IPBurst int
	// TrustedProxyCIDRs optionally specifies trusted reverse-proxy CIDRs or IPs
	// for extracting client IPs from X-Forwarded-For in CheckRequest /
	// RecordFailureRequest. When empty, only r.RemoteAddr is used.
	TrustedProxyCIDRs []string
	// Now optionally overrides the clock for deterministic testing.
	Now func() time.Time
	// Logger optionally receives structured security events (account lockouts
	// and full-table fallback throttling).
	Logger *slog.Logger
}

type lockoutEntry struct {
	key          string
	attempts     int
	windowStart  time.Time
	lockoutCount int
	lockedUntil  time.Time
	lastSeen     time.Time
	inLockedList bool
	elem         *list.Element
}

// AccountLockout is a thread-safe, memory-bounded brute-force failed-login
// tracker with exponential backoff lockouts.
//
// Eviction policy (anti-flooding):
//   - Expired entries (elapsed lockouts past Window and stale attempt windows)
//     are swept first.
//   - If still at MaxEntries, only unlocked entries are evicted (oldest first).
//   - Actively locked entries (now < lockedUntil) are NEVER evicted (SEC-6).
//   - If the entire table is filled with actively locked entries, FullTablePolicy
//     determines handling for unknown keys: by default (LockoutFallbackIP),
//     unknown keys are NOT globally locked out and per-IP rate limiting (with
//     IPv6 /64 grouping) throttles flooding IPs (SEC-12).
type AccountLockout struct {
	maxAttempts     int
	window          time.Duration
	baseLockout     time.Duration
	maxLockout      time.Duration
	maxEntries      int
	fullTablePolicy LockoutFullTablePolicy
	ipLimiter       *ratelimit.Limiter
	ipKeyFn         func(*http.Request) string
	now             func() time.Time
	logger          atomic.Pointer[slog.Logger]

	mu             sync.Mutex
	entries        map[string]*lockoutEntry
	unlockedOrder  *list.List // front = most recently touched unlocked, back = oldest unlocked
	lockedOrder    *list.List // entries placed here when actively locked; never evicted while active
	minLockedUntil time.Time  // lower bound on earliest lockedUntil in lockedOrder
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
	policy := cfg.FullTablePolicy
	if policy != LockoutFallbackIP && policy != LockoutFailOpen && policy != LockoutFailClosed {
		policy = LockoutFallbackIP
	}
	var ipLimiter *ratelimit.Limiter
	if policy == LockoutFallbackIP {
		ipRate := cfg.IPRate
		if ipRate <= 0 {
			ipRate = defaultLockoutIPRate
		}
		ipBurst := cfg.IPBurst
		if ipBurst <= 0 {
			ipBurst = defaultLockoutIPBurst
			if cfg.MaxAttempts*2 > ipBurst {
				ipBurst = cfg.MaxAttempts * 2
			}
		}
		maxIPKeys := cfg.MaxEntries
		if maxIPKeys < defaultLockoutMaxEntries {
			maxIPKeys = defaultLockoutMaxEntries
		}
		ipLimiter = ratelimit.New(ratelimit.Config{
			RatePerSec: ipRate,
			Burst:      ipBurst,
			MaxKeys:    maxIPKeys,
		})
	}
	ipKeyFn := ratelimit.ClientIPKey
	if len(cfg.TrustedProxyCIDRs) > 0 {
		ipKeyFn = ratelimit.TrustedProxyKeyFunc(cfg.TrustedProxyCIDRs...)
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	al := &AccountLockout{
		maxAttempts:     cfg.MaxAttempts,
		window:          cfg.Window,
		baseLockout:     cfg.BaseLockout,
		maxLockout:      cfg.MaxLockout,
		maxEntries:      cfg.MaxEntries,
		fullTablePolicy: policy,
		ipLimiter:       ipLimiter,
		ipKeyFn:         ipKeyFn,
		now:             nowFn,
		entries:         make(map[string]*lockoutEntry),
		unlockedOrder:   list.New(),
		lockedOrder:     list.New(),
	}
	al.SetLogger(cfg.Logger)
	return al
}

// SetLogger attaches or clears a structured *slog.Logger for account lockout
// security events. It is safe for concurrent use.
func (a *AccountLockout) SetLogger(l *slog.Logger) {
	if a == nil {
		return
	}
	a.logger.Store(l)
}

func (p LockoutFullTablePolicy) String() string {
	switch p {
	case LockoutFailClosed:
		return "fail_closed"
	case LockoutFailOpen:
		return "fail_open"
	default:
		return "fallback_ip"
	}
}

func (a *AccountLockout) logTableFull(ipKey string, throttled bool, retry time.Duration) {
	if a == nil {
		return
	}
	if l := a.logger.Load(); l != nil {
		l.Warn("auth lockout table full",
			"event", "auth_lockout_table_full",
			"policy", a.fullTablePolicy.String(),
			"ip", ipKey,
			"throttled", throttled,
			"retry_after_sec", retryAfterSec(retry),
		)
	}
}

func isEntryLockedAt(entry *lockoutEntry, now time.Time) bool {
	return !entry.lockedUntil.IsZero() && now.Before(entry.lockedUntil)
}

func (a *AccountLockout) removeEntryLocked(entry *lockoutEntry) {
	if entry.elem != nil {
		if entry.inLockedList {
			a.lockedOrder.Remove(entry.elem)
			if a.lockedOrder.Len() == 0 {
				a.minLockedUntil = time.Time{}
			}
		} else {
			a.unlockedOrder.Remove(entry.elem)
		}
		entry.elem = nil
	}
	delete(a.entries, entry.key)
}

func (a *AccountLockout) moveToUnlockedLocked(entry *lockoutEntry) {
	if entry.inLockedList {
		if entry.elem != nil {
			a.lockedOrder.Remove(entry.elem)
			if a.lockedOrder.Len() == 0 {
				a.minLockedUntil = time.Time{}
			}
		}
		entry.inLockedList = false
		entry.elem = a.unlockedOrder.PushFront(entry)
	} else if entry.elem != nil {
		a.unlockedOrder.MoveToFront(entry.elem)
	} else {
		entry.elem = a.unlockedOrder.PushFront(entry)
	}
}

func (a *AccountLockout) moveToLockedLocked(entry *lockoutEntry) {
	if !entry.inLockedList {
		if entry.elem != nil {
			a.unlockedOrder.Remove(entry.elem)
		}
		entry.inLockedList = true
		entry.elem = a.lockedOrder.PushFront(entry)
	} else if entry.elem != nil {
		a.lockedOrder.MoveToFront(entry.elem)
	} else {
		entry.elem = a.lockedOrder.PushFront(entry)
	}
	if a.minLockedUntil.IsZero() || entry.lockedUntil.Before(a.minLockedUntil) {
		a.minLockedUntil = entry.lockedUntil
	}
}

func (a *AccountLockout) sweepLockedOrderLocked(now time.Time) {
	if a.lockedOrder.Len() == 0 {
		a.minLockedUntil = time.Time{}
		return
	}
	var newMin time.Time
	for elem := a.lockedOrder.Back(); elem != nil; {
		prev := elem.Prev()
		entry := elem.Value.(*lockoutEntry)
		if !isEntryLockedAt(entry, now) {
			a.lockedOrder.Remove(elem)
			entry.inLockedList = false
			entry.elem = nil
			if a.isEntryExpiredLocked(entry, now) {
				delete(a.entries, entry.key)
			} else {
				entry.elem = a.unlockedOrder.PushFront(entry)
			}
		} else if newMin.IsZero() || entry.lockedUntil.Before(newMin) {
			newMin = entry.lockedUntil
		}
		elem = prev
	}
	a.minLockedUntil = newMin
}

func (a *AccountLockout) saturatedRetryAfterLocked(now time.Time) (bool, time.Duration) {
	if len(a.entries) < a.maxEntries || a.unlockedOrder.Len() > 0 {
		return false, 0
	}
	// All maxEntries slots are in lockedOrder; sweep any newly expired lockouts.
	a.sweepLockedOrderLocked(now)
	if len(a.entries) < a.maxEntries || a.unlockedOrder.Len() > 0 {
		return false, 0
	}
	retry := a.baseLockout
	if !a.minLockedUntil.IsZero() && now.Before(a.minLockedUntil) {
		retry = a.minLockedUntil.Sub(now)
	}
	return true, retry
}

func (a *AccountLockout) requestIPKey(r *http.Request) string {
	if a == nil || r == nil {
		return ""
	}
	if a.ipKeyFn != nil {
		return a.ipKeyFn(r)
	}
	return ratelimit.ClientIPKey(r)
}

func (a *AccountLockout) handleSaturatedUnknown(ipKey string, now time.Time, satRetry time.Duration) (bool, time.Duration) {
	switch a.fullTablePolicy {
	case LockoutFailClosed:
		a.logTableFull(ipKey, true, satRetry)
		return true, satRetry
	case LockoutFailOpen:
		a.logTableFull(ipKey, false, 0)
		return false, 0
	default: // LockoutFallbackIP
		if a.ipLimiter == nil {
			// Never silently fail open if the fallback limiter is unavailable.
			a.logTableFull(ipKey, true, satRetry)
			return true, satRetry
		}
		limitKey := ipKey
		if limitKey == "" {
			// Route legacy callers without client IP through a dedicated
			// fallback bucket so full-table saturation never fails open (SEC-13).
			limitKey = noIPLockoutBucket
		}
		if allowed, retry := a.ipLimiter.AllowAt(limitKey, now); !allowed {
			a.logTableFull(limitKey, true, retry)
			return true, retry
		}
		a.logTableFull(limitKey, false, 0)
		return false, 0
	}
}

// Check reports whether key is currently locked out and the remaining duration
// until it may retry.
//
// When all MaxEntries slots are occupied by actively locked entries under the
// default LockoutFallbackIP policy, unknown keys are throttled through a shared
// fallback bucket ("__no_ip__") instead of failing open. Prefer CheckIP or
// CheckRequest in production for per-IP isolation so one flooding client cannot
// exhaust the shared fallback bucket for others.
func (a *AccountLockout) Check(key string) (locked bool, retryAfter time.Duration) {
	return a.checkWithIP(key, "")
}

// CheckIP reports whether accountKey is currently locked out or (under
// LockoutFallbackIP when all MaxEntries slots are actively locked) whether
// clientIP is currently throttled by the per-IP fallback rate limiter.
// IPv6 addresses are automatically grouped by /64 prefix.
func (a *AccountLockout) CheckIP(accountKey, clientIP string) (locked bool, retryAfter time.Duration) {
	return a.checkWithIP(accountKey, clientIP)
}

// CheckRequest extracts the client IP from r (respecting TrustedProxyCIDRs if
// configured, otherwise r.RemoteAddr) and delegates to CheckIP.
func (a *AccountLockout) CheckRequest(r *http.Request, accountKey string) (locked bool, retryAfter time.Duration) {
	return a.checkWithIP(accountKey, a.requestIPKey(r))
}

func (a *AccountLockout) checkWithIP(key, clientIP string) (locked bool, retryAfter time.Duration) {
	if a == nil || key == "" {
		return false, 0
	}
	now := a.now()
	ipKey := ""
	if clientIP != "" {
		ipKey = ratelimit.NormalizeIPKey(clientIP)
	}

	a.mu.Lock()
	entry, ok := a.entries[key]
	if ok {
		if isEntryLockedAt(entry, now) {
			retry := entry.lockedUntil.Sub(now)
			a.mu.Unlock()
			return true, retry
		}
		if a.isEntryExpiredLocked(entry, now) {
			a.removeEntryLocked(entry)
		} else if entry.inLockedList {
			a.moveToUnlockedLocked(entry)
		}
		a.mu.Unlock()
		return false, 0
	}

	saturated, satRetry := a.saturatedRetryAfterLocked(now)
	a.mu.Unlock()
	if !saturated {
		return false, 0
	}
	return a.handleSaturatedUnknown(ipKey, now, satRetry)
}

// RecordFailure records a failed authentication attempt for key. Once
// MaxAttempts failures occur within Window, key is locked with exponential
// backoff starting at BaseLockout and capped at MaxLockout.
//
// When all MaxEntries slots are occupied by actively locked entries under the
// default LockoutFallbackIP policy, unknown keys are throttled through a shared
// fallback bucket ("__no_ip__") instead of failing open. Prefer RecordFailureIP
// or RecordFailureRequest in production for per-IP isolation so one flooding
// client cannot exhaust the shared fallback bucket for others.
func (a *AccountLockout) RecordFailure(key string) (locked bool, retryAfter time.Duration) {
	return a.recordFailureWithIP(key, "")
}

// RecordFailureIP records a failed authentication attempt for accountKey from
// clientIP. Under LockoutFallbackIP, per-IP failure tokens are tracked (with
// IPv6 /64 grouping) so flooding IPs are throttled during full-table saturation
// while legitimate users on normal IPs remain able to authenticate.
func (a *AccountLockout) RecordFailureIP(accountKey, clientIP string) (locked bool, retryAfter time.Duration) {
	return a.recordFailureWithIP(accountKey, clientIP)
}

// RecordFailureRequest extracts the client IP from r (respecting
// TrustedProxyCIDRs if configured, otherwise r.RemoteAddr) and delegates to
// RecordFailureIP.
func (a *AccountLockout) RecordFailureRequest(r *http.Request, accountKey string) (locked bool, retryAfter time.Duration) {
	return a.recordFailureWithIP(accountKey, a.requestIPKey(r))
}

func (a *AccountLockout) recordFailureWithIP(key, clientIP string) (locked bool, retryAfter time.Duration) {
	if a == nil || key == "" {
		return false, 0
	}
	now := a.now()
	ipKey := ""
	if clientIP != "" {
		ipKey = ratelimit.NormalizeIPKey(clientIP)
	}
	var (
		ipChecked bool
		ipAllowed = true
		ipRetry   time.Duration
	)
	if a.fullTablePolicy == LockoutFallbackIP && ipKey != "" && a.ipLimiter != nil {
		ipChecked = true
		ipAllowed, ipRetry = a.ipLimiter.AllowAt(ipKey, now)
	}

	a.mu.Lock()
	entry, ok := a.entries[key]
	if ok {
		// If currently locked, keep active lockout without weakening it.
		if isEntryLockedAt(entry, now) {
			entry.lastSeen = now
			a.moveToLockedLocked(entry)
			retry := entry.lockedUntil.Sub(now)
			a.mu.Unlock()
			return true, retry
		}
		if a.isEntryExpiredLocked(entry, now) {
			entry.attempts = 0
			entry.lockoutCount = 0
			entry.lockedUntil = time.Time{}
			entry.windowStart = now
		}
		entry.lastSeen = now
		a.moveToUnlockedLocked(entry)
	} else {
		if !a.evictForCapacityLocked(now) {
			// Table is 100% full of actively locked entries; never evict them (SEC-6).
			satRetry := a.baseLockout
			if !a.minLockedUntil.IsZero() && now.Before(a.minLockedUntil) {
				satRetry = a.minLockedUntil.Sub(now)
			}
			a.mu.Unlock()
			if a.fullTablePolicy == LockoutFallbackIP && ipChecked {
				if !ipAllowed {
					a.logTableFull(ipKey, true, ipRetry)
					return true, ipRetry
				}
				a.logTableFull(ipKey, false, 0)
				return false, 0
			}
			return a.handleSaturatedUnknown(ipKey, now, satRetry)
		}
		entry = &lockoutEntry{
			key:         key,
			windowStart: now,
			lastSeen:    now,
		}
		entry.elem = a.unlockedOrder.PushFront(entry)
		a.entries[key] = entry
	}

	entry.attempts++
	if entry.attempts >= a.maxAttempts {
		entry.lockoutCount++
		lockoutCount := entry.lockoutCount
		dur := a.lockoutDuration(lockoutCount)
		entry.lockedUntil = now.Add(dur)
		a.moveToLockedLocked(entry)
		a.mu.Unlock()
		if l := a.logger.Load(); l != nil {
			l.Warn("auth account locked",
				"event", "auth_account_locked",
				"subject_hash", hashSubject(key),
				"lockout_count", lockoutCount,
				"retry_after_sec", retryAfterSec(dur),
			)
		}
		return true, dur
	}
	a.mu.Unlock()
	return false, 0
}

// RecordSuccess clears all failure and lockout state for key.
func (a *AccountLockout) RecordSuccess(key string) {
	if a == nil || key == "" {
		return
	}
	a.mu.Lock()
	if entry, ok := a.entries[key]; ok {
		a.removeEntryLocked(entry)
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

// evictForCapacityLocked ensures len(a.entries) < a.maxEntries without ever
// evicting an actively locked entry. Returns false if all MaxEntries slots are
// occupied by actively locked entries.
func (a *AccountLockout) evictForCapacityLocked(now time.Time) bool {
	if len(a.entries) < a.maxEntries {
		return true
	}

	// Pass 1a: Sweep elapsed entries in lockedOrder only if the earliest
	// tracked lockedUntil has arrived (O(1) skip when all locks are active).
	if a.lockedOrder.Len() > 0 && (a.minLockedUntil.IsZero() || !now.Before(a.minLockedUntil)) {
		a.sweepLockedOrderLocked(now)
	}
	if len(a.entries) < a.maxEntries {
		return true
	}

	// Pass 1b: Sweep expired entries from the oldest end of unlockedOrder.
	for elem := a.unlockedOrder.Back(); elem != nil; {
		prev := elem.Prev()
		entry := elem.Value.(*lockoutEntry)
		if a.isEntryExpiredLocked(entry, now) {
			a.removeEntryLocked(entry)
		} else {
			// unlockedOrder is ordered by lastSeen; stop scanning once we hit
			// a non-expired entry so flooding stays O(1) amortized.
			break
		}
		elem = prev
	}
	if len(a.entries) < a.maxEntries {
		return true
	}

	// Pass 2: Evict ONLY oldest unlocked entries until capacity is available.
	for len(a.entries) >= a.maxEntries {
		oldest := a.unlockedOrder.Back()
		if oldest == nil {
			// Every remaining entry is actively locked in lockedOrder.
			return false
		}
		entry := oldest.Value.(*lockoutEntry)
		a.removeEntryLocked(entry)
	}
	return true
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
