//go:build !js || !wasm

package auth

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var edgeNow = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

func edgeCodec[U any](t *testing.T, cfg CookieConfig) *CookieCodec[U] {
	t.Helper()
	if cfg.Secret == nil {
		cfg.Secret = makeTestSecret(1)
	}
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return edgeNow }
	}
	c, err := NewCookieCodec[U](cfg)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func edgeRequest(t *testing.T, c *CookieCodec[string], s Session[string]) *http.Request {
	t.Helper()
	token, err := c.Encode(s)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.AddCookie(&http.Cookie{Name: c.name, Value: token})
	return r
}

// failingStore answers every call with err, or Get with stored when err is nil.
type failingStore struct {
	stored Session[string]
	err    error
}

func (f failingStore) Get(context.Context, string) (Session[string], bool, error) {
	return f.stored, f.err == nil, f.err
}
func (f failingStore) Put(context.Context, Session[string]) error { return f.err }
func (f failingStore) Delete(context.Context, string) error       { return f.err }

func TestSessionExpiredBoundaries(t *testing.T) {
	var none *Session[string]
	cases := []struct {
		name string
		s    *Session[string]
		want bool
	}{
		{"nil", none, true},
		{"no expiry", &Session[string]{}, false},
		{"at the expiry instant", &Session[string]{ExpiresAt: edgeNow}, true},
		{"before expiry", &Session[string]{ExpiresAt: edgeNow.Add(1)}, false},
	}
	for _, tc := range cases {
		if got := tc.s.Expired(edgeNow); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestNilSessionStateIsUnauthenticated(t *testing.T) {
	for name, st := range map[string]*SessionState[string]{"nil": nil, "zero": {}} {
		st.Set(&Session[string]{ID: "x"})
		st.Clear()
		if st.Signal() != nil || st.Peek() != nil || st.Get(rx.Untracked()) != nil || st.IsAuthenticated(rx.Untracked()) {
			t.Errorf("%s state: reported a session", name)
		}
	}
	st := NewSessionState(&Session[string]{ID: "x"})
	if st.Signal().Peek().ID != "x" || st.Get(nil).ID != "x" || st.Get(rx.Untracked()).ID != "x" || !st.IsAuthenticated(nil) {
		t.Error("live state: did not report its session")
	}
}

func TestRequireAuthKeepsTheFragmentInNext(t *testing.T) {
	rc := router.NewContext(router.New(), router.Location{Path: "/a", Hash: "s"})
	got := RequireAuth[string](nil, "/login")(context.Background(), rc)
	if want := "/login?next=%2Fa%23s"; got.Target != want {
		t.Errorf("got target %q, want %q", got.Target, want)
	}
}

func TestPasswordHashRejectsOutOfRangeFields(t *testing.T) {
	salt := base64.RawStdEncoding.EncodeToString(make([]byte, 16))
	key := base64.RawStdEncoding.EncodeToString(make([]byte, 32))
	longSalt := base64.RawStdEncoding.EncodeToString(make([]byte, maxPasswordSaltLen+3))
	for name, encoded := range map[string]string{
		"memory over uint32": "$argon2id$v=19$m=9999999999,t=3,p=4$" + salt + "$" + key,
		"bad time":           "$argon2id$v=19$m=65536,t=x,p=4$" + salt + "$" + key,
		"bad lanes":          "$argon2id$v=19$m=65536,t=3,p=04$" + salt + "$" + key,
		"salt over limit":    "$argon2id$v=19$m=65536,t=3,p=4$" + longSalt + "$" + key,
	} {
		if ok, rehash, err := VerifyPassword(encoded, "pw"); ok || rehash || !errors.Is(err, ErrMalformedHash) {
			t.Errorf("%s: got %v, %v, %v", name, ok, rehash, err)
		}
	}
}

func TestCookieCodecNilAndZeroValueFailClosed(t *testing.T) {
	var c *CookieCodec[string]
	c.SetLogger(slog.Default())
	c.ClearCookie(httptest.NewRecorder())
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	w := httptest.NewRecorder()
	if c.WithSessionStore(nil) != nil {
		t.Error("WithSessionStore on nil returned a codec")
	}
	for name, codec := range map[string]*CookieCodec[string]{"nil": nil, "zero": {}} {
		if _, err := codec.Encode(Session[string]{}); !errors.Is(err, ErrInvalidSecret) {
			t.Errorf("%s Encode: got %v", name, err)
		}
		if _, err := codec.Decode("v2.abc"); !errors.Is(err, ErrInvalidSecret) {
			t.Errorf("%s Decode: got %v", name, err)
		}
		if err := codec.SetCookie(w, Session[string]{}); !errors.Is(err, ErrInvalidSecret) {
			t.Errorf("%s SetCookie: got %v", name, err)
		}
		if _, ok := codec.FromRequest(r); ok {
			t.Errorf("%s FromRequest accepted a request", name)
		}
	}
	if err := c.Revoke(context.Background(), "x"); !errors.Is(err, ErrInvalidSecret) {
		t.Errorf("nil Revoke: got %v", err)
	}
	if err := c.Logout(w, r); err != nil {
		t.Errorf("nil Logout: got %v", err)
	}
	if len(w.Result().Cookies()) != 0 {
		t.Error("an unusable codec wrote a cookie")
	}
	// A zero codec still records a revocation, on the real clock.
	zero := &CookieCodec[string]{}
	if err := zero.Revoke(nil, "x"); err != nil {
		t.Errorf("zero Revoke: got %v", err)
	}
	if isBase64URLToken("") {
		t.Error("an empty body counted as a token")
	}
}

func TestCookieCodecLogsWhyATokenWasRejected(t *testing.T) {
	var buf bytes.Buffer
	c := edgeCodec[string](t, CookieConfig{Logger: slog.New(slog.NewJSONHandler(&buf, nil))})
	past, err := c.Encode(Session[string]{ExpiresAt: edgeNow.Add(-time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ token, reason string }{
		{past, "expired"},
		{strings.Repeat("a", maxCookieBytes+1), "cookie_too_large"},
		{"", "invalid_token"},
	} {
		buf.Reset()
		if _, err := c.Decode(tc.token); err == nil {
			t.Fatalf("%s: token accepted", tc.reason)
		}
		if !strings.Contains(buf.String(), `"reason":"`+tc.reason+`"`) {
			t.Errorf("got log %q, want reason %s", buf.String(), tc.reason)
		}
	}
	buf.Reset()
	zero := &CookieCodec[string]{}
	zero.SetLogger(slog.New(slog.NewJSONHandler(&buf, nil)))
	_, _ = zero.Decode("x")
	if !strings.Contains(buf.String(), `"reason":"error"`) {
		t.Errorf("unclassified error: got log %q", buf.String())
	}
}

func TestCookieCodecRejectsAPayloadOfAnotherShape(t *testing.T) {
	// Both codecs share a secret, as two releases with different user types would.
	token, err := edgeCodec[string](t, CookieConfig{}).Encode(Session[string]{User: "alice", ID: "s"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := edgeCodec[int](t, CookieConfig{}).Decode(token)
	if !errors.Is(err, ErrInvalidToken) || got.ID != "" {
		t.Errorf("got %+v, %v; want ErrInvalidToken and no session", got, err)
	}
}

func TestCookieCodecSetCookieFailures(t *testing.T) {
	w := httptest.NewRecorder()
	unmarshalable := edgeCodec[func()](t, CookieConfig{})
	if err := unmarshalable.SetCookie(w, Session[func()]{User: func() {}}); err == nil {
		t.Error("unmarshalable user: got nil error")
	}
	big := edgeCodec[string](t, CookieConfig{})
	if err := big.SetCookie(w, Session[string]{User: strings.Repeat("u", maxCookieBytes)}); !errors.Is(err, ErrCookieTooLarge) {
		t.Errorf("oversized session: got %v", err)
	}
	stored := edgeCodec[string](t, CookieConfig{}).WithSessionStore(NewMemorySessionStore[string]())
	if err := stored.SetCookie(w, Session[string]{}); !errors.Is(err, ErrInvalidSessionID) {
		t.Errorf("store without a session ID: got %v", err)
	}
	down := errors.New("store down")
	broken := edgeCodec[string](t, CookieConfig{}).WithSessionStore(failingStore{err: down})
	if err := broken.SetCookie(w, Session[string]{ID: "s"}); !errors.Is(err, down) {
		t.Errorf("failing store: got %v", err)
	}
	if n := len(w.Result().Cookies()); n != 0 {
		t.Errorf("a failed SetCookie wrote %d cookies", n)
	}
}

func TestCookieCodecMaxAgeFollowsExpiry(t *testing.T) {
	c := edgeCodec[string](t, CookieConfig{})
	for _, tc := range []struct {
		left time.Duration
		want int
	}{{500 * time.Millisecond, 1}, {-time.Second, -1}, {90 * time.Second, 90}} {
		w := httptest.NewRecorder()
		if err := c.SetCookie(w, Session[string]{ExpiresAt: edgeNow.Add(tc.left)}); err != nil {
			t.Fatal(err)
		}
		if got := w.Result().Cookies()[0].MaxAge; got != tc.want {
			t.Errorf("%v left: got MaxAge %d, want %d", tc.left, got, tc.want)
		}
	}
}

func TestCookieCodecRevocationLifecycle(t *testing.T) {
	now := edgeNow
	c := edgeCodec[string](t, CookieConfig{TTL: time.Hour, Now: func() time.Time { return now }})
	s := Session[string]{ID: "s", ExpiresAt: edgeNow.Add(24 * time.Hour)}
	r := edgeRequest(t, c, s)

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.Revoke(cancelled, "s"); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled Revoke: got %v", err)
	}
	if err := c.Revoke(context.Background(), ""); !errors.Is(err, ErrInvalidSessionID) {
		t.Errorf("empty ID: got %v", err)
	}
	if _, err := c.VerifyRequest(r); err != nil {
		t.Fatalf("after refused revocations: %v", err)
	}
	if err := c.Revoke(context.Background(), "s"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.VerifyRequest(r); !errors.Is(err, ErrSessionRevoked) {
		t.Fatalf("after Revoke: got %v", err)
	}
	// Issuing the ID again lifts the revocation.
	if err := c.SetCookie(httptest.NewRecorder(), s); err != nil {
		t.Fatal(err)
	}
	if _, err := c.VerifyRequest(r); err != nil {
		t.Fatalf("after reissue: %v", err)
	}
	// Without a store a revocation is remembered for one TTL.
	if err := c.Revoke(context.Background(), "s"); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Hour)
	if _, err := c.VerifyRequest(r); err != nil {
		t.Fatalf("after the revocation lapsed: %v", err)
	}
	// Lapsed entries are swept so the table does not grow without bound.
	if err := c.Revoke(context.Background(), "old"); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Hour)
	for i := range 128 {
		if err := c.Revoke(context.Background(), "n"+strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, kept := c.revoked["old"]; kept {
		t.Error("a lapsed revocation was never swept")
	}
	if !c.isRevoked("n0", now) || c.isRevoked("never", now) || c.isRevoked("", now) {
		t.Error("wrong revocation answers after the sweep")
	}
}

func TestCookieCodecLogout(t *testing.T) {
	down := errors.New("store down")
	c := edgeCodec[string](t, CookieConfig{})
	bare := httptest.NewRequest(http.MethodGet, "/", nil)
	forged := httptest.NewRequest(http.MethodGet, "/", nil)
	forged.AddCookie(&http.Cookie{Name: c.name, Value: "v2.AAAA"})
	for name, r := range map[string]*http.Request{"nil request": nil, "no cookie": bare, "forged cookie": forged, "no session ID": edgeRequest(t, c, Session[string]{})} {
		w := httptest.NewRecorder()
		if err := c.Logout(w, r); err != nil {
			t.Errorf("%s: got %v", name, err)
		}
		if got := w.Result().Cookies(); len(got) != 1 || got[0].MaxAge >= 0 {
			t.Errorf("%s: cookie not cleared: %+v", name, got)
		}
	}
	if len(c.revoked) != 0 {
		t.Errorf("logout without a valid session revoked %v", c.revoked)
	}
	broken := edgeCodec[string](t, CookieConfig{}).WithSessionStore(failingStore{err: down})
	r := edgeRequest(t, broken, Session[string]{ID: "s"})
	if err := broken.Logout(httptest.NewRecorder(), r); !errors.Is(err, down) {
		t.Errorf("failing store: Logout got %v", err)
	}
	if err := broken.Revoke(context.Background(), "s"); !errors.Is(err, down) {
		t.Errorf("failing store: Revoke got %v", err)
	}
	if _, err := broken.VerifyRequest(r); !errors.Is(err, down) {
		t.Errorf("failing store: VerifyRequest got %v", err)
	}
}

func TestCookieCodecStoreIsAuthoritative(t *testing.T) {
	c := edgeCodec[string](t, CookieConfig{}).WithSessionStore(failingStore{stored: Session[string]{ID: "s", ExpiresAt: edgeNow}})
	if _, err := c.VerifyRequest(edgeRequest(t, c, Session[string]{ID: "s"})); !errors.Is(err, ErrSessionExpired) {
		t.Errorf("expired in store: got %v", err)
	}
	if _, err := c.VerifyRequest(edgeRequest(t, c, Session[string]{})); !errors.Is(err, ErrSessionRevoked) {
		t.Errorf("no session ID: got %v", err)
	}
	if _, err := c.VerifyRequest(nil); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("nil request: got %v", err)
	}
	if _, err := c.VerifyRequest(httptest.NewRequest(http.MethodGet, "/", nil)); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("no cookie: got %v", err)
	}
}

func TestMemorySessionStoreNilZeroAndCancelled(t *testing.T) {
	ctx := context.Background()
	var none *MemorySessionStore[string]
	if _, ok, err := none.Get(ctx, "a"); ok || err != nil {
		t.Errorf("nil Get: %v, %v", ok, err)
	}
	if err := none.Delete(ctx, "a"); err != nil || none.Len() != 0 || none.Prune() != 0 {
		t.Errorf("nil store: %v", err)
	}

	var m MemorySessionStore[string]
	if err := m.Put(ctx, Session[string]{}); !errors.Is(err, ErrInvalidSessionID) {
		t.Errorf("empty ID: got %v", err)
	}
	if err := m.Put(ctx, Session[string]{ID: "a"}); err != nil || m.Len() != 1 {
		t.Fatalf("zero value Put: %v, len %d", err, m.Len())
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, _, getErr := m.Get(cancelled, "a")
	for name, err := range map[string]error{"Get": getErr, "Put": m.Put(cancelled, Session[string]{ID: "b"}), "Delete": m.Delete(cancelled, "a")} {
		if !errors.Is(err, context.Canceled) {
			t.Errorf("cancelled %s: got %v", name, err)
		}
	}
	if m.Len() != 1 {
		t.Errorf("a cancelled call changed the store: len %d", m.Len())
	}
	// Storing an already expired session removes the previous one.
	if err := m.Put(ctx, Session[string]{ID: "a", ExpiresAt: time.Unix(1, 0)}); err != nil || m.Len() != 0 {
		t.Errorf("expired Put: %v, len %d", err, m.Len())
	}
}
