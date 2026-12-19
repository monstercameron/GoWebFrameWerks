//go:build !js || !wasm

package push

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCoverBase64AndVAPIDKeyValidation(t *testing.T) {
	t.Run("decodeBase64URL", func(t *testing.T) {
		tests := []struct {
			name    string
			in      string
			wantErr error
		}{
			{"empty", "", ErrPushInvalidKey},
			{"whitespace", "   ", ErrPushInvalidKey},
			{"invalid_chars", "!!!not-base64!!!", ErrPushInvalidKey},
			{"valid_with_padding", "AQID=", nil},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				_, err := decodeBase64URL(tc.in)
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("got err %v, want %v", err, tc.wantErr)
				}
			})
		}
	})

	t.Run("decodeVAPIDPublicKey", func(t *testing.T) {
		if _, err := decodeVAPIDPublicKey("bad"); !errors.Is(err, ErrPushInvalidKey) {
			t.Fatalf("got err %v, want %v", err, ErrPushInvalidKey)
		}
		wrongPrefix := make([]byte, 65)
		wrongPrefix[0] = 0x02
		if _, err := decodeVAPIDPublicKey(encodeBase64URL(wrongPrefix)); !errors.Is(err, ErrPushInvalidKey) {
			t.Fatalf("wrong prefix got err %v, want %v", err, ErrPushInvalidKey)
		}
	})
}

func TestCoverClientControllerPaths(t *testing.T) {
	keys, err := GenerateVAPIDKeys()
	if err != nil {
		t.Fatalf("GenerateVAPIDKeys failed: %v", err)
	}

	t.Run("WithClientController_nil_ctx", func(t *testing.T) {
		ctrl := NewClientController()
		//nolint:staticcheck // intentionally testing nil context guard
		ctx := WithClientController(nil, ctrl)
		sub, err := Subscribe(ctx, keys.PublicKey)
		if err != nil {
			t.Fatalf("Subscribe failed: %v", err)
		}
		if sub.Endpoint == "" {
			t.Fatal("expected non-empty subscription endpoint")
		}
	})

	t.Run("controller_states_and_copy_isolation", func(t *testing.T) {
		ctrl := NewClientController()
		ctx := WithClientController(context.Background(), ctrl)

		// SetSubscription copy isolation & nil clearing.
		seed := &PushSubscription{Endpoint: "https://push.example/1", P256DH: "a", Auth: "b"}
		ctrl.SetSubscription(seed)
		seed.Endpoint = "https://mutated.example"
		got, err := GetSubscription(ctx)
		if err != nil {
			t.Fatalf("GetSubscription failed: %v", err)
		}
		if got.Endpoint != "https://push.example/1" {
			t.Fatalf("endpoint got %q, want https://push.example/1", got.Endpoint)
		}
		ctrl.SetSubscription(nil)
		if got, err := GetSubscription(ctx); err != nil || got != nil {
			t.Fatalf("after nil SetSubscription got (%v, %v), want (nil, nil)", got, err)
		}
		if removed, err := Unsubscribe(ctx); err != nil || removed {
			t.Fatalf("empty Unsubscribe got (%v, %v), want (false, nil)", removed, err)
		}

		// Unsupported controller.
		ctrl.SetSupported(false)
		if _, err := Subscribe(ctx, keys.PublicKey); !errors.Is(err, ErrPushUnsupported) {
			t.Fatalf("unsupported Subscribe got %v, want %v", err, ErrPushUnsupported)
		}
		if _, err := GetSubscription(ctx); !errors.Is(err, ErrPushUnsupported) {
			t.Fatalf("unsupported GetSubscription got %v, want %v", err, ErrPushUnsupported)
		}
		if _, err := Unsubscribe(ctx); !errors.Is(err, ErrPushUnsupported) {
			t.Fatalf("unsupported Unsubscribe got %v, want %v", err, ErrPushUnsupported)
		}

		// No controller on context.
		if _, err := GetSubscription(context.Background()); !errors.Is(err, ErrPushUnsupported) {
			t.Fatalf("no-ctrl GetSubscription got %v, want %v", err, ErrPushUnsupported)
		}
		if _, err := Unsubscribe(context.Background()); !errors.Is(err, ErrPushUnsupported) {
			t.Fatalf("no-ctrl Unsubscribe got %v, want %v", err, ErrPushUnsupported)
		}

		// Canceled context checks.
		cctx, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := Subscribe(cctx, keys.PublicKey); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled Subscribe got %v, want context.Canceled", err)
		}
		if _, err := GetSubscription(cctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled GetSubscription got %v, want context.Canceled", err)
		}
		if _, err := Unsubscribe(cctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled Unsubscribe got %v, want context.Canceled", err)
		}
	})
}

func TestCoverBuildVAPIDHeaderValidation(t *testing.T) {
	keys, err := GenerateVAPIDKeys()
	if err != nil {
		t.Fatalf("GenerateVAPIDKeys failed: %v", err)
	}
	otherKeys, err := GenerateVAPIDKeys()
	if err != nil {
		t.Fatalf("GenerateVAPIDKeys failed: %v", err)
	}

	tests := []struct {
		name       string
		endpoint   string
		subscriber string
		keys       VAPIDKeys
		ttl        time.Duration
		now        time.Time
		wantErr    error
	}{
		{"invalid_scheme", "ftp://push.example/1", "mailto:a@b.com", *keys, time.Hour, time.Now(), ErrPushInvalidSubscription},
		{"missing_host", "https:///nohost", "mailto:a@b.com", *keys, time.Hour, time.Now(), ErrPushInvalidSubscription},
		{"bad_subscriber", "https://push.example/1", "tel:123", *keys, time.Hour, time.Now(), ErrPushInvalidKey},
		{"bad_priv_key", "https://push.example/1", "mailto:a@b.com", VAPIDKeys{PrivateKey: "bad"}, time.Hour, time.Now(), ErrPushInvalidKey},
		{"mismatched_pub_key", "https://push.example/1", "mailto:a@b.com", VAPIDKeys{PrivateKey: keys.PrivateKey, PublicKey: otherKeys.PublicKey}, time.Hour, time.Now(), ErrPushInvalidKey},
		{"omitted_pub_derives_and_clamps_ttl", "https://push.example/1", "mailto:a@b.com", VAPIDKeys{PrivateKey: keys.PrivateKey}, 48 * time.Hour, time.Time{}, nil},
		{"default_ttl", "https://push.example/1", "https://example.com", *keys, 0, time.Time{}, nil},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			hdr, err := BuildVAPIDHeader(tc.endpoint, tc.subscriber, tc.keys, tc.ttl, tc.now)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("got err %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if !strings.HasPrefix(hdr, "vapid t=") || !strings.Contains(hdr, ", k="+keys.PublicKey) {
				t.Fatalf("unexpected header %q", hdr)
			}
		})
	}
}

func TestCoverEncryptDecryptValidationAndMultiBlock(t *testing.T) {
	uaPriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate ua key failed: %v", err)
	}
	uaPrivB64 := encodeBase64URL(uaPriv.Bytes())
	uaPubBytes := uaPriv.PublicKey().Bytes()
	auth := make([]byte, authSecretSize)
	if _, err := rand.Read(auth); err != nil {
		t.Fatalf("rand auth failed: %v", err)
	}
	authB64 := encodeBase64URL(auth)
	asPriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate as key failed: %v", err)
	}
	salt := make([]byte, saltSize)
	if _, err := rand.Read(salt); err != nil {
		t.Fatalf("rand salt failed: %v", err)
	}

	t.Run("encrypt_validation", func(t *testing.T) {
		if _, err := EncryptPayload(PushSubscription{P256DH: "bad", Auth: authB64}, []byte("x")); !errors.Is(err, ErrPushInvalidSubscription) {
			t.Fatalf("bad p256dh got %v, want %v", err, ErrPushInvalidSubscription)
		}
		if _, err := EncryptPayload(PushSubscription{P256DH: encodeBase64URL(uaPubBytes), Auth: "short"}, []byte("x")); !errors.Is(err, ErrPushInvalidSubscription) {
			t.Fatalf("bad auth got %v, want %v", err, ErrPushInvalidSubscription)
		}
		if _, err := encryptPayloadDeterministic([]byte{0x04}, auth, []byte("x"), asPriv, salt, 64); !errors.Is(err, ErrPushInvalidSubscription) {
			t.Fatalf("short uaPub got %v, want %v", err, ErrPushInvalidSubscription)
		}
		if _, err := encryptPayloadDeterministic(uaPubBytes, []byte{1}, []byte("x"), asPriv, salt, 64); !errors.Is(err, ErrPushInvalidSubscription) {
			t.Fatalf("short auth got %v, want %v", err, ErrPushInvalidSubscription)
		}
		if _, err := encryptPayloadDeterministic(uaPubBytes, auth, []byte("x"), nil, salt, 64); !errors.Is(err, ErrPushInvalidKey) {
			t.Fatalf("nil priv got %v, want %v", err, ErrPushInvalidKey)
		}
		if _, err := encryptPayloadDeterministic(uaPubBytes, auth, []byte("x"), asPriv, salt, 10); err == nil {
			t.Fatal("expected error for too-small recordSize")
		}
	})

	t.Run("decrypt_validation", func(t *testing.T) {
		validCT, err := encryptPayloadDeterministic(uaPubBytes, auth, []byte("hello"), asPriv, salt, 64)
		if err != nil {
			t.Fatalf("encrypt failed: %v", err)
		}
		if _, err := DecryptPayloadForTest(uaPrivB64, authB64, validCT[:10]); err == nil {
			t.Fatal("expected error for too-short ciphertext")
		}
		if _, err := DecryptPayloadForTest("bad", authB64, validCT); !errors.Is(err, ErrPushInvalidKey) {
			t.Fatalf("bad priv got %v, want %v", err, ErrPushInvalidKey)
		}
		if _, err := DecryptPayloadForTest(uaPrivB64, "bad", validCT); !errors.Is(err, ErrPushInvalidKey) {
			t.Fatalf("bad auth got %v, want %v", err, ErrPushInvalidKey)
		}
		badKeyIDLen := append([]byte(nil), validCT...)
		badKeyIDLen[saltSize+4] = 32
		if _, err := DecryptPayloadForTest(uaPrivB64, authB64, badKeyIDLen); err == nil {
			t.Fatal("expected error for unexpected keyid length")
		}
		badRS := append([]byte(nil), validCT...)
		badRS[saltSize+3] = 4 // rs = 4 < aesGCMTagSize+2
		badRS[saltSize+0], badRS[saltSize+1], badRS[saltSize+2] = 0, 0, 0
		if _, err := DecryptPayloadForTest(uaPrivB64, authB64, badRS); err == nil {
			t.Fatal("expected error for invalid record size")
		}
		tampered := append([]byte(nil), validCT...)
		tampered[len(tampered)-1] ^= 0xFF
		if _, err := DecryptPayloadForTest(uaPrivB64, authB64, tampered); err == nil {
			t.Fatal("expected error for tampered ciphertext")
		}
	})

	t.Run("hkdfExpand_multi_block", func(t *testing.T) {
		out := hkdfExpand([]byte("prk"), []byte("info"), 48)
		if len(out) != 48 {
			t.Fatalf("got len %d, want 48", len(out))
		}
		// Must be deterministic for identical inputs.
		out2 := hkdfExpand([]byte("prk"), []byte("info"), 48)
		if string(out) != string(out2) {
			t.Fatal("hkdfExpand output was not deterministic")
		}
	})
}

func TestCoverSendAndRetryAfter(t *testing.T) {
	keys, err := GenerateVAPIDKeys()
	if err != nil {
		t.Fatalf("GenerateVAPIDKeys failed: %v", err)
	}
	uaPriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate ua key failed: %v", err)
	}
	auth := make([]byte, authSecretSize)
	if _, err := rand.Read(auth); err != nil {
		t.Fatalf("rand auth failed: %v", err)
	}

	t.Run("parseRetryAfter", func(t *testing.T) {
		now := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)
		future := now.Add(90 * time.Second).Format(http.TimeFormat)
		past := now.Add(-10 * time.Second).Format(http.TimeFormat)
		tests := []struct {
			name string
			raw  string
			want time.Duration
		}{
			{"empty", "", 0},
			{"zero", "0", 0},
			{"negative", "-5", 0},
			{"seconds", "45", 45 * time.Second},
			{"http_date_future", future, 90 * time.Second},
			{"http_date_past", past, 0},
			{"invalid", "later", 0},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				if got := parseRetryAfter(tc.raw, now); got != tc.want {
					t.Fatalf("parseRetryAfter(%q) got %v, want %v", tc.raw, got, tc.want)
				}
			})
		}
	})

	t.Run("Send_validation_and_responses", func(t *testing.T) {
		var statusCode int
		var retryAfter string
		var gotUrgency, gotTopic string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotUrgency = r.Header.Get("Urgency")
			gotTopic = r.Header.Get("Topic")
			if retryAfter != "" {
				w.Header().Set("Retry-After", retryAfter)
			}
			w.WriteHeader(statusCode)
		}))
		t.Cleanup(srv.Close)

		sub := PushSubscription{
			Endpoint: srv.URL,
			P256DH:   encodeBase64URL(uaPriv.PublicKey().Bytes()),
			Auth:     encodeBase64URL(auth),
		}
		opts := SendOptions{
			Subscriber: "mailto:ops@example.com",
			VAPID:      *keys,
			Urgency:    "high",
			Topic:      "alerts",
			HTTPClient: srv.Client(),
		}

		// Canceled context.
		cctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := Send(cctx, sub, []byte("hi"), opts); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled Send got %v, want context.Canceled", err)
		}

		// Invalid urgency.
		badOpts := opts
		badOpts.Urgency = "urgent"
		if _, err := Send(context.Background(), sub, nil, badOpts); err == nil {
			t.Fatal("expected error for invalid urgency")
		}

		// 201 empty payload sets Urgency & Topic.
		statusCode = http.StatusCreated
		res, err := Send(context.Background(), sub, nil, opts)
		if err != nil || res.StatusCode != http.StatusCreated {
			t.Fatalf("201 Send got (%+v, %v)", res, err)
		}
		if gotUrgency != "high" || gotTopic != "alerts" {
			t.Fatalf("headers got urgency=%q topic=%q, want high/alerts", gotUrgency, gotTopic)
		}

		// 429 rate limited.
		statusCode = http.StatusTooManyRequests
		retryAfter = "30"
		res, err = Send(context.Background(), sub, []byte("msg"), opts)
		if !errors.Is(err, ErrRateLimited) || res.RetryAfter != 30*time.Second {
			t.Fatalf("429 Send got (%+v, %v), want ErrRateLimited + 30s", res, err)
		}

		// 500 server error.
		statusCode = http.StatusInternalServerError
		retryAfter = ""
		if _, err := Send(context.Background(), sub, nil, opts); err == nil {
			t.Fatal("expected error for HTTP 500")
		}
	})
}
