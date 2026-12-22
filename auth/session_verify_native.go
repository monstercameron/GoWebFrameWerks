//go:build !js || !wasm

package auth

import (
	"net/http"
	"time"
)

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
