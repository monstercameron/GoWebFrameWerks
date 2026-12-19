//go:build !js || !wasm

package auth

import (
	"errors"
	"testing"
	"time"
)

func TestCookieCodecDecodeRejectsNonCanonicalBase64URL(t *testing.T) {
	type user struct{ ID string }
	codec, err := NewCookieCodec[user](CookieConfig{
		Secret: []byte("0123456789abcdef0123456789abcdef"),
		TTL:    time.Hour,
	})
	if err != nil {
		t.Fatalf("NewCookieCodec error: %v", err)
	}

	tok, err := codec.Encode(Session[user]{User: user{ID: "u1"}})
	if err != nil {
		t.Fatalf("Encode error: %v", err)
	}

	// Sanity check: unmodified token decodes.
	if _, err := codec.Decode(tok); err != nil {
		t.Fatalf("Decode valid token error: %v", err)
	}

	mid := len(tok) / 2
	cases := []struct {
		name string
		bad  string
	}{
		{name: "embedded LF", bad: tok[:mid] + "\n" + tok[mid:]},
		{name: "embedded CR", bad: tok[:mid] + "\r" + tok[mid:]},
		{name: "embedded CRLF", bad: tok[:mid] + "\r\n" + tok[mid:]},
		{name: "leading LF in body", bad: tok[:3] + "\n" + tok[3:]},
		{name: "trailing CR in body", bad: tok + "\r"},
		{name: "trailing equals padding", bad: tok + "="},
		{name: "embedded space", bad: tok[:mid] + " " + tok[mid:]},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := codec.Decode(tc.bad); !errors.Is(err, ErrInvalidToken) {
				t.Errorf("Decode(%s) got %v, want ErrInvalidToken", tc.name, err)
			}
		})
	}
}
