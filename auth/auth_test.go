//go:build !js || !wasm

package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type testUser struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Role  string `json:"role"`
}

type otherUser struct {
	Handle string `json:"handle"`
}

func makeTestSecret(seed byte) []byte {
	b := make([]byte, 32)
	for i := range b {
		b[i] = seed + byte(i)
	}
	return b
}

func TestSessionStateReactiveAndExpiry(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	state := NewSessionState[testUser](nil)
	state.now = func() time.Time { return now }

	if state.Peek() != nil || state.Peek() != nil {
		t.Fatalf("expected nil initial session")
	}
	if state.IsAuthenticated(rx.Untracked()) {
		t.Fatalf("expected unauthenticated initially")
	}
	if state.IsAuthenticated(nil) {
		t.Fatalf("expected unauthenticated with nil track")
	}

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	var observed []bool
	authGetter := state.IsAuthenticated
	rx.WatchSync(ctx, func(tr *rx.Track) {
		observed = append(observed, authGetter(tr))
	})

	if len(observed) != 1 || observed[0] != false {
		t.Fatalf("expected initial watch [false], got %v", observed)
	}

	sess := &Session[testUser]{
		User:      testUser{ID: "u1", Email: "alice@example.com", Role: "admin"},
		ID:        "sess-1",
		ExpiresAt: now.Add(time.Hour),
		CSRFToken: "csrf-123",
	}
	state.Set(sess)

	if state.Peek() == nil || state.Peek().ID != "sess-1" {
		t.Fatalf("expected session sess-1, got %+v", state.Peek())
	}
	if !state.IsAuthenticated(rx.Untracked()) {
		t.Fatalf("expected authenticated after Set")
	}
	if len(observed) != 2 || observed[1] != true {
		t.Fatalf("expected watch update [false true], got %v", observed)
	}

	// Non-expiring session (zero ExpiresAt) stays authenticated.
	state.Set(&Session[testUser]{User: testUser{ID: "u2"}, ID: "sess-noexp"})
	if !state.IsAuthenticated(rx.Untracked()) {
		t.Fatalf("expected session with zero ExpiresAt to be authenticated")
	}

	// Expired session reports unauthenticated.
	state.Set(&Session[testUser]{
		User:      testUser{ID: "u3"},
		ID:        "sess-expired",
		ExpiresAt: now,
	})
	if state.IsAuthenticated(rx.Untracked()) {
		t.Fatalf("expected session at/past ExpiresAt to be unauthenticated")
	}

	// Clear transitions back to nil.
	state.Clear()
	if state.Peek() != nil {
		t.Fatalf("expected nil session after Clear")
	}
	if state.IsAuthenticated(rx.Untracked()) {
		t.Fatalf("expected unauthenticated after Clear")
	}

	// Nil receiver safety.
	var nilState *SessionState[testUser]
	if nilState.Peek() != nil || nilState.Peek() != nil || nilState.IsAuthenticated(rx.Untracked()) {
		t.Fatalf("nil SessionState must behave safely as unauthenticated")
	}
	nilState.Set(sess)
	nilState.Clear()
}

func TestSessionStateProvideAndUse(t *testing.T) {
	if Use[testUser](context.Background()) != nil {
		t.Fatalf("expected nil when not provided")
	}
	if Use[testUser](nil) != nil {
		t.Fatalf("expected nil for nil context")
	}

	userState := NewSessionState(&Session[testUser]{
		User: testUser{ID: "u1", Email: "a@b.com"},
		ID:   "s1",
	})
	otherState := NewSessionState(&Session[otherUser]{
		User: otherUser{Handle: "@dev"},
		ID:   "s2",
	})

	ctx := userState.Provide(context.Background())
	ctx = otherState.Provide(ctx)

	gotUser := Use[testUser](ctx)
	gotOther := Use[otherUser](ctx)
	if gotUser != userState {
		t.Fatalf("Use[testUser] mismatch: got %p want %p", gotUser, userState)
	}
	if gotOther != otherState {
		t.Fatalf("Use[otherUser] mismatch: got %p want %p", gotOther, otherState)
	}
}

func TestSafeReturnURL(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		fallback string
		want     string
	}{
		{name: "root", raw: "/", fallback: "", want: "/"},
		{name: "simple path", raw: "/dashboard", fallback: "", want: "/dashboard"},
		{name: "path with query and hash", raw: "/items/42?sort=asc&page=2#details", fallback: "/", want: "/items/42?sort=asc&page=2#details"},
		{name: "leading spaces trimmed", raw: "   /account", fallback: "/", want: "/account"},
		{name: "leading tab trimmed", raw: "\t/settings", fallback: "/", want: "/settings"},
		{name: "empty uses fallback", raw: "", fallback: "/home", want: "/home"},
		{name: "empty fallback defaults to slash", raw: "", fallback: "", want: "/"},
		{name: "unsafe fallback defaults to slash", raw: "https://evil.com", fallback: "https://also-evil.com", want: "/"},
		{name: "https scheme rejected", raw: "https://evil.com/phish", fallback: "/home", want: "/home"},
		{name: "http scheme rejected", raw: "http://evil.com", fallback: "/", want: "/"},
		{name: "javascript scheme rejected", raw: "javascript:alert(1)", fallback: "/", want: "/"},
		{name: "protocol relative rejected", raw: "//evil.com/path", fallback: "/", want: "/"},
		{name: "leading control then protocol relative rejected", raw: "\x00//evil.com", fallback: "/", want: "/"},
		{name: "slash backslash rejected", raw: "/\\evil.com", fallback: "/", want: "/"},
		{name: "backslash slash rejected", raw: "\\/evil.com", fallback: "/", want: "/"},
		{name: "embedded backslash rejected", raw: "/foo\\bar", fallback: "/", want: "/"},
		{name: "embedded tab rejected", raw: "/\t/evil.com", fallback: "/", want: "/"},
		{name: "embedded null rejected", raw: "/foo\x00bar", fallback: "/", want: "/"},
		{name: "leading newline rejected", raw: "\n/dashboard", fallback: "/", want: "/"},
		{name: "crlf injection rejected", raw: "/ok\r\nSet-Cookie: a=1", fallback: "/", want: "/"},
		{name: "bare host rejected", raw: "evil.com/login", fallback: "/", want: "/"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := SafeReturnURL(tc.raw, tc.fallback)
			if got != tc.want {
				t.Fatalf("SafeReturnURL(%q, %q) = %q, want %q", tc.raw, tc.fallback, got, tc.want)
			}
		})
	}
}

func TestLoginRedirectURL(t *testing.T) {
	returnTo := "/admin/users?role=owner&q=a b#top"
	got := LoginRedirectURL("/login", returnTo)
	want := "/login?next=" + url.QueryEscape(returnTo)
	if got != want {
		t.Fatalf("LoginRedirectURL = %q, want %q", got, want)
	}

	// Open redirect sanitized to "/".
	if got := LoginRedirectURL("/login", "https://evil.example/steal"); got != "/login?next=%2F" {
		t.Fatalf("open redirect not sanitized: got %q", got)
	}

	// Existing query string on loginPath uses "&next=".
	if got := LoginRedirectURL("/login?sso=oidc", "/dashboard"); got != "/login?sso=oidc&next=%2Fdashboard" {
		t.Fatalf("existing query handling failed: got %q", got)
	}

	// Unsafe loginPath falls back to "/login".
	if got := LoginRedirectURL("//evil.example/login", "/dashboard"); got != "/login?next=%2Fdashboard" {
		t.Fatalf("unsafe loginPath not sanitized: got %q", got)
	}
}

func TestRequireAuthGuard(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	state := NewSessionState[testUser](nil)
	state.now = func() time.Time { return now }

	mux := router.New()
	mux.Handle("/login", func(ctx context.Context, rc *router.Context) h.Node {
		return h.None()
	})
	mux.Handle("/admin/users", func(ctx context.Context, rc *router.Context) h.Node {
		return h.None()
	}, router.WithGuard(RequireAuth(state, "/login")))

	// Unauthenticated -> redirected to /login?next=%2Fadmin%2Fusers%3Fpage%3D2
	res, err := mux.Resolve(context.Background(), "/admin/users?page=2")
	if err != nil {
		t.Fatalf("Resolve unauthenticated: %v", err)
	}
	if !res.Redirected {
		t.Fatalf("expected redirected=true for unauthenticated user")
	}
	if res.Location.Path != "/login" {
		t.Fatalf("expected redirect path /login, got %q", res.Location.Path)
	}
	if gotNext := res.Context.PeekQuery("next"); gotNext != "/admin/users?page=2" {
		t.Fatalf("expected next=/admin/users?page=2, got %q", gotNext)
	}

	// Direct guard invocation verifies status 302 and exact Target.
	guard := RequireAuth(state, "/login")
	rc := router.NewContext(mux, router.Location{Path: "/secret", RawQuery: "a=1"})
	gr := guard(context.Background(), rc)
	if gr.Action != router.GuardRedirectLocal || gr.Status != 302 || gr.Target != "/login?next=%2Fsecret%3Fa%3D1" {
		t.Fatalf("unexpected GuardResult: %+v", gr)
	}

	// Expired session -> still redirected.
	state.Set(&Session[testUser]{
		User:      testUser{ID: "u1"},
		ID:        "expired",
		ExpiresAt: now.Add(-time.Second),
	})
	gr = guard(context.Background(), rc)
	if gr.Action != router.GuardRedirectLocal {
		t.Fatalf("expected redirect for expired session, got %+v", gr)
	}

	// Valid session -> allowed.
	state.Set(&Session[testUser]{
		User:      testUser{ID: "u1"},
		ID:        "valid",
		ExpiresAt: now.Add(time.Hour),
	})
	res, err = mux.Resolve(context.Background(), "/admin/users?page=2")
	if err != nil {
		t.Fatalf("Resolve authenticated: %v", err)
	}
	if res.Redirected || res.Location.Path != "/admin/users" {
		t.Fatalf("expected authenticated allow at /admin/users, got redirected=%v path=%q", res.Redirected, res.Location.Path)
	}

	// Context fallback when RequireAuth is given nil state.
	ctxGuard := RequireAuth[testUser](nil, "/login")
	if r := ctxGuard(context.Background(), rc); r.Action != router.GuardRedirectLocal {
		t.Fatalf("expected redirect when state missing from ctx, got %+v", r)
	}
	ctxWithState := state.Provide(context.Background())
	if r := ctxGuard(ctxWithState, rc); r.Action != router.GuardAllow {
		t.Fatalf("expected allow when state provided in ctx, got %+v", r)
	}
}

func TestCookieCodecSignVerifyAndFlags(t *testing.T) {
	if _, err := NewCookieCodec[testUser](CookieConfig{Secret: make([]byte, 31)}); !errors.Is(err, ErrInvalidSecret) {
		t.Fatalf("expected ErrInvalidSecret for 31-byte secret, got %v", err)
	}
	if _, err := NewCookieCodec[testUser](CookieConfig{
		Secret:          makeTestSecret(1),
		PreviousSecrets: [][]byte{make([]byte, 16)},
	}); !errors.Is(err, ErrInvalidSecret) {
		t.Fatalf("expected ErrInvalidSecret for short previous secret, got %v", err)
	}

	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	codec, err := NewCookieCodec[testUser](CookieConfig{
		Secret: makeTestSecret(1),
		Now:    func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewCookieCodec: %v", err)
	}

	in := Session[testUser]{
		User:      testUser{ID: "u42", Email: "bob@example.com", Role: "member"},
		ID:        "sid-42",
		CSRFToken: "csrf-xyz",
	}

	rec := httptest.NewRecorder()
	if err := codec.SetCookie(rec, in); err != nil {
		t.Fatalf("SetCookie: %v", err)
	}

	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("expected 1 cookie, got %d", len(cookies))
	}
	c := cookies[0]
	if c.Name != "fw_session" {
		t.Fatalf("expected default cookie name fw_session, got %q", c.Name)
	}
	if !c.HttpOnly {
		t.Fatalf("expected HttpOnly=true")
	}
	if !c.Secure {
		t.Fatalf("expected Secure=true by default")
	}
	if c.SameSite != http.SameSiteLaxMode {
		t.Fatalf("expected SameSiteLaxMode, got %v", c.SameSite)
	}
	if c.Path != "/" {
		t.Fatalf("expected Path=/, got %q", c.Path)
	}
	if c.MaxAge != int((24 * time.Hour).Seconds()) {
		t.Fatalf("expected MaxAge=86400, got %d", c.MaxAge)
	}

	// FromRequest decodes valid session.
	req := httptest.NewRequest(http.MethodGet, "https://example.com/app", nil)
	req.AddCookie(c)
	out, ok := codec.FromRequest(req)
	if !ok {
		t.Fatalf("FromRequest failed for valid cookie")
	}
	if out.ID != in.ID || out.User != in.User || out.CSRFToken != in.CSRFToken {
		t.Fatalf("decoded session mismatch: got %+v want %+v", out, in)
	}
	if !out.ExpiresAt.Equal(now.Add(24 * time.Hour)) {
		t.Fatalf("expected default 24h TTL expiry %v, got %v", now.Add(24*time.Hour), out.ExpiresAt)
	}

	// ClearCookie expires the cookie.
	clearRec := httptest.NewRecorder()
	codec.ClearCookie(clearRec)
	cleared := clearRec.Result().Cookies()
	if len(cleared) != 1 || cleared[0].MaxAge != -1 || cleared[0].Value != "" || !cleared[0].HttpOnly || !cleared[0].Secure {
		t.Fatalf("unexpected ClearCookie output: %+v", cleared)
	}

	// InsecureHTTP opt-in clears Secure flag for localhost dev.
	devCodec, err := NewCookieCodec[testUser](CookieConfig{
		Secret:       makeTestSecret(2),
		InsecureHTTP: true,
		SameSite:     http.SameSiteStrictMode,
	})
	if err != nil {
		t.Fatalf("NewCookieCodec dev: %v", err)
	}
	devRec := httptest.NewRecorder()
	if err := devCodec.SetCookie(devRec, in); err != nil {
		t.Fatalf("dev SetCookie: %v", err)
	}
	devCookie := devRec.Result().Cookies()[0]
	if devCookie.Secure || !devCookie.HttpOnly || devCookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("unexpected dev cookie flags: Secure=%v HttpOnly=%v SameSite=%v", devCookie.Secure, devCookie.HttpOnly, devCookie.SameSite)
	}
}

func TestCookieCodecKeyRotation(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	oldKey := makeTestSecret(10)
	newKey := makeTestSecret(20)
	unrelatedKey := makeTestSecret(30)

	oldCodec, err := NewCookieCodec[testUser](CookieConfig{
		Secret: oldKey,
		Now:    func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("oldCodec: %v", err)
	}
	token, err := oldCodec.Encode(Session[testUser]{
		User: testUser{ID: "rot-1"},
		ID:   "s-rot",
	})
	if err != nil {
		t.Fatalf("Encode with oldKey: %v", err)
	}

	rotatedCodec, err := NewCookieCodec[testUser](CookieConfig{
		Secret:          newKey,
		PreviousSecrets: [][]byte{oldKey},
		Now:             func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("rotatedCodec: %v", err)
	}
	got, err := rotatedCodec.Decode(token)
	if err != nil {
		t.Fatalf("Decode rotated token: %v", err)
	}
	if got.ID != "s-rot" || got.User.ID != "rot-1" {
		t.Fatalf("unexpected decoded session: %+v", got)
	}

	// Token signed with unrelated key is rejected.
	otherCodec, _ := NewCookieCodec[testUser](CookieConfig{
		Secret: unrelatedKey,
		Now:    func() time.Time { return now },
	})
	badTok, _ := otherCodec.Encode(Session[testUser]{User: testUser{ID: "x"}, ID: "s-bad"})
	if _, err := rotatedCodec.Decode(badTok); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature for unknown key, got %v", err)
	}
}

func TestCookieCodecSecurityRejections(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	codec, err := NewCookieCodec[testUser](CookieConfig{
		Secret: makeTestSecret(77),
		TTL:    time.Hour,
		Now:    func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewCookieCodec: %v", err)
	}

	validTok, err := codec.Encode(Session[testUser]{
		User: testUser{ID: "u1", Role: "user"},
		ID:   "s1",
	})
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}

	// Tampered payload byte.
	parts := strings.Split(validTok, ".")
	tamperedPayload := "A" + parts[0][1:]
	if tamperedPayload == parts[0] {
		tamperedPayload = "B" + parts[0][1:]
	}
	if _, err := codec.Decode(tamperedPayload + "." + parts[1]); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature for tampered payload, got %v", err)
	}

	// Tampered signature byte.
	tamperedSig := "A" + parts[1][1:]
	if tamperedSig == parts[1] {
		tamperedSig = "B" + parts[1][1:]
	}
	if _, err := codec.Decode(parts[0] + "." + tamperedSig); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature for tampered sig, got %v", err)
	}

	// Truncated / malformed tokens.
	malformed := []string{
		"",
		"nodot",
		".onlysig",
		"onlypayload.",
		parts[0] + "." + parts[1][:10], // truncated signature
		validTok + ".extra",
	}
	for _, m := range malformed {
		if _, err := codec.Decode(m); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("Decode(%q): expected ErrInvalidToken, got %v", m, err)
		}
	}

	// Expired token.
	now = now.Add(time.Hour)
	if _, err := codec.Decode(validTok); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("expected ErrSessionExpired after TTL, got %v", err)
	}

	// Oversized cookie rejected on Encode and Decode.
	huge := Session[testUser]{
		User: testUser{ID: strings.Repeat("x", 4096)},
		ID:   "big",
	}
	if _, err := codec.Encode(huge); !errors.Is(err, ErrCookieTooLarge) {
		t.Fatalf("expected ErrCookieTooLarge on Encode, got %v", err)
	}
	oversizedRaw := strings.Repeat("a", 4097)
	if _, err := codec.Decode(oversizedRaw); !errors.Is(err, ErrCookieTooLarge) {
		t.Fatalf("expected ErrCookieTooLarge on Decode, got %v", err)
	}
}

func TestMemorySessionStore(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	store := NewMemorySessionStore[testUser]()
	store.now = func() time.Time { return now }

	ctx := context.Background()
	if err := store.Put(ctx, Session[testUser]{}); !errors.Is(err, ErrInvalidSessionID) {
		t.Fatalf("expected ErrInvalidSessionID, got %v", err)
	}

	s1 := Session[testUser]{
		User:      testUser{ID: "u1"},
		ID:        "s1",
		ExpiresAt: now.Add(10 * time.Minute),
	}
	s2 := Session[testUser]{
		User:      testUser{ID: "u2"},
		ID:        "s2",
		ExpiresAt: now.Add(time.Hour),
	}
	if err := store.Put(ctx, s1); err != nil {
		t.Fatalf("Put s1: %v", err)
	}
	if err := store.Put(ctx, s2); err != nil {
		t.Fatalf("Put s2: %v", err)
	}

	got, ok, err := store.Get(ctx, "s1")
	if err != nil || !ok || got.User.ID != "u1" {
		t.Fatalf("Get s1 = (%+v, %v, %v)", got, ok, err)
	}

	// Advance past s1 expiry.
	now = now.Add(15 * time.Minute)
	if _, ok, err := store.Get(ctx, "s1"); err != nil || ok {
		t.Fatalf("expected expired s1 to miss, got ok=%v err=%v", ok, err)
	}

	// Add another expired session and test Prune.
	_ = store.Put(ctx, Session[testUser]{ID: "s3", ExpiresAt: now.Add(time.Minute)})
	now = now.Add(2 * time.Minute)
	if pruned := store.Prune(); pruned != 1 {
		t.Fatalf("expected 1 pruned entry, got %d", pruned)
	}

	if err := store.Delete(ctx, "s2"); err != nil {
		t.Fatalf("Delete s2: %v", err)
	}
	if _, ok, err := store.Get(ctx, "s2"); err != nil || ok {
		t.Fatalf("expected deleted s2 to miss")
	}

	// Cancelled context propagates error.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := store.Get(cctx, "s2"); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled on Get, got %v", err)
	}
	if err := store.Put(cctx, s2); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled on Put, got %v", err)
	}
	if err := store.Delete(cctx, "s2"); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled on Delete, got %v", err)
	}

	// Concurrent access under -race.
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				key := "k-" + strconv.Itoa(id) + "-" + strconv.Itoa(i%10)
				_ = store.Put(ctx, Session[testUser]{ID: key, User: testUser{ID: key}})
				_, _, _ = store.Get(ctx, key)
				if i%7 == 0 {
					_ = store.Delete(ctx, key)
				}
			}
		}(g)
	}
	wg.Wait()
}

func TestAccountLockoutBackoffResetAndBounds(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	lo := NewAccountLockout(LockoutConfig{
		MaxAttempts: 3,
		Window:      10 * time.Minute,
		BaseLockout: 30 * time.Second,
		MaxLockout:  2 * time.Minute,
		MaxEntries:  4,
		Now:         func() time.Time { return now },
	})

	// Attempts 1 & 2 do not lock.
	if locked, retry := lo.RecordFailure("alice"); locked || retry != 0 {
		t.Fatalf("attempt 1 should not lock: locked=%v retry=%v", locked, retry)
	}
	if locked, retry := lo.RecordFailure("alice"); locked || retry != 0 {
		t.Fatalf("attempt 2 should not lock: locked=%v retry=%v", locked, retry)
	}
	if locked, _ := lo.Check("alice"); locked {
		t.Fatalf("alice should not be locked before MaxAttempts")
	}

	// Attempt 3 triggers BaseLockout (30s).
	locked, retry := lo.RecordFailure("alice")
	if !locked || retry != 30*time.Second {
		t.Fatalf("attempt 3 expected locked=true retry=30s, got locked=%v retry=%v", locked, retry)
	}

	// Check midway through lockout reports remaining duration.
	now = now.Add(10 * time.Second)
	locked, retry = lo.Check("alice")
	if !locked || retry != 20*time.Second {
		t.Fatalf("Check expected locked=true retry=20s, got locked=%v retry=%v", locked, retry)
	}

	// Repeated failure while locked preserves remaining lockout.
	locked, retry = lo.RecordFailure("alice")
	if !locked || retry != 20*time.Second {
		t.Fatalf("failure while locked expected retry=20s, got locked=%v retry=%v", locked, retry)
	}

	// Lockout #1 expires; next failure within Window doubles lockout to 60s.
	now = now.Add(20 * time.Second)
	if locked, retry := lo.Check("alice"); locked || retry != 0 {
		t.Fatalf("expected unlocked after lockout expiry, got locked=%v retry=%v", locked, retry)
	}
	locked, retry = lo.RecordFailure("alice")
	if !locked || retry != 60*time.Second {
		t.Fatalf("lockout #2 expected 60s, got locked=%v retry=%v", locked, retry)
	}

	// Lockout #2 expires; next failure doubles to 120s (MaxLockout).
	now = now.Add(60 * time.Second)
	locked, retry = lo.RecordFailure("alice")
	if !locked || retry != 2*time.Minute {
		t.Fatalf("lockout #3 expected 2m, got locked=%v retry=%v", locked, retry)
	}

	// Lockout #3 expires; next failure remains capped at MaxLockout (2m).
	now = now.Add(2 * time.Minute)
	locked, retry = lo.RecordFailure("alice")
	if !locked || retry != 2*time.Minute {
		t.Fatalf("lockout #4 expected cap 2m, got locked=%v retry=%v", locked, retry)
	}

	// RecordSuccess clears lockout and failure count.
	lo.RecordSuccess("alice")
	if locked, _ := lo.Check("alice"); locked {
		t.Fatalf("expected unlocked after RecordSuccess")
	}
	if locked, _ := lo.RecordFailure("alice"); locked {
		t.Fatalf("expected fresh attempt 1 after RecordSuccess")
	}

	// Window expiry resets attempts without locking.
	lo.RecordFailure("bob")
	lo.RecordFailure("bob")
	now = now.Add(10 * time.Minute)
	if locked, _ := lo.RecordFailure("bob"); locked {
		t.Fatalf("expected window expiry to reset bob's attempt counter")
	}

	// Memory bound (MaxEntries=4) evicts oldest keys.
	for i := 0; i < 10; i++ {
		lo.RecordFailure("user-" + strconv.Itoa(i))
	}
	if gotLen := lo.Len(); gotLen > 4 {
		t.Fatalf("expected Len <= 4, got %d", gotLen)
	}

	// Concurrency safety under -race.
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			key := "concurrent-" + strconv.Itoa(id)
			for i := 0; i < 40; i++ {
				lo.RecordFailure(key)
				lo.Check(key)
				if i%10 == 0 {
					lo.RecordSuccess(key)
				}
			}
		}(g)
	}
	wg.Wait()
}

func TestLockoutSurvivesTableFlooding(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	lo := NewAccountLockout(LockoutConfig{
		MaxAttempts: 3,
		Window:      15 * time.Minute,
		BaseLockout: 5 * time.Minute,
		MaxLockout:  time.Hour,
		MaxEntries:  defaultLockoutMaxEntries, // 10,000
		Now:         func() time.Time { return now },
	})

	// Lock "alice".
	lo.RecordFailure("alice")
	lo.RecordFailure("alice")
	locked, retry := lo.RecordFailure("alice")
	if !locked || retry != 5*time.Minute {
		t.Fatalf("expected alice locked for 5m, got locked=%v retry=%v", locked, retry)
	}

	// Flood MaxEntries + 500 unique junk usernames.
	for i := 0; i < defaultLockoutMaxEntries+500; i++ {
		lo.RecordFailure("junk-" + strconv.Itoa(i))
	}

	// Table memory stays bounded at MaxEntries.
	if got := lo.Len(); got > defaultLockoutMaxEntries {
		t.Fatalf("expected Len <= %d, got %d", defaultLockoutMaxEntries, got)
	}

	// SEC-6: "alice" MUST still be actively locked.
	locked, retry = lo.Check("alice")
	if !locked || retry != 5*time.Minute {
		t.Fatalf("SEC-6 regression: alice unlocked after table flood! locked=%v retry=%v", locked, retry)
	}

	// Default policy (LockoutFallbackIP): when 100% of table is actively locked,
	// locked victims are NEVER evicted (SEC-6), an initial untried key is not
	// globally locked out (SEC-12), and repeated legacy calls without an IP are
	// throttled through the shared "__no_ip__" fallback bucket instead of failing
	// open (SEC-13).
	satNow := now
	sat := NewAccountLockout(LockoutConfig{
		MaxAttempts: 2,
		Window:      10 * time.Minute,
		BaseLockout: time.Minute,
		MaxLockout:  5 * time.Minute,
		MaxEntries:  4,
		Now:         func() time.Time { return satNow },
	})

	victims := []string{"v1", "v2", "v3", "v4"}
	for _, v := range victims {
		sat.RecordFailure(v)
		if l, _ := sat.RecordFailure(v); !l {
			t.Fatalf("expected %s to lock", v)
		}
	}

	allowed := 0
	throttled := 0
	for i := 0; i < 25; i++ {
		junk := "flood-" + strconv.Itoa(i)
		if l, r := sat.Check(junk); l {
			if r <= 0 {
				t.Fatalf("expected positive retryAfter when throttled on Check(%s), got %v", junk, r)
			}
			throttled++
		} else {
			if i == 0 && r != 0 {
				t.Fatalf("SEC-12 regression: unexpected retryAfter on allowed Check(%s): %v", junk, r)
			}
			allowed++
		}
		if l, r := sat.RecordFailure(junk); l {
			if r <= 0 {
				t.Fatalf("expected positive retryAfter when throttled on RecordFailure(%s), got %v", junk, r)
			}
			throttled++
		} else {
			allowed++
		}
	}
	if allowed == 0 || allowed > defaultLockoutIPBurst {
		t.Fatalf("SEC-13 regression: expected allowed calls in (0, %d], got allowed=%d throttled=%d", defaultLockoutIPBurst, allowed, throttled)
	}
	if throttled == 0 {
		t.Fatalf("SEC-13 regression: legacy Check/RecordFailure failed open under saturation (allowed=%d, throttled=0)", allowed)
	}
	if sat.Len() != 4 {
		t.Fatalf("expected saturated Len == 4, got %d", sat.Len())
	}
	for _, v := range victims {
		if l, r := sat.Check(v); !l || r != time.Minute {
			t.Fatalf("SEC-6 regression: actively locked victim %s was evicted or altered: locked=%v retry=%v", v, l, r)
		}
	}

	// Once active lockouts expire, capacity recovers automatically.
	satNow = satNow.Add(time.Minute)
	if l, _ := sat.Check("new-user"); l {
		t.Fatalf("expected new-user unlocked after active lockouts expired")
	}
	if l, _ := sat.RecordFailure("new-user"); l {
		t.Fatalf("expected first failure for new-user not to lock after capacity recovery")
	}
}

func TestLockoutFullTableFallbackIPPreventsSiteWideDoS(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	lo := NewAccountLockout(LockoutConfig{
		MaxAttempts:       2,
		Window:            15 * time.Minute,
		BaseLockout:       5 * time.Minute,
		MaxLockout:        time.Hour,
		MaxEntries:        defaultLockoutMaxEntries, // 10,000
		IPRate:            1.0,
		IPBurst:           5,
		TrustedProxyCIDRs: []string{"10.0.0.0/8"},
		Now:               func() time.Time { return now },
	})

	const (
		attackerIP = "198.51.100.10"
		legitIP    = "203.0.113.5"
	)

	// Lock "alice" first (must survive the full-table flood per SEC-6).
	lo.RecordFailureIP("alice", "192.0.2.50")
	if l, r := lo.RecordFailureIP("alice", "192.0.2.50"); !l || r != 5*time.Minute {
		t.Fatalf("expected alice locked for 5m, got locked=%v retry=%v", l, r)
	}

	// Attacker floods 10,000 junk usernames until all 10,000 slots are actively locked.
	for i := 0; i < defaultLockoutMaxEntries; i++ {
		user := "junk-" + strconv.Itoa(i)
		lo.RecordFailureIP(user, attackerIP)
		lo.RecordFailureIP(user, attackerIP)
	}

	if got := lo.Len(); got != defaultLockoutMaxEntries {
		t.Fatalf("expected saturated Len == %d, got %d", defaultLockoutMaxEntries, got)
	}

	// SEC-6: "alice" MUST remain locked regardless of caller IP.
	if l, r := lo.Check("alice"); !l || r != 5*time.Minute {
		t.Fatalf("SEC-6 regression: Check(alice) = (%v, %v), want (true, 5m)", l, r)
	}
	if l, r := lo.CheckIP("alice", legitIP); !l || r != 5*time.Minute {
		t.Fatalf("SEC-6 regression: CheckIP(alice, legitIP) = (%v, %v), want (true, 5m)", l, r)
	}

	// SEC-12: Legitimate untried user "bob" from normal IP MUST NOT be locked out.
	if l, r := lo.Check("bob"); l || r != 0 {
		t.Fatalf("SEC-12 regression: plain Check(bob) = (%v, %v), want (false, 0)", l, r)
	}
	if l, r := lo.CheckIP("bob", legitIP); l || r != 0 {
		t.Fatalf("SEC-12 regression: CheckIP(bob, legitIP) = (%v, %v), want (false, 0)", l, r)
	}
	if l, r := lo.RecordFailureIP("bob", legitIP); l || r != 0 {
		t.Fatalf("SEC-12 regression: first RecordFailureIP(bob, legitIP) = (%v, %v), want (false, 0)", l, r)
	}

	// Attacker IP MUST be throttled under saturation on further unknown accounts.
	if l, r := lo.CheckIP("charlie", attackerIP); !l || r <= 0 {
		t.Fatalf("expected flooding attacker IP %s to be throttled on CheckIP, got locked=%v retry=%v", attackerIP, l, r)
	}
	if l, r := lo.RecordFailureIP("charlie", attackerIP); !l || r <= 0 {
		t.Fatalf("expected flooding attacker IP %s to be throttled on RecordFailureIP, got locked=%v retry=%v", attackerIP, l, r)
	}

	// Request helpers with TrustedProxyCIDRs: legitimate user behind trusted proxy
	// passes while attacker behind the same proxy is throttled.
	legitReq := httptest.NewRequest(http.MethodPost, "https://example.com/login", nil)
	legitReq.RemoteAddr = "10.0.0.5:43210"
	legitReq.Header.Set("X-Forwarded-For", legitIP)
	if l, r := lo.CheckRequest(legitReq, "bob"); l || r != 0 {
		t.Fatalf("CheckRequest(legitReq, bob) = (%v, %v), want (false, 0)", l, r)
	}

	attackReq := httptest.NewRequest(http.MethodPost, "https://example.com/login", nil)
	attackReq.RemoteAddr = "10.0.0.5:43211"
	attackReq.Header.Set("X-Forwarded-For", attackerIP)
	if l, r := lo.CheckRequest(attackReq, "charlie"); !l || r <= 0 {
		t.Fatalf("CheckRequest(attackReq, charlie) expected throttled, got locked=%v retry=%v", l, r)
	}
	if l, r := lo.RecordFailureRequest(attackReq, "charlie"); !l || r <= 0 {
		t.Fatalf("RecordFailureRequest(attackReq, charlie) expected throttled, got locked=%v retry=%v", l, r)
	}

	// Untrusted direct peer spoofing X-Forwarded-For cannot impersonate legitIP.
	spoofReq := httptest.NewRequest(http.MethodPost, "https://example.com/login", nil)
	spoofReq.RemoteAddr = attackerIP + ":12345"
	spoofReq.Header.Set("X-Forwarded-For", legitIP)
	if l, r := lo.CheckRequest(spoofReq, "charlie"); !l || r <= 0 {
		t.Fatalf("spoofed X-Forwarded-For from untrusted peer bypassed IP throttle: locked=%v retry=%v", l, r)
	}

	// IPv6 /64 grouping under saturation: exhausting one IPv6 address in a /64
	// throttles sibling addresses in the same /64 while leaving another /64 open.
	for i := 0; i < 6; i++ {
		lo.RecordFailureIP("v6-user-"+strconv.Itoa(i), "2001:db8:abcd:1::1")
	}
	if l, r := lo.CheckIP("v6-other", "2001:db8:abcd:1::9999"); !l || r <= 0 {
		t.Fatalf("expected IPv6 /64 sibling to be throttled, got locked=%v retry=%v", l, r)
	}
	if l, r := lo.CheckIP("v6-other", "2001:db8:abcd:2::1"); l || r != 0 {
		t.Fatalf("expected distinct IPv6 /64 to be allowed, got locked=%v retry=%v", l, r)
	}
}

func TestLockoutFullTablePoliciesFailClosedAndFailOpen(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

	t.Run("LockoutFailClosed", func(t *testing.T) {
		satNow := now
		sat := NewAccountLockout(LockoutConfig{
			MaxAttempts:     2,
			Window:          10 * time.Minute,
			BaseLockout:     time.Minute,
			MaxLockout:      5 * time.Minute,
			MaxEntries:      4,
			FullTablePolicy: LockoutFailClosed,
			Now:             func() time.Time { return satNow },
		})

		victims := []string{"v1", "v2", "v3", "v4"}
		for _, v := range victims {
			sat.RecordFailure(v)
			if l, _ := sat.RecordFailure(v); !l {
				t.Fatalf("expected %s to lock", v)
			}
		}

		// Unknown keys must fail closed while all 4 actively locked entries remain.
		for i := 0; i < 10; i++ {
			junk := "flood-" + strconv.Itoa(i)
			if l, r := sat.Check(junk); !l || r <= 0 {
				t.Fatalf("LockoutFailClosed Check(%s): expected fail closed, got locked=%v retry=%v", junk, l, r)
			}
			if l, r := sat.CheckIP(junk, "203.0.113.5"); !l || r <= 0 {
				t.Fatalf("LockoutFailClosed CheckIP(%s): expected fail closed, got locked=%v retry=%v", junk, l, r)
			}
			if l, r := sat.RecordFailure(junk); !l || r <= 0 {
				t.Fatalf("LockoutFailClosed RecordFailure(%s): expected fail closed, got locked=%v retry=%v", junk, l, r)
			}
		}
		if sat.Len() != 4 {
			t.Fatalf("expected Len == 4, got %d", sat.Len())
		}
		for _, v := range victims {
			if l, r := sat.Check(v); !l || r != time.Minute {
				t.Fatalf("actively locked victim %s altered: locked=%v retry=%v", v, l, r)
			}
		}

		// Capacity recovers automatically once active lockouts expire.
		satNow = satNow.Add(time.Minute)
		if l, _ := sat.Check("new-user"); l {
			t.Fatalf("expected new-user unlocked after active lockouts expired")
		}
	})

	t.Run("LockoutFailOpen", func(t *testing.T) {
		sat := NewAccountLockout(LockoutConfig{
			MaxAttempts:     2,
			Window:          10 * time.Minute,
			BaseLockout:     time.Minute,
			MaxLockout:      5 * time.Minute,
			MaxEntries:      2,
			FullTablePolicy: LockoutFailOpen,
			Now:             func() time.Time { return now },
		})
		for _, v := range []string{"alice", "locked-2"} {
			sat.RecordFailure(v)
			sat.RecordFailure(v)
		}
		// Locked entries are still never evicted (SEC-6).
		for i := 0; i < 20; i++ {
			if l, r := sat.CheckIP("bob", "198.51.100.10"); l || r != 0 {
				t.Fatalf("LockoutFailOpen CheckIP(bob) = (%v, %v), want (false, 0)", l, r)
			}
			if l, r := sat.RecordFailureIP("bob", "198.51.100.10"); l || r != 0 {
				t.Fatalf("LockoutFailOpen RecordFailureIP(bob) = (%v, %v), want (false, 0)", l, r)
			}
		}
		if l, r := sat.Check("alice"); !l || r != time.Minute {
			t.Fatalf("SEC-6 regression under LockoutFailOpen: alice = (%v, %v)", l, r)
		}
	})
}

func TestLegacyLockoutSaturationThrottles(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

	t.Run("default LockoutFallbackIP throttles legacy Check and RecordFailure", func(t *testing.T) {
		const maxEntries = 50
		const ipBurst = 10
		lo := NewAccountLockout(LockoutConfig{
			MaxAttempts: 2,
			Window:      15 * time.Minute,
			BaseLockout: 5 * time.Minute,
			MaxLockout:  time.Hour,
			MaxEntries:  maxEntries,
			IPRate:      1.0,
			IPBurst:     ipBurst,
			Now:         func() time.Time { return now },
		})

		// Fill all 50 slots with actively locked entries via legacy RecordFailure.
		for i := 0; i < maxEntries; i++ {
			acct := "victim-" + strconv.Itoa(i)
			lo.RecordFailure(acct)
			if l, r := lo.RecordFailure(acct); !l || r != 5*time.Minute {
				t.Fatalf("expected %s locked for 5m, got (%v, %v)", acct, l, r)
			}
		}
		if lo.Len() != maxEntries {
			t.Fatalf("expected saturated Len=%d, got %d", maxEntries, lo.Len())
		}

		// Simulate 100 brute-force guesses against unknown accounts via legacy
		// Check + RecordFailure without client IP. Previously all 100/100 passed.
		allowedChecks, blockedChecks := 0, 0
		allowedFailures, blockedFailures := 0, 0
		for i := 0; i < 100; i++ {
			target := "guess-" + strconv.Itoa(i)
			if l, r := lo.Check(target); l {
				if r <= 0 {
					t.Fatalf("expected positive retryAfter on blocked Check(%s), got %v", target, r)
				}
				blockedChecks++
			} else {
				allowedChecks++
			}
			if l, r := lo.RecordFailure(target); l {
				if r <= 0 {
					t.Fatalf("expected positive retryAfter on blocked RecordFailure(%s), got %v", target, r)
				}
				blockedFailures++
			} else {
				allowedFailures++
			}
		}

		totalAllowed := allowedChecks + allowedFailures
		if totalAllowed != ipBurst {
			t.Fatalf("SEC-13 regression: expected total allowed=%d (burst), got allowedChecks=%d allowedFailures=%d (total=%d) blockedChecks=%d blockedFailures=%d",
				ipBurst, allowedChecks, allowedFailures, totalAllowed, blockedChecks, blockedFailures)
		}
		if blockedChecks == 0 || blockedFailures == 0 {
			t.Fatalf("SEC-13 regression: expected both Check and RecordFailure to throttle, got blockedChecks=%d blockedFailures=%d",
				blockedChecks, blockedFailures)
		}

		// SEC-6: all actively locked entries remain intact.
		if l, r := lo.Check("victim-0"); !l || r != 5*time.Minute {
			t.Fatalf("SEC-6 regression: victim-0 unlocked or altered: (%v, %v)", l, r)
		}

		// Verify isolation from IP-scoped callers: a legitimate IP is NOT
		// affected by legacy callers exhausting "__no_ip__".
		if l, r := lo.CheckIP("legit-new", "203.0.113.42"); l || r != 0 {
			t.Fatalf("expected legitimate IP unaffected by __no_ip__ bucket exhaustion, got (%v, %v)", l, r)
		}
	})

	t.Run("explicit LockoutFailClosed blocks all legacy guesses", func(t *testing.T) {
		const maxEntries = 10
		lo := NewAccountLockout(LockoutConfig{
			MaxAttempts:     2,
			Window:          15 * time.Minute,
			BaseLockout:     5 * time.Minute,
			MaxEntries:      maxEntries,
			FullTablePolicy: LockoutFailClosed,
			Now:             func() time.Time { return now },
		})
		for i := 0; i < maxEntries; i++ {
			acct := "vc-" + strconv.Itoa(i)
			lo.RecordFailure(acct)
			lo.RecordFailure(acct)
		}
		for i := 0; i < 100; i++ {
			target := "fc-guess-" + strconv.Itoa(i)
			if l, r := lo.Check(target); !l || r <= 0 {
				t.Fatalf("LockoutFailClosed Check(%s) = (%v, %v), want blocked", target, l, r)
			}
			if l, r := lo.RecordFailure(target); !l || r <= 0 {
				t.Fatalf("LockoutFailClosed RecordFailure(%s) = (%v, %v), want blocked", target, l, r)
			}
		}
	})

	t.Run("explicit LockoutFailOpen still allows legacy guesses", func(t *testing.T) {
		const maxEntries = 10
		lo := NewAccountLockout(LockoutConfig{
			MaxAttempts:     2,
			Window:          15 * time.Minute,
			BaseLockout:     5 * time.Minute,
			MaxEntries:      maxEntries,
			FullTablePolicy: LockoutFailOpen,
			Now:             func() time.Time { return now },
		})
		for i := 0; i < maxEntries; i++ {
			acct := "vo-" + strconv.Itoa(i)
			lo.RecordFailure(acct)
			lo.RecordFailure(acct)
		}
		for i := 0; i < 100; i++ {
			target := "fo-guess-" + strconv.Itoa(i)
			if l, r := lo.Check(target); l || r != 0 {
				t.Fatalf("LockoutFailOpen Check(%s) = (%v, %v), want allowed", target, l, r)
			}
			if l, r := lo.RecordFailure(target); l || r != 0 {
				t.Fatalf("LockoutFailOpen RecordFailure(%s) = (%v, %v), want allowed", target, l, r)
			}
		}
	})
}

func TestCookieSessionPayloadIsEncrypted(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	secret := makeTestSecret(55)
	codec, err := NewCookieCodec[testUser](CookieConfig{
		Secret: secret,
		TTL:    time.Hour,
		Now:    func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewCookieCodec: %v", err)
	}

	sess := Session[testUser]{
		User: testUser{
			ID:    "usr-sensitive-99",
			Email: "secret-email@example.com",
			Role:  "admin-role",
		},
		ID:        "sess-secret-id-42",
		CSRFToken: "csrf-secret-token-xyz",
	}

	rec := httptest.NewRecorder()
	if err := codec.SetCookie(rec, sess); err != nil {
		t.Fatalf("SetCookie: %v", err)
	}
	cookieVal := rec.Result().Cookies()[0].Value
	if !strings.HasPrefix(cookieVal, "v2.") {
		t.Fatalf("expected v2. encrypted cookie prefix, got %q", cookieVal)
	}

	sensitive := []string{
		"secret-email@example.com",
		"admin-role",
		"usr-sensitive-99",
		"sess-secret-id-42",
		"csrf-secret-token-xyz",
	}
	checkNoLeak := func(label, s string) {
		t.Helper()
		for _, needle := range sensitive {
			if strings.Contains(s, needle) {
				t.Fatalf("SEC-8 leak: %s contains plaintext %q", label, needle)
			}
		}
	}

	checkNoLeak("raw cookie", cookieVal)
	for i, part := range strings.Split(cookieVal, ".") {
		checkNoLeak("part "+strconv.Itoa(i), part)
		for _, enc := range []*base64.Encoding{
			base64.RawURLEncoding,
			base64.URLEncoding,
			base64.RawStdEncoding,
			base64.StdEncoding,
		} {
			if dec, err := enc.DecodeString(part); err == nil {
				checkNoLeak("base64-decoded part "+strconv.Itoa(i), string(dec))
			}
		}
	}

	// Random nonce ensures two encodings of the same session differ.
	tok1, err := codec.Encode(sess)
	if err != nil {
		t.Fatalf("Encode #1: %v", err)
	}
	tok2, err := codec.Encode(sess)
	if err != nil {
		t.Fatalf("Encode #2: %v", err)
	}
	if tok1 == tok2 {
		t.Fatalf("expected distinct ciphertexts due to random 12-byte GCM nonce")
	}

	// Legacy unencrypted HMAC-signed token must be rejected cleanly.
	payloadJSON, _ := json.Marshal(sess)
	payloadB64 := base64.RawURLEncoding.EncodeToString(payloadJSON)
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(payloadB64))
	legacyToken := payloadB64 + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if _, err := codec.Decode(legacyToken); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature for legacy plaintext HMAC token, got %v", err)
	}
	legacyReq := httptest.NewRequest(http.MethodGet, "https://example.com/", nil)
	legacyReq.AddCookie(&http.Cookie{Name: "fw_session", Value: legacyToken})
	if _, ok := codec.FromRequest(legacyReq); ok {
		t.Fatalf("FromRequest must reject legacy plaintext HMAC cookie")
	}
}

func TestCookieSessionRevocationInvalidatesStolenCookie(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

	t.Run("with SessionStore Logout Revoke and Delete", func(t *testing.T) {
		store := NewMemorySessionStore[testUser]()
		store.now = func() time.Time { return now }

		codec, err := NewCookieCodec[testUser](CookieConfig{
			Secret: makeTestSecret(88),
			TTL:    time.Hour,
			Now:    func() time.Time { return now },
		})
		if err != nil {
			t.Fatalf("NewCookieCodec: %v", err)
		}
		codec.WithSessionStore(store)

		// Issue session cookie -> persists in store.
		sess := Session[testUser]{
			User: testUser{ID: "u1", Email: "alice@example.com", Role: "admin"},
			ID:   "sid-stolen-1",
		}
		rec := httptest.NewRecorder()
		if err := codec.SetCookie(rec, sess); err != nil {
			t.Fatalf("SetCookie: %v", err)
		}
		stolenCookie := rec.Result().Cookies()[0]

		// Stolen cookie works before logout.
		req := httptest.NewRequest(http.MethodGet, "https://example.com/admin", nil)
		req.AddCookie(stolenCookie)
		got, ok := codec.FromRequest(req)
		if !ok || got.ID != sess.ID || got.User.Email != "alice@example.com" {
			t.Fatalf("expected valid session before logout, got (%+v, %v)", got, ok)
		}

		// User logs out -> clears cookie and deletes session from store.
		logoutRec := httptest.NewRecorder()
		if err := codec.Logout(logoutRec, req); err != nil {
			t.Fatalf("Logout: %v", err)
		}
		if cookies := logoutRec.Result().Cookies(); len(cookies) != 1 || cookies[0].MaxAge != -1 {
			t.Fatalf("expected Logout to clear cookie, got %+v", cookies)
		}

		// Attacker replays stolen cookie -> MUST be rejected immediately!
		replayReq := httptest.NewRequest(http.MethodGet, "https://example.com/admin", nil)
		replayReq.AddCookie(stolenCookie)
		if _, ok := codec.FromRequest(replayReq); ok {
			t.Fatalf("SEC-8 regression: stolen cookie accepted after Logout!")
		}
		if _, err := codec.VerifyRequest(replayReq); !errors.Is(err, ErrSessionRevoked) {
			t.Fatalf("expected ErrSessionRevoked on replay, got %v", err)
		}

		// Revoke(ctx, id) invalidates stolen cookie (e.g. admin bans user).
		sess2 := Session[testUser]{User: testUser{ID: "u2"}, ID: "sid-ban-2"}
		rec2 := httptest.NewRecorder()
		if err := codec.SetCookie(rec2, sess2); err != nil {
			t.Fatalf("SetCookie #2: %v", err)
		}
		stolen2 := rec2.Result().Cookies()[0]
		if err := codec.Revoke(context.Background(), sess2.ID); err != nil {
			t.Fatalf("Revoke: %v", err)
		}
		replayReq2 := httptest.NewRequest(http.MethodGet, "https://example.com/", nil)
		replayReq2.AddCookie(stolen2)
		if _, ok := codec.FromRequest(replayReq2); ok {
			t.Fatalf("stolen cookie accepted after Revoke!")
		}

		// Direct store.Delete(ctx, id) also invalidates stolen cookie.
		sess3 := Session[testUser]{User: testUser{ID: "u3"}, ID: "sid-del-3"}
		rec3 := httptest.NewRecorder()
		if err := codec.SetCookie(rec3, sess3); err != nil {
			t.Fatalf("SetCookie #3: %v", err)
		}
		stolen3 := rec3.Result().Cookies()[0]
		if err := store.Delete(context.Background(), sess3.ID); err != nil {
			t.Fatalf("store.Delete: %v", err)
		}
		replayReq3 := httptest.NewRequest(http.MethodGet, "https://example.com/", nil)
		replayReq3.AddCookie(stolen3)
		if _, ok := codec.FromRequest(replayReq3); ok {
			t.Fatalf("stolen cookie accepted after store.Delete!")
		}

		// Empty Session.ID rejected when SessionStore is bound.
		emptyRec := httptest.NewRecorder()
		if err := codec.SetCookie(emptyRec, Session[testUser]{User: testUser{ID: "no-id"}}); !errors.Is(err, ErrInvalidSessionID) {
			t.Fatalf("expected ErrInvalidSessionID for empty session ID with bound store, got %v", err)
		}
	})

	t.Run("in-memory revocation without SessionStore", func(t *testing.T) {
		codec, err := NewCookieCodec[testUser](CookieConfig{
			Secret: makeTestSecret(99),
			TTL:    time.Hour,
			Now:    func() time.Time { return now },
		})
		if err != nil {
			t.Fatalf("NewCookieCodec: %v", err)
		}

		sess := Session[testUser]{User: testUser{ID: "u1"}, ID: "sid-stateless-1"}
		rec := httptest.NewRecorder()
		if err := codec.SetCookie(rec, sess); err != nil {
			t.Fatalf("SetCookie: %v", err)
		}
		stolen := rec.Result().Cookies()[0]

		req := httptest.NewRequest(http.MethodGet, "https://example.com/", nil)
		req.AddCookie(stolen)
		if _, ok := codec.FromRequest(req); !ok {
			t.Fatalf("expected valid session before Logout")
		}

		logoutRec := httptest.NewRecorder()
		if err := codec.Logout(logoutRec, req); err != nil {
			t.Fatalf("Logout: %v", err)
		}
		if _, ok := codec.FromRequest(req); ok {
			t.Fatalf("stolen cookie accepted after Logout without SessionStore!")
		}
		if _, err := codec.VerifyRequest(req); !errors.Is(err, ErrSessionRevoked) {
			t.Fatalf("expected ErrSessionRevoked, got %v", err)
		}
	})
}
