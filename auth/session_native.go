//go:build !js || !wasm

package auth

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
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
