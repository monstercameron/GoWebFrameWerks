//go:build (!js || !wasm) && fwexp && goexperiment.runtimesecret

package auth

import (
	"crypto/rand"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestSecretZeroizationCookieCodecRoundTrip(t *testing.T) {
	var insideEnabled bool
	runSecret(func() {
		insideEnabled = SecretZeroizationEnabled()
	})
	outsideEnabled := SecretZeroizationEnabled()
	if outsideEnabled {
		t.Fatal("SecretZeroizationEnabled() = true outside runSecret, want false")
	}
	if !insideEnabled {
		t.Log("runtime/secret compiled in; Enabled() inside runSecret reported false on this platform (supported on linux/amd64 and linux/arm64)")
	}

	type testUser struct {
		ID   string `json:"id"`
		Role string `json:"role"`
	}

	prevSecret := make([]byte, 32)
	currSecret := make([]byte, 32)
	if _, err := rand.Read(prevSecret); err != nil {
		t.Fatalf("rand.Read(prev): %v", err)
	}
	if _, err := rand.Read(currSecret); err != nil {
		t.Fatalf("rand.Read(curr): %v", err)
	}

	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

	prevCodec, err := NewCookieCodec[testUser](CookieConfig{
		Secret: prevSecret,
		Now:    func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewCookieCodec(prev): %v", err)
	}

	currCodec, err := NewCookieCodec[testUser](CookieConfig{
		Secret:          currSecret,
		PreviousSecrets: [][]byte{prevSecret},
		Now:             func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewCookieCodec(curr): %v", err)
	}

	orig := Session[testUser]{
		ID:        "sess-secret-1",
		User:      testUser{ID: "u-42", Role: "admin"},
		ExpiresAt: now.Add(time.Hour),
		CSRFToken: "csrf-token-xyz",
	}

	// Primary key round-trip
	tok, err := currCodec.Encode(orig)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	got, err := currCodec.Decode(tok)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if got.ID != orig.ID || got.User != orig.User || got.CSRFToken != orig.CSRFToken {
		t.Fatalf("Decode mismatch: got %+v, want %+v", got, orig)
	}

	// Key rotation fallback round-trip via PreviousSecrets
	oldTok, err := prevCodec.Encode(orig)
	if err != nil {
		t.Fatalf("prevCodec.Encode: %v", err)
	}
	rotated, err := currCodec.Decode(oldTok)
	if err != nil {
		t.Fatalf("currCodec.Decode(oldTok): %v", err)
	}
	if rotated.ID != orig.ID || rotated.User != orig.User {
		t.Fatalf("rotated mismatch: got %+v, want %+v", rotated, orig)
	}

	// Tampered token rejection
	separator := strings.IndexByte(tok, '.')
	if separator < 0 || separator+1 == len(tok) {
		t.Fatalf("Encode returned malformed token %q", tok)
	}
	firstBodyChar := separator + 1
	tampered := tok[:firstBodyChar]
	if tok[firstBodyChar] == 'A' {
		tampered += "B" + tok[firstBodyChar+1:]
	} else {
		tampered += "A" + tok[firstBodyChar+1:]
	}
	if _, err := currCodec.Decode(tampered); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("tampered Decode err = %v, want ErrInvalidSignature", err)
	}
}
