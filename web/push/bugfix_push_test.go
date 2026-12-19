//go:build !js || !wasm

package push

import (
	"encoding/binary"
	"math"
	"strconv"
	"testing"
	"time"
)

func TestBugfixParseRetryAfterOverflow(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

	cases := []struct {
		name string
		raw  string
		want time.Duration
	}{
		{name: "max_exact_seconds", raw: strconv.FormatInt(maxRetryAfterSeconds, 10), want: time.Duration(maxRetryAfterSeconds) * time.Second},
		{name: "one_past_max_saturates", raw: strconv.FormatInt(maxRetryAfterSeconds+1, 10), want: time.Duration(math.MaxInt64)},
		{name: "max_int64_saturates", raw: strconv.FormatInt(math.MaxInt64, 10), want: time.Duration(math.MaxInt64)},
		{name: "beyond_int64_saturates", raw: "99999999999999999999999999999", want: time.Duration(math.MaxInt64)},
		{name: "huge_negative_returns_zero", raw: "-99999999999999999999999999999", want: 0},
		{name: "normal_seconds", raw: "60", want: 60 * time.Second},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseRetryAfter(tc.raw, now)
			if got != tc.want {
				t.Errorf("parseRetryAfter(%q): got %v, want %v", tc.raw, got, tc.want)
			}
			if got < 0 {
				t.Errorf("parseRetryAfter(%q): got negative duration %v", tc.raw, got)
			}
		})
	}
}

func TestBugfixDecryptPayloadRecordSizeBounds(t *testing.T) {
	keys, err := GenerateVAPIDKeys()
	if err != nil {
		t.Fatalf("GenerateVAPIDKeys: got %v, want nil", err)
	}
	auth := encodeBase64URL(make([]byte, 16))
	enc, err := EncryptPayload(PushSubscription{
		Endpoint: "https://push.example.test/v1",
		P256DH:   keys.PublicKey,
		Auth:     auth,
	}, []byte("hello"))
	if err != nil {
		t.Fatalf("EncryptPayload: got %v, want nil", err)
	}

	invalidCases := []struct {
		name string
		rs   uint32
	}{
		{name: "zero", rs: 0},
		{name: "too_small", rs: aesGCMTagSize + 1},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			tampered := append([]byte(nil), enc...)
			binary.BigEndian.PutUint32(tampered[saltSize:saltSize+4], tc.rs)
			if _, err := DecryptPayloadForTest(keys.PrivateKey, auth, tampered); err == nil {
				t.Errorf("DecryptPayloadForTest(rs=%d): got nil, want error", tc.rs)
			}
		})
	}

	t.Run("max_uint32_no_overflow_panic", func(t *testing.T) {
		tampered := append([]byte(nil), enc...)
		binary.BigEndian.PutUint32(tampered[saltSize:saltSize+4], math.MaxUint32)
		got, err := DecryptPayloadForTest(keys.PrivateKey, auth, tampered)
		if uint64(math.MaxUint32) > uint64(math.MaxInt) {
			if err == nil {
				t.Errorf("DecryptPayloadForTest(rs=MaxUint32 on 32-bit): got nil, want error")
			}
			return
		}
		if err != nil {
			t.Fatalf("DecryptPayloadForTest(rs=MaxUint32): got %v, want nil", err)
		}
		if string(got) != "hello" {
			t.Errorf("DecryptPayloadForTest(rs=MaxUint32): got %q, want %q", got, "hello")
		}
	})
}
