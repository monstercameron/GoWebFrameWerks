//go:build !js || !wasm

package auth

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"
)

func TestPasskeyNativeStubs(t *testing.T) {
	if PasskeySupported() {
		t.Fatalf("expected PasskeySupported() == false on native target")
	}
	if _, err := CreatePasskey(context.Background(), PasskeyCreateOptions{}); !errors.Is(err, ErrPasskeyUnsupported) {
		t.Fatalf("CreatePasskey native: expected ErrPasskeyUnsupported, got %v", err)
	}
	if _, err := RequestPasskey(context.Background(), PasskeyRequestOptions{}); !errors.Is(err, ErrPasskeyUnsupported) {
		t.Fatalf("RequestPasskey native: expected ErrPasskeyUnsupported, got %v", err)
	}
}

func TestPasskeyBase64URLHelpers(t *testing.T) {
	raw := []byte{0xfb, 0xff, 0xfe, 0x01, 0x02, 0x03, 0x04}
	enc := EncodeBase64URL(raw)
	if enc != base64.RawURLEncoding.EncodeToString(raw) {
		t.Fatalf("unexpected EncodeBase64URL: %q", enc)
	}
	dec, err := DecodeBase64URL(enc)
	if err != nil {
		t.Fatalf("DecodeBase64URL(%q): %v", enc, err)
	}
	if !bytes.Equal(dec, raw) {
		t.Fatalf("DecodeBase64URL mismatch: got %x want %x", dec, raw)
	}

	// Reject padded base64url and standard base64 characters ('+', '/').
	padded := base64.URLEncoding.EncodeToString(raw)
	if _, err := DecodeBase64URL(padded); !errors.Is(err, ErrPasskeyInvalid) {
		t.Fatalf("expected ErrPasskeyInvalid for padded base64url %q, got %v", padded, err)
	}
	std := base64.RawStdEncoding.EncodeToString(raw)
	if _, err := DecodeBase64URL(std); !errors.Is(err, ErrPasskeyInvalid) {
		t.Fatalf("expected ErrPasskeyInvalid for standard base64 %q, got %v", std, err)
	}
}

func TestPasskeyOptionValidationAndBuilders(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	store := NewChallengeStore(5*time.Minute, 16)
	store.now = func() time.Time { return now }

	rp := PasskeyRP{ID: "example.com", Name: "Example"}
	user := PasskeyUser{ID: []byte("user-123"), Name: "alice@example.com"}

	createOpts, err := store.BuildCreateOptions("user-123", rp, user, PasskeyDescriptor{
		ID:         []byte("existing-cred"),
		Transports: []string{"internal", "hybrid"},
	})
	if err != nil {
		t.Fatalf("BuildCreateOptions: %v", err)
	}
	if len(createOpts.Challenge) != 32 {
		t.Fatalf("expected 32-byte challenge, got %d", len(createOpts.Challenge))
	}
	if createOpts.User.DisplayName != "alice@example.com" {
		t.Fatalf("expected DisplayName fallback to Name, got %q", createOpts.User.DisplayName)
	}
	if createOpts.TimeoutMS != defaultPasskeyTimeoutMS {
		t.Fatalf("expected default TimeoutMS=%d, got %d", defaultPasskeyTimeoutMS, createOpts.TimeoutMS)
	}
	if err := store.Consume("user-123", createOpts.Challenge); err != nil {
		t.Fatalf("Consume challenge from BuildCreateOptions: %v", err)
	}

	reqOpts, err := store.BuildRequestOptions("user-123", "example.com", PasskeyDescriptor{
		ID:         []byte("cred-1"),
		Transports: []string{"internal"},
	})
	if err != nil {
		t.Fatalf("BuildRequestOptions: %v", err)
	}
	if reqOpts.RPID != "example.com" || len(reqOpts.Challenge) != 32 || len(reqOpts.AllowCredentials) != 1 {
		t.Fatalf("unexpected reqOpts: %+v", reqOpts)
	}
	if err := store.Consume("user-123", reqOpts.Challenge); err != nil {
		t.Fatalf("Consume challenge from BuildRequestOptions: %v", err)
	}

	// Invalid options rejected without storing a challenge.
	if _, err := store.BuildCreateOptions("bad-user", PasskeyRP{}, user); !errors.Is(err, ErrPasskeyInvalid) {
		t.Fatalf("expected ErrPasskeyInvalid for missing RP.Name, got %v", err)
	}
	if store.Len() != 0 {
		t.Fatalf("expected invalid BuildCreateOptions not to store a challenge, Len=%d", store.Len())
	}

	badCreateCases := []PasskeyCreateOptions{
		{RP: PasskeyRP{Name: ""}, User: user, Challenge: make([]byte, 32)},
		{RP: rp, User: PasskeyUser{Name: "a"}, Challenge: make([]byte, 32)},                       // empty user ID
		{RP: rp, User: PasskeyUser{ID: make([]byte, 65), Name: "a"}, Challenge: make([]byte, 32)}, // >64 byte user ID
		{RP: rp, User: PasskeyUser{ID: []byte("1")}, Challenge: make([]byte, 32)},                 // empty user name
		{RP: rp, User: user, Challenge: make([]byte, 15)},                                         // short challenge
		{RP: rp, User: user, Challenge: make([]byte, 32), TimeoutMS: -1},
		{RP: rp, User: user, Challenge: make([]byte, 32), ResidentKey: "always"},
		{RP: rp, User: user, Challenge: make([]byte, 32), UserVerification: "maybe"},
		{RP: rp, User: user, Challenge: make([]byte, 32), ExcludeCredentials: []PasskeyDescriptor{{ID: nil}}},
	}
	for i, tc := range badCreateCases {
		if err := ValidatePasskeyCreateOptions(tc); !errors.Is(err, ErrPasskeyInvalid) {
			t.Fatalf("badCreateCases[%d]: expected ErrPasskeyInvalid, got %v", i, err)
		}
	}

	badReqCases := []PasskeyRequestOptions{
		{Challenge: make([]byte, 15)},
		{Challenge: make([]byte, 32), TimeoutMS: -5},
		{Challenge: make([]byte, 32), UserVerification: "invalid"},
		{Challenge: make([]byte, 32), AllowCredentials: []PasskeyDescriptor{{ID: []byte{}}}},
	}
	for i, tc := range badReqCases {
		if err := ValidatePasskeyRequestOptions(tc); !errors.Is(err, ErrPasskeyInvalid) {
			t.Fatalf("badReqCases[%d]: expected ErrPasskeyInvalid, got %v", i, err)
		}
	}
}

func TestChallengeStoreGenerateConsumeReplayExpiryAndEviction(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	store := NewChallengeStore(2*time.Minute, 3)
	store.now = func() time.Time { return now }

	// Empty userKey rejected on Issue.
	if _, err := store.Issue(""); !errors.Is(err, ErrPasskeyInvalid) {
		t.Fatalf("expected ErrPasskeyInvalid for empty userKey, got %v", err)
	}

	// CSPRNG challenge generation: 32 bytes and unique across issues.
	c1, err := store.Issue("alice")
	if err != nil {
		t.Fatalf("Issue alice #1: %v", err)
	}
	if len(c1) != 32 {
		t.Fatalf("expected 32-byte challenge, got %d", len(c1))
	}
	c2, err := store.Issue("bob")
	if err != nil {
		t.Fatalf("Issue bob: %v", err)
	}
	if len(c2) != 32 || bytes.Equal(c1, c2) {
		t.Fatalf("expected distinct 32-byte challenges")
	}

	// Mutating returned slice must not corrupt stored challenge.
	c1Copy := append([]byte(nil), c1...)
	c1[0] ^= 0xff
	if err := store.Consume("alice", c1); !errors.Is(err, ErrPasskeyInvalid) {
		t.Fatalf("expected ErrPasskeyInvalid for mutated challenge, got %v", err)
	}

	// Valid consume succeeds once.
	if err := store.Consume("alice", c1Copy); err != nil {
		t.Fatalf("Consume valid challenge: %v", err)
	}

	// Replay rejection: second consume with the same challenge fails.
	if err := store.Consume("alice", c1Copy); !errors.Is(err, ErrChallengeNotFound) {
		t.Fatalf("expected ErrChallengeNotFound on replay, got %v", err)
	}

	// Unknown userKey rejected.
	if err := store.Consume("unknown", c2); !errors.Is(err, ErrChallengeNotFound) {
		t.Fatalf("expected ErrChallengeNotFound for unknown user, got %v", err)
	}

	// Replacing a user's active challenge invalidates the prior one.
	c2New, err := store.Issue("bob")
	if err != nil {
		t.Fatalf("Issue bob replacement: %v", err)
	}
	if err := store.Consume("bob", c2); !errors.Is(err, ErrPasskeyInvalid) {
		t.Fatalf("expected ErrPasskeyInvalid for replaced challenge, got %v", err)
	}

	// Expiry rejection at/past TTL.
	now = now.Add(2 * time.Minute)
	if err := store.Consume("bob", c2New); !errors.Is(err, ErrChallengeExpired) {
		t.Fatalf("expected ErrChallengeExpired after TTL, got %v", err)
	}
	// Expired entry is removed on Consume.
	if err := store.Consume("bob", c2New); !errors.Is(err, ErrChallengeNotFound) {
		t.Fatalf("expected ErrChallengeNotFound after expired entry cleanup, got %v", err)
	}

	// Bounded memory eviction (maxEntries = 3).
	chU1, _ := store.Issue("u1")
	now = now.Add(time.Second)
	chU2, _ := store.Issue("u2")
	now = now.Add(time.Second)
	chU3, _ := store.Issue("u3")
	now = now.Add(time.Second)
	chU4, _ := store.Issue("u4")

	if gotLen := store.Len(); gotLen != 3 {
		t.Fatalf("expected bounded Len=3, got %d", gotLen)
	}
	// Oldest (u1) was evicted.
	if err := store.Consume("u1", chU1); !errors.Is(err, ErrChallengeNotFound) {
		t.Fatalf("expected oldest key u1 to be evicted, got %v", err)
	}
	// Newer entries remain valid.
	if err := store.Consume("u2", chU2); err != nil {
		t.Fatalf("expected u2 to remain valid, got %v", err)
	}
	if err := store.Consume("u3", chU3); err != nil {
		t.Fatalf("expected u3 to remain valid, got %v", err)
	}
	if err := store.Consume("u4", chU4); err != nil {
		t.Fatalf("expected u4 to remain valid, got %v", err)
	}

	// Prune removes expired challenges.
	_, _ = store.Issue("exp-1")
	_, _ = store.Issue("exp-2")
	now = now.Add(3 * time.Minute)
	if pruned := store.Prune(); pruned != 2 {
		t.Fatalf("expected Prune()=2, got %d", pruned)
	}
	if store.Len() != 0 {
		t.Fatalf("expected Len=0 after Prune, got %d", store.Len())
	}

	// Concurrency safety under -race.
	raceStore := NewChallengeStore(time.Minute, 32)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				key := "user-" + strconv.Itoa(id) + "-" + strconv.Itoa(i%10)
				ch, err := raceStore.Issue(key)
				if err != nil {
					t.Errorf("concurrent Issue: %v", err)
					return
				}
				_ = raceStore.Consume(key, ch)
				if i%10 == 0 {
					_ = raceStore.Prune()
				}
			}
		}(g)
	}
	wg.Wait()
	if raceStore.Len() > 32 {
		t.Fatalf("expected raceStore.Len() <= 32, got %d", raceStore.Len())
	}
}

func makeClientDataJSON(t *testing.T, fields map[string]any) []byte {
	t.Helper()
	b, err := json.Marshal(fields)
	if err != nil {
		t.Fatalf("json.Marshal clientData: %v", err)
	}
	return b
}

func TestVerifyClientDataJSON(t *testing.T) {
	challenge := []byte("0123456789abcdef0123456789abcdef")
	challengeB64 := EncodeBase64URL(challenge)
	origin := "https://app.example.com"

	// Valid webauthn.create (crossOrigin omitted).
	validCreate := makeClientDataJSON(t, map[string]any{
		"type":      WebAuthnTypeCreate,
		"challenge": challengeB64,
		"origin":    origin,
	})
	if err := VerifyClientDataJSON(validCreate, WebAuthnTypeCreate, origin, challenge); err != nil {
		t.Fatalf("valid webauthn.create rejected: %v", err)
	}

	// Valid webauthn.get (crossOrigin explicitly false).
	validGet := makeClientDataJSON(t, map[string]any{
		"type":        WebAuthnTypeGet,
		"challenge":   challengeB64,
		"origin":      origin,
		"crossOrigin": false,
	})
	if err := VerifyClientDataJSON(validGet, WebAuthnTypeGet, origin, challenge); err != nil {
		t.Fatalf("valid webauthn.get rejected: %v", err)
	}

	tests := []struct {
		name              string
		raw               []byte
		expectedType      string
		expectedOrigin    string
		expectedChallenge []byte
	}{
		{
			name: "wrong origin host",
			raw: makeClientDataJSON(t, map[string]any{
				"type":      WebAuthnTypeGet,
				"challenge": challengeB64,
				"origin":    "https://evil.example.com",
			}),
			expectedType:      WebAuthnTypeGet,
			expectedOrigin:    origin,
			expectedChallenge: challenge,
		},
		{
			name: "wrong origin trailing slash",
			raw: makeClientDataJSON(t, map[string]any{
				"type":      WebAuthnTypeGet,
				"challenge": challengeB64,
				"origin":    origin + "/",
			}),
			expectedType:      WebAuthnTypeGet,
			expectedOrigin:    origin,
			expectedChallenge: challenge,
		},
		{
			name: "wrong origin scheme",
			raw: makeClientDataJSON(t, map[string]any{
				"type":      WebAuthnTypeGet,
				"challenge": challengeB64,
				"origin":    "http://app.example.com",
			}),
			expectedType:      WebAuthnTypeGet,
			expectedOrigin:    origin,
			expectedChallenge: challenge,
		},
		{
			name: "wrong type create vs get",
			raw: makeClientDataJSON(t, map[string]any{
				"type":      WebAuthnTypeCreate,
				"challenge": challengeB64,
				"origin":    origin,
			}),
			expectedType:      WebAuthnTypeGet,
			expectedOrigin:    origin,
			expectedChallenge: challenge,
		},
		{
			name: "wrong type get vs create",
			raw: makeClientDataJSON(t, map[string]any{
				"type":      WebAuthnTypeGet,
				"challenge": challengeB64,
				"origin":    origin,
			}),
			expectedType:      WebAuthnTypeCreate,
			expectedOrigin:    origin,
			expectedChallenge: challenge,
		},
		{
			name: "unsupported expected type",
			raw: makeClientDataJSON(t, map[string]any{
				"type":      "webauthn.other",
				"challenge": challengeB64,
				"origin":    origin,
			}),
			expectedType:      "webauthn.other",
			expectedOrigin:    origin,
			expectedChallenge: challenge,
		},
		{
			name: "wrong challenge bytes",
			raw: makeClientDataJSON(t, map[string]any{
				"type":      WebAuthnTypeGet,
				"challenge": EncodeBase64URL([]byte("different-challenge-bytes-123456")),
				"origin":    origin,
			}),
			expectedType:      WebAuthnTypeGet,
			expectedOrigin:    origin,
			expectedChallenge: challenge,
		},
		{
			name: "padded base64url challenge rejected",
			raw: makeClientDataJSON(t, map[string]any{
				"type":      WebAuthnTypeGet,
				"challenge": base64.URLEncoding.EncodeToString(challenge),
				"origin":    origin,
			}),
			expectedType:      WebAuthnTypeGet,
			expectedOrigin:    origin,
			expectedChallenge: challenge,
		},
		{
			name: "crossOrigin true rejected",
			raw: makeClientDataJSON(t, map[string]any{
				"type":        WebAuthnTypeGet,
				"challenge":   challengeB64,
				"origin":      origin,
				"crossOrigin": true,
			}),
			expectedType:      WebAuthnTypeGet,
			expectedOrigin:    origin,
			expectedChallenge: challenge,
		},
		{
			name:              "malformed JSON rejected",
			raw:               []byte(`{"type":"webauthn.get",`),
			expectedType:      WebAuthnTypeGet,
			expectedOrigin:    origin,
			expectedChallenge: challenge,
		},
		{
			name:              "empty JSON rejected",
			raw:               nil,
			expectedType:      WebAuthnTypeGet,
			expectedOrigin:    origin,
			expectedChallenge: challenge,
		},
		{
			name:              "empty expectedOrigin rejected",
			raw:               validGet,
			expectedType:      WebAuthnTypeGet,
			expectedOrigin:    "",
			expectedChallenge: challenge,
		},
		{
			name:              "empty expectedChallenge rejected",
			raw:               validGet,
			expectedType:      WebAuthnTypeGet,
			expectedOrigin:    origin,
			expectedChallenge: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := VerifyClientDataJSON(tc.raw, tc.expectedType, tc.expectedOrigin, tc.expectedChallenge); !errors.Is(err, ErrPasskeyInvalid) {
				t.Fatalf("expected ErrPasskeyInvalid, got %v", err)
			}
		})
	}
}
