// Package auth provides reactive session state, route authentication guards,
// open-redirect-safe return URL validation, and (on native server targets)
// AES-256-GCM authenticated-encrypted cookie sessions with revocation, session
// stores, brute-force account lockout protection, and WebAuthn/Passkey
// verification.
package auth

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const upperHex = "0123456789ABCDEF"

// Session represents an authenticated user session shared across server and
// client (including js/wasm).
type Session[U any] struct {
	User      U         `json:"user"`
	ID        string    `json:"id"`
	ExpiresAt time.Time `json:"expires_at,omitempty"`
	CSRFToken string    `json:"csrf_token,omitempty"`
}

// Expired reports whether the session is expired at time now.
// A zero ExpiresAt never expires automatically.
func (s *Session[U]) Expired(now time.Time) bool {
	if s == nil {
		return true
	}
	if s.ExpiresAt.IsZero() {
		return false
	}
	return !now.Before(s.ExpiresAt)
}

// SessionState wraps a reactive *rx.Signal[*Session[U]] with convenience
// methods, derived authentication state, and type-safe rx context DI.
type SessionState[U any] struct {
	sig *rx.Signal[*Session[U]]
	now func() time.Time
}

// NewSessionState creates a reactive SessionState initialized with initial
// (which may be nil for an unauthenticated state).
func NewSessionState[U any](initial *Session[U]) *SessionState[U] {
	return &SessionState[U]{
		sig: rx.NewEqual(initial, func(a, b *Session[U]) bool {
			return a == nil && b == nil
		}),
		now: time.Now,
	}
}

// Signal returns the underlying reactive *rx.Signal[*Session[U]].
func (s *SessionState[U]) Signal() *rx.Signal[*Session[U]] {
	if s == nil {
		return nil
	}
	return s.sig
}

// Get returns the current session value without requiring a tracking token.
func (s *SessionState[U]) Get() *Session[U] {
	if s == nil || s.sig == nil {
		return nil
	}
	return s.sig.Peek()
}

// Peek reads the current session without subscribing to reactive dependencies.
func (s *SessionState[U]) Peek() *Session[U] {
	if s == nil || s.sig == nil {
		return nil
	}
	return s.sig.Peek()
}

// Track reads the current session and subscribes t's reactive computation.
func (s *SessionState[U]) Track(t *rx.Track) *Session[U] {
	if s == nil || s.sig == nil {
		return nil
	}
	if t == nil {
		return s.sig.Peek()
	}
	return s.sig.Get(t)
}

// Set replaces the active session and notifies reactive subscribers.
func (s *SessionState[U]) Set(sess *Session[U]) {
	if s == nil || s.sig == nil {
		return
	}
	s.sig.Set(sess)
}

// Clear resets the active session to nil (unauthenticated).
func (s *SessionState[U]) Clear() {
	if s == nil || s.sig == nil {
		return
	}
	s.sig.Set(nil)
}

func (s *SessionState[U]) currentTime() time.Time {
	if s != nil && s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *SessionState[U]) isAuthenticated(sess *Session[U]) bool {
	if sess == nil {
		return false
	}
	if sess.ExpiresAt.IsZero() {
		return true
	}
	return s.currentTime().Before(sess.ExpiresAt)
}

// Authenticated returns a reactive rx.Getter[bool] reporting whether the
// current session is non-nil and not expired (when ExpiresAt is non-zero).
func (s *SessionState[U]) Authenticated() rx.Getter[bool] {
	return func(t *rx.Track) bool {
		if s == nil || s.sig == nil {
			return false
		}
		var sess *Session[U]
		if t == nil {
			sess = s.sig.Peek()
		} else {
			sess = s.sig.Get(t)
		}
		return s.isAuthenticated(sess)
	}
}

type sessionTypeTag[U any] struct{}

var (
	sessionKeysMu sync.Mutex
	sessionKeys   = make(map[any]any)
)

func sessionKeyFor[U any]() rx.Key[*SessionState[U]] {
	tag := sessionTypeTag[U]{}
	sessionKeysMu.Lock()
	defer sessionKeysMu.Unlock()
	if existing, ok := sessionKeys[tag]; ok {
		return existing.(rx.Key[*SessionState[U]])
	}
	k := rx.NewKey[*SessionState[U]]()
	sessionKeys[tag] = k
	return k
}

// Provide binds this SessionState to ctx using rx.Provide so descendants can
// retrieve it with Use[U](ctx).
func (s *SessionState[U]) Provide(ctx context.Context) context.Context {
	return rx.Provide(ctx, sessionKeyFor[U](), s)
}

// Use retrieves the *SessionState[U] previously bound to ctx via Provide, or
// nil if none is present.
func Use[U any](ctx context.Context) *SessionState[U] {
	st, _ := rx.Use(ctx, sessionKeyFor[U]())
	return st
}

// SafeReturnURL validates raw to prevent open redirects.
// It trims leading ASCII control/whitespace characters, rejects CR/LF newlines,
// backslashes, control characters, and cross-origin schemes/authorities, and
// accepts only relative paths starting with a single '/' whose second byte is
// neither '/' nor '\'. Invalid inputs fall back to fallback (or "/" if fallback
// is empty or itself unsafe).
func SafeReturnURL(raw string, fallback string) string {
	fb := "/"
	if isSafeRelativePath(fallback) {
		fb = fallback
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\r' || raw[i] == '\n' {
			return fb
		}
	}
	s := trimLeadingControlSpace(raw)
	if !isSafeRelativePath(s) {
		return fb
	}
	return s
}

func trimLeadingControlSpace(s string) string {
	i := 0
	for i < len(s) && (s[i] <= 0x20 || s[i] == 0x7f) {
		i++
	}
	return s[i:]
}

func isSafeRelativePath(s string) bool {
	if len(s) == 0 || s[0] != '/' {
		return false
	}
	if len(s) >= 2 && (s[1] == '/' || s[1] == '\\') {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c == 0x7f || c == '\\' {
			return false
		}
	}
	return true
}

// LoginRedirectURL constructs a safe login redirect target of the form
// "<loginPath>?next=<escapedSafeReturnTo>" (or "&next=..." if loginPath already
// contains a query string). Unsafe returnTo values fall back to "/"; unsafe or
// empty loginPath falls back to "/login".
func LoginRedirectURL(loginPath, returnTo string) string {
	safeLogin := SafeReturnURL(loginPath, "/login")
	safeNext := SafeReturnURL(returnTo, "/")
	sep := "?next="
	if strings.Contains(safeLogin, "?") {
		sep = "&next="
	}
	return safeLogin + sep + queryEscape(safeNext)
}

func queryEscape(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 8)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if isUnreserved(c) {
			b.WriteByte(c)
		} else if c == ' ' {
			b.WriteByte('+')
		} else {
			b.WriteByte('%')
			b.WriteByte(upperHex[c>>4])
			b.WriteByte(upperHex[c&0x0F])
		}
	}
	return b.String()
}

func isUnreserved(c byte) bool {
	return (c >= 'A' && c <= 'Z') ||
		(c >= 'a' && c <= 'z') ||
		(c >= '0' && c <= '9') ||
		c == '-' || c == '_' || c == '.' || c == '~'
}

// RequireAuth returns a router.GuardFunc that allows navigation when state
// (or Use[U](ctx) if state is nil) holds a non-nil, non-expired session, and
// otherwise issues a safe local 302 redirect to LoginRedirectURL(loginPath, targetPath).
func RequireAuth[U any](state *SessionState[U], loginPath string) router.GuardFunc {
	safeFallback := SafeReturnURL(loginPath, "/login")
	return func(ctx context.Context, rc *router.Context) router.GuardResult {
		st := state
		if st == nil {
			st = Use[U](ctx)
		}
		if st != nil && st.isAuthenticated(st.Peek()) {
			return router.Allow()
		}
		targetPath := "/"
		if rc != nil {
			loc := rc.Location(rx.Untracked())
			if loc.Path != "" {
				targetPath = loc.Path
			}
			if loc.RawQuery != "" {
				targetPath += "?" + loc.RawQuery
			}
			if loc.Hash != "" {
				targetPath += "#" + loc.Hash
			}
		}
		dest := LoginRedirectURL(safeFallback, targetPath)
		return router.SafeLocalRedirect(dest, safeFallback, 302)
	}
}
