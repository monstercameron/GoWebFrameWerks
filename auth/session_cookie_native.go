//go:build !js || !wasm

package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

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
