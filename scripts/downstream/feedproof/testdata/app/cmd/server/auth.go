//go:build !js || !wasm

package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/auth"
	"github.com/monstercameron/GoWebFrameWire/identity"
	"github.com/monstercameron/GoWebFrameWire/providers/sql/pgsession"
	"github.com/monstercameron/GoWebFrameWire/session"
)

const cookieName = "feed_session"

type user struct {
	Subject string `json:"subject"`
}

func origin() string { return os.Getenv("PUBLIC_ORIGIN") }
func issuer() string { return origin() }
func mcpURL() string { return origin() + "/mcp" }
func secret() []byte { return []byte(os.Getenv("FEED_SECRET")) }

const grpcAudience = "feed-grpc"

func mac(value []byte) []byte {
	m := hmac.New(sha256.New, secret())
	m.Write(value)
	return m.Sum(nil)
}

// sessions signs users in. PostgreSQL holds the session, so a cookie issued
// by one instance works on the other.
type sessions struct{ adapter *session.Adapter[user] }

func newSessions(pool *sql.DB) (sessions, error) {
	store, err := pgsession.New[user](pool, "feed")
	if err != nil {
		return sessions{}, err
	}
	codec, err := auth.NewCookieCodec[user](auth.CookieConfig{Name: cookieName, Secret: secret(), SameSite: http.SameSiteStrictMode})
	if err != nil {
		return sessions{}, err
	}
	adapter, err := session.New(codec, store, cookieName, origin(), func(s auth.Session[user]) (identity.Principal, error) {
		id := sha([]byte(s.ID))
		return identity.Principal{
			Subject: s.User.Subject, Tenant: tenant, Issuer: issuer(), Scopes: []string{"feed:read", "feed:write"},
			GrantID: "session-" + hex.EncodeToString(id[:8]), Revision: 1, ExpiresAt: s.ExpiresAt,
		}, nil
	})
	return sessions{adapter}, err
}

func (s sessions) signIn(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	if subtle.ConstantTimeCompare([]byte(r.FormValue("token")), []byte(os.Getenv("FEED_LOGIN_TOKEN"))) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id := make([]byte, 24)
	if _, err := rand.Read(id); err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	err := s.adapter.Issue(r.Context(), w, auth.Session[user]{
		User: user{Subject: subject}, ID: base64.RawURLEncoding.EncodeToString(id), ExpiresAt: time.Now().Add(time.Hour),
	})
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s sessions) principal(ctx context.Context, r *http.Request) (identity.Principal, error) {
	credential, err := identity.NewCredential(r.Header)
	if err != nil {
		return identity.Principal{}, identity.Unauthenticated().Err()
	}
	p, outcome := s.adapter.Authenticate(ctx, credential, origin())
	return p, outcome.Err()
}

// authenticator accepts a delegated bearer token or, on the application
// audience only, the session cookie.
type authenticator struct {
	pool     *sql.DB
	sessions sessions
}

func (a authenticator) Authenticate(ctx context.Context, credential identity.Credential, audience string) (identity.Principal, identity.Outcome) {
	header := credential.Header()
	if token, ok := strings.CutPrefix(header.Get("Authorization"), "Bearer "); ok {
		return agent(ctx, a.pool, token, audience)
	}
	return a.sessions.adapter.Authenticate(ctx, credential, audience)
}

// serviceClaims is the short-lived credential the tunnel presents to the
// gRPC service. It is bound to one method.
type serviceClaims struct {
	Principal identity.Principal `json:"principal"`
	Method    string             `json:"method"`
	Expires   time.Time          `json:"expires"`
}

func delegate(_ context.Context, p identity.Principal, method string, deadline time.Time) (string, error) {
	raw, err := json.Marshal(serviceClaims{p, method, deadline})
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	return "svc." + enc.EncodeToString(raw) + "." + enc.EncodeToString(mac(raw)), nil
}

func verifyService(token, method string) (identity.Principal, bool) {
	body, signature, ok := strings.Cut(strings.TrimPrefix(token, "svc."), ".")
	if !ok {
		return identity.Principal{}, false
	}
	raw, err1 := base64.RawURLEncoding.DecodeString(body)
	sum, err2 := base64.RawURLEncoding.DecodeString(signature)
	var claims serviceClaims
	if err1 != nil || err2 != nil || !hmac.Equal(sum, mac(raw)) || json.Unmarshal(raw, &claims) != nil ||
		claims.Method != method || !time.Now().Before(claims.Expires) {
		return identity.Principal{}, false
	}
	return claims.Principal, true
}
