//go:build !js || !wasm

package push

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func generateTestUserAgent(t *testing.T, endpoint string) (sub PushSubscription, uaPrivB64 string) {
	t.Helper()
	uaPriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate UA key: %v", err)
	}
	auth := make([]byte, 16)
	if _, err := rand.Read(auth); err != nil {
		t.Fatalf("generate auth secret: %v", err)
	}
	return PushSubscription{
		Endpoint: endpoint,
		P256DH:   encodeBase64URL(uaPriv.PublicKey().Bytes()),
		Auth:     encodeBase64URL(auth),
	}, encodeBase64URL(uaPriv.Bytes())
}

func TestVAPIDKeyGenAndHeaderVerification(t *testing.T) {
	keys, err := GenerateVAPIDKeys()
	if err != nil {
		t.Fatalf("GenerateVAPIDKeys error: %v", err)
	}
	pubBytes, err := base64.RawURLEncoding.DecodeString(keys.PublicKey)
	if err != nil {
		t.Fatalf("decode public key: %v", err)
	}
	if len(pubBytes) != 65 || pubBytes[0] != 0x04 {
		t.Fatalf("unexpected public key length=%d prefix=0x%02x", len(pubBytes), pubBytes[0])
	}
	privBytes, err := base64.RawURLEncoding.DecodeString(keys.PrivateKey)
	if err != nil {
		t.Fatalf("decode private key: %v", err)
	}
	if len(privBytes) != 32 {
		t.Fatalf("unexpected private key length=%d, want 32", len(privBytes))
	}

	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	hdr, err := BuildVAPIDHeader(
		"https://fcm.googleapis.com/fcm/send/token-123",
		"mailto:ops@example.com",
		*keys,
		2*time.Hour,
		now,
	)
	if err != nil {
		t.Fatalf("BuildVAPIDHeader error: %v", err)
	}
	if !strings.HasPrefix(hdr, "vapid t=") {
		t.Fatalf("header missing vapid prefix: %q", hdr)
	}

	parts := strings.Split(strings.TrimPrefix(hdr, "vapid "), ", ")
	if len(parts) != 2 || !strings.HasPrefix(parts[0], "t=") || !strings.HasPrefix(parts[1], "k=") {
		t.Fatalf("unexpected Authorization header format: %q", hdr)
	}
	jwtToken := strings.TrimPrefix(parts[0], "t=")
	kParam := strings.TrimPrefix(parts[1], "k=")
	if kParam != keys.PublicKey {
		t.Fatalf("k param mismatch: got %q, want %q", kParam, keys.PublicKey)
	}

	jwtSegs := strings.Split(jwtToken, ".")
	if len(jwtSegs) != 3 {
		t.Fatalf("JWT segment count got %d, want 3", len(jwtSegs))
	}

	hdrJSON, err := base64.RawURLEncoding.DecodeString(jwtSegs[0])
	if err != nil {
		t.Fatalf("decode JWT header: %v", err)
	}
	var jwtHdr map[string]string
	if err := json.Unmarshal(hdrJSON, &jwtHdr); err != nil {
		t.Fatalf("unmarshal JWT header: %v", err)
	}
	if jwtHdr["typ"] != "JWT" || jwtHdr["alg"] != "ES256" {
		t.Fatalf("unexpected JWT header: %v", jwtHdr)
	}

	claimsJSON, err := base64.RawURLEncoding.DecodeString(jwtSegs[1])
	if err != nil {
		t.Fatalf("decode JWT claims: %v", err)
	}
	var claims vapidJWTClaims
	if err := json.Unmarshal(claimsJSON, &claims); err != nil {
		t.Fatalf("unmarshal JWT claims: %v", err)
	}
	if claims.Aud != "https://fcm.googleapis.com" {
		t.Fatalf("aud got %q, want https://fcm.googleapis.com", claims.Aud)
	}
	if claims.Sub != "mailto:ops@example.com" {
		t.Fatalf("sub got %q, want mailto:ops@example.com", claims.Sub)
	}
	wantExp := now.Add(2 * time.Hour).Unix()
	if claims.Exp != wantExp {
		t.Fatalf("exp got %d, want %d", claims.Exp, wantExp)
	}

	sigBytes, err := base64.RawURLEncoding.DecodeString(jwtSegs[2])
	if err != nil || len(sigBytes) != 64 {
		t.Fatalf("decode JWT sig failed: len=%d err=%v", len(sigBytes), err)
	}

	ecdsaPub := &ecdsa.PublicKey{
		Curve: elliptic.P256(),
		X:     new(big.Int).SetBytes(pubBytes[1:33]),
		Y:     new(big.Int).SetBytes(pubBytes[33:65]),
	}
	digest := sha256.Sum256([]byte(jwtSegs[0] + "." + jwtSegs[1]))
	r := new(big.Int).SetBytes(sigBytes[0:32])
	s := new(big.Int).SetBytes(sigBytes[32:64])
	if !ecdsa.Verify(ecdsaPub, digest[:], r, s) {
		t.Fatal("ecdsa.Verify failed for VAPID ES256 JWT signature")
	}

	// Verify TTL clamping to 24h max per RFC 8292.
	clampedHdr, err := BuildVAPIDHeader("https://push.example.com/a", "https://example.com", *keys, 72*time.Hour, now)
	if err != nil {
		t.Fatalf("clamped BuildVAPIDHeader error: %v", err)
	}
	clampedToken := strings.TrimPrefix(strings.Split(strings.TrimPrefix(clampedHdr, "vapid "), ", ")[0], "t=")
	clampedClaimsBytes, _ := base64.RawURLEncoding.DecodeString(strings.Split(clampedToken, ".")[1])
	var clampedClaims vapidJWTClaims
	_ = json.Unmarshal(clampedClaimsBytes, &clampedClaims)
	if clampedClaims.Exp != now.Add(24*time.Hour).Unix() {
		t.Fatalf("clamped exp got %d, want %d", clampedClaims.Exp, now.Add(24*time.Hour).Unix())
	}

	// Validation error paths.
	if _, err := BuildVAPIDHeader("not-a-url", "mailto:a@b.com", *keys, time.Hour, now); !errors.Is(err, ErrPushInvalidSubscription) {
		t.Fatalf("invalid endpoint got %v, want ErrPushInvalidSubscription", err)
	}
	if _, err := BuildVAPIDHeader("https://push.example.com/x", "bad-sub", *keys, time.Hour, now); !errors.Is(err, ErrPushInvalidKey) {
		t.Fatalf("invalid subscriber got %v, want ErrPushInvalidKey", err)
	}
	badKeys := *keys
	badKeys.PrivateKey = "invalid"
	if _, err := BuildVAPIDHeader("https://push.example.com/x", "mailto:a@b.com", badKeys, time.Hour, now); !errors.Is(err, ErrPushInvalidKey) {
		t.Fatalf("invalid private key got %v, want ErrPushInvalidKey", err)
	}
}

func TestRFC8291EncryptDecryptAndTamperRejection(t *testing.T) {
	sub, uaPrivB64 := generateTestUserAgent(t, "https://push.example.test/sub/1")

	msg := PushMessage{
		Title: "New Alert",
		Body:  "Build #42 deployed",
		Icon:  "/icon-192.png",
		Badge: "/badge.png",
		Tag:   "deploy-42",
		URL:   "/deploys/42",
		Data:  `{"id":42}`,
	}
	plaintext, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}

	encrypted, err := EncryptPayload(sub, plaintext)
	if err != nil {
		t.Fatalf("EncryptPayload error: %v", err)
	}

	// Verify RFC 8188/8291 header structure: salt(16) || rs(4=4096) || idlen(1=65) || keyid(65).
	if len(encrypted) != headerPrefixSize+len(plaintext)+1+aesGCMTagSize {
		t.Fatalf("encrypted length got %d, want %d", len(encrypted), headerPrefixSize+len(plaintext)+1+aesGCMTagSize)
	}
	if rs := binary.BigEndian.Uint32(encrypted[16:20]); rs != 4096 {
		t.Fatalf("header rs got %d, want 4096", rs)
	}
	if idLen := encrypted[20]; idLen != 65 {
		t.Fatalf("header idlen got %d, want 65", idLen)
	}
	if encrypted[21] != 0x04 {
		t.Fatalf("header ephemeral pubkey prefix got 0x%02x, want 0x04", encrypted[21])
	}

	decrypted, err := DecryptPayloadForTest(uaPrivB64, sub.Auth, encrypted)
	if err != nil {
		t.Fatalf("DecryptPayloadForTest error: %v", err)
	}
	if !bytes.Equal(decrypted, plaintext) {
		t.Fatalf("round-trip mismatch:\ngot:  %q\nwant: %q", decrypted, plaintext)
	}

	// Tampered ciphertext byte must fail AES-GCM authentication.
	tampered := append([]byte(nil), encrypted...)
	tampered[len(tampered)-1] ^= 0x01
	if _, err := DecryptPayloadForTest(uaPrivB64, sub.Auth, tampered); err == nil {
		t.Fatal("expected error when decrypting tampered ciphertext")
	}

	// Tampered salt in header must fail decryption.
	tamperedSalt := append([]byte(nil), encrypted...)
	tamperedSalt[0] ^= 0x80
	if _, err := DecryptPayloadForTest(uaPrivB64, sub.Auth, tamperedSalt); err == nil {
		t.Fatal("expected error when decrypting payload with tampered salt")
	}

	// Wrong auth secret must fail decryption.
	wrongAuth := make([]byte, 16)
	if _, err := DecryptPayloadForTest(uaPrivB64, encodeBase64URL(wrongAuth), encrypted); err == nil {
		t.Fatal("expected error when decrypting with wrong auth secret")
	}

	// Empty payload round-trip.
	emptyEnc, err := EncryptPayload(sub, nil)
	if err != nil {
		t.Fatalf("EncryptPayload(nil) error: %v", err)
	}
	emptyDec, err := DecryptPayloadForTest(uaPrivB64, sub.Auth, emptyEnc)
	if err != nil || len(emptyDec) != 0 {
		t.Fatalf("empty round-trip got (%q, %v), want empty nil", emptyDec, err)
	}

	// Multi-record payload (> 4096 bytes) round-trip.
	large := bytes.Repeat([]byte("GoWebFrameWerks-RFC8291-"), 400) // 9600 bytes
	largeEnc, err := EncryptPayload(sub, large)
	if err != nil {
		t.Fatalf("EncryptPayload(large) error: %v", err)
	}
	largeDec, err := DecryptPayloadForTest(uaPrivB64, sub.Auth, largeEnc)
	if err != nil {
		t.Fatalf("DecryptPayloadForTest(large) error: %v", err)
	}
	if !bytes.Equal(largeDec, large) {
		t.Fatalf("large round-trip mismatch: got len %d, want %d", len(largeDec), len(large))
	}
}

func TestRFC8291DeterministicVectorCompliance(t *testing.T) {
	// Independent step-by-step verification against RFC 8291 §3.3-3.4 & RFC 8188 §2.
	// Uses fixed inputs (matching RFC 8291 Appendix A plaintext) to confirm exact
	// HKDF labels, salt/header placement, and AES-128-GCM tag output.
	uaPrivBytes, err := base64.RawURLEncoding.DecodeString("q1dXpw3UpT5VOmu_cf_v6ih07Aems3njxI-JWgLcM94")
	if err != nil {
		t.Fatal(err)
	}
	asPrivBytes, err := base64.RawURLEncoding.DecodeString("yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw")
	if err != nil {
		t.Fatal(err)
	}
	authSecret, err := base64.RawURLEncoding.DecodeString("BTBZMqHH6r4Tts7J_aSIgg")
	if err != nil {
		t.Fatal(err)
	}
	salt, err := base64.RawURLEncoding.DecodeString("DGv6ra1nlYgDCS1FRnbzlw")
	if err != nil {
		t.Fatal(err)
	}

	uaPriv, err := ecdh.P256().NewPrivateKey(uaPrivBytes)
	if err != nil {
		t.Fatal(err)
	}
	asPriv, err := ecdh.P256().NewPrivateKey(asPrivBytes)
	if err != nil {
		t.Fatal(err)
	}

	plaintext := []byte("When I grow up, I want to be a watermelon")
	got, err := encryptPayloadDeterministic(uaPriv.PublicKey().Bytes(), authSecret, plaintext, asPriv, salt, 4096)
	if err != nil {
		t.Fatalf("encryptPayloadDeterministic error: %v", err)
	}

	// Independently compute expected ciphertext per RFC 8291 Appendix A.
	ecdhSecret, err := asPriv.ECDH(uaPriv.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	hmac256 := func(key, data []byte) []byte {
		m := hmac.New(sha256.New, key)
		m.Write(data)
		return m.Sum(nil)
	}
	prkKey := hmac256(authSecret, ecdhSecret)
	keyInfo := append([]byte("WebPush: info\x00"), uaPriv.PublicKey().Bytes()...)
	keyInfo = append(keyInfo, asPriv.PublicKey().Bytes()...)
	ikm := hmac256(prkKey, append(keyInfo, 0x01))

	prk := hmac256(salt, ikm)
	cek := hmac256(prk, append([]byte("Content-Encoding: aes128gcm\x00"), 0x01))[:16]
	nonce := hmac256(prk, append([]byte("Content-Encoding: nonce\x00"), 0x01))[:12]

	block, err := aes.NewCipher(cek)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	recPlain := append(append([]byte(nil), plaintext...), 0x02)
	recCipher := gcm.Seal(nil, nonce, recPlain, nil)

	var want []byte
	want = append(want, salt...)
	want = binary.BigEndian.AppendUint32(want, 4096)
	want = append(want, 65)
	want = append(want, asPriv.PublicKey().Bytes()...)
	want = append(want, recCipher...)

	if !bytes.Equal(got, want) {
		t.Fatalf("RFC 8291 deterministic vector mismatch:\ngot:  %x\nwant: %x", got, want)
	}

	// Verify exact RFC 8291 Appendix A published base64url ciphertext!
	// RFC 8291 Appendix A specifies this exact 144-byte output for these keys/salt/plaintext.
	const rfc8291AppendixA = "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	wantRFC, err := base64.RawURLEncoding.DecodeString(rfc8291AppendixA)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, wantRFC) {
		t.Fatalf("RFC 8291 Appendix A mismatch:\ngot:  %s\nwant: %s", base64.RawURLEncoding.EncodeToString(got), rfc8291AppendixA)
	}

	// Also confirm DecryptPayloadForTest recovers the exact watermelon plaintext from RFC 8291 Appendix A!
	dec, err := DecryptPayloadForTest(
		base64.RawURLEncoding.EncodeToString(uaPrivBytes),
		base64.RawURLEncoding.EncodeToString(authSecret),
		wantRFC,
	)
	if err != nil {
		t.Fatalf("DecryptPayloadForTest(Appendix A) error: %v", err)
	}
	if string(dec) != "When I grow up, I want to be a watermelon" {
		t.Fatalf("decrypted got %q, want RFC 8291 Appendix A plaintext", string(dec))
	}
}

func TestSendHTTPPushService(t *testing.T) {
	keys, err := GenerateVAPIDKeys()
	if err != nil {
		t.Fatal(err)
	}

	t.Run("201_created_and_decrypt", func(t *testing.T) {
		var gotAuth, gotEncoding, gotTTL, gotUrgency, gotTopic string
		var gotBody []byte

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				t.Errorf("method got %s, want POST", r.Method)
			}
			gotAuth = r.Header.Get("Authorization")
			gotEncoding = r.Header.Get("Content-Encoding")
			gotTTL = r.Header.Get("TTL")
			gotUrgency = r.Header.Get("Urgency")
			gotTopic = r.Header.Get("Topic")
			gotBody, _ = io.ReadAll(r.Body)
			w.Header().Set("Location", "https://push.example.test/m/999")
			w.WriteHeader(http.StatusCreated)
		}))
		defer srv.Close()

		sub, uaPrivB64 := generateTestUserAgent(t, srv.URL+"/send/abc")
		payload := []byte(`{"title":"Hello","body":"World","url":"/inbox"}`)

		res, err := Send(context.Background(), sub, payload, SendOptions{
			Subscriber: "mailto:alerts@example.com",
			VAPID:      *keys,
			TTL:        10 * time.Minute,
			Urgency:    "high",
			Topic:      "inbox",
			HTTPClient: srv.Client(),
		})
		if err != nil {
			t.Fatalf("Send error: %v", err)
		}
		if res.StatusCode != http.StatusCreated || res.Location != "https://push.example.test/m/999" {
			t.Fatalf("unexpected SendResult: %+v", res)
		}
		if !strings.HasPrefix(gotAuth, "vapid t=") || !strings.Contains(gotAuth, ", k="+keys.PublicKey) {
			t.Fatalf("unexpected Authorization header: %q", gotAuth)
		}
		if gotEncoding != "aes128gcm" || gotTTL != "600" || gotUrgency != "high" || gotTopic != "inbox" {
			t.Fatalf("unexpected headers: encoding=%q ttl=%q urgency=%q topic=%q", gotEncoding, gotTTL, gotUrgency, gotTopic)
		}

		dec, err := DecryptPayloadForTest(uaPrivB64, sub.Auth, gotBody)
		if err != nil {
			t.Fatalf("server-received body failed decrypt: %v", err)
		}
		if !bytes.Equal(dec, payload) {
			t.Fatalf("decrypted body got %q, want %q", dec, payload)
		}
	})

	t.Run("410_gone_and_404_expired", func(t *testing.T) {
		for _, code := range []int{http.StatusGone, http.StatusNotFound} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(code)
			}))
			sub, _ := generateTestUserAgent(t, srv.URL+"/send/expired")
			res, err := Send(context.Background(), sub, []byte("hi"), SendOptions{
				Subscriber: "mailto:alerts@example.com",
				VAPID:      *keys,
				HTTPClient: srv.Client(),
			})
			srv.Close()
			if !errors.Is(err, ErrSubscriptionExpired) {
				t.Fatalf("HTTP %d: got err %v, want ErrSubscriptionExpired", code, err)
			}
			if res == nil || res.StatusCode != code {
				t.Fatalf("HTTP %d: got res %+v", code, res)
			}
		}
	})

	t.Run("429_too_many_requests_retry_after", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "45")
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		defer srv.Close()

		sub, _ := generateTestUserAgent(t, srv.URL+"/send/limited")
		res, err := Send(context.Background(), sub, []byte("hi"), SendOptions{
			Subscriber: "mailto:alerts@example.com",
			VAPID:      *keys,
			HTTPClient: srv.Client(),
		})
		if !errors.Is(err, ErrRateLimited) {
			t.Fatalf("got err %v, want ErrRateLimited", err)
		}
		if res == nil || res.StatusCode != http.StatusTooManyRequests || res.RetryAfter != 45*time.Second {
			t.Fatalf("unexpected 429 result: %+v", res)
		}
	})

	t.Run("429_http_date_retry_after", func(t *testing.T) {
		future := time.Now().UTC().Add(30 * time.Second).Truncate(time.Second)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", future.Format(http.TimeFormat))
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		defer srv.Close()

		sub, _ := generateTestUserAgent(t, srv.URL+"/send/limited-date")
		res, err := Send(context.Background(), sub, []byte("hi"), SendOptions{
			Subscriber: "mailto:alerts@example.com",
			VAPID:      *keys,
			HTTPClient: srv.Client(),
		})
		if !errors.Is(err, ErrRateLimited) {
			t.Fatalf("got err %v, want ErrRateLimited", err)
		}
		if res.RetryAfter <= 0 || res.RetryAfter > 35*time.Second {
			t.Fatalf("unexpected HTTP-date RetryAfter: %s", res.RetryAfter)
		}
	})
}

func TestNativeClientHooks(t *testing.T) {
	keys, err := GenerateVAPIDKeys()
	if err != nil {
		t.Fatal(err)
	}

	if Supported() {
		t.Fatal("expected native Supported()=false by default")
	}
	SetNativeSupported(true)
	t.Cleanup(func() { SetNativeSupported(false) })
	if !Supported() {
		t.Fatal("expected Supported()=true after SetNativeSupported(true)")
	}

	// Without controller in ctx -> ErrPushUnsupported.
	if _, err := Subscribe(context.Background(), keys.PublicKey); !errors.Is(err, ErrPushUnsupported) {
		t.Fatalf("got %v, want ErrPushUnsupported", err)
	}

	// Invalid key rejected before checking controller.
	if _, err := Subscribe(context.Background(), "bad-key"); !errors.Is(err, ErrPushInvalidKey) {
		t.Fatalf("got %v, want ErrPushInvalidKey", err)
	}

	ctrl := NewClientController()
	ctx := WithClientController(context.Background(), ctrl)

	// Denied path.
	ctrl.SetDenied(true)
	if _, err := Subscribe(ctx, keys.PublicKey); !errors.Is(err, ErrPushDenied) {
		t.Fatalf("got %v, want ErrPushDenied", err)
	}
	ctrl.SetDenied(false)

	// Subscribe -> GetSubscription -> Unsubscribe lifecycle.
	sub, err := Subscribe(ctx, keys.PublicKey)
	if err != nil || sub == nil || sub.Endpoint == "" || sub.P256DH == "" || sub.Auth == "" {
		t.Fatalf("Subscribe failed: sub=%+v err=%v", sub, err)
	}
	got, err := GetSubscription(ctx)
	if err != nil || got == nil || got.Endpoint != sub.Endpoint {
		t.Fatalf("GetSubscription got (%+v, %v), want %+v", got, err, sub)
	}
	ok, err := Unsubscribe(ctx)
	if err != nil || !ok {
		t.Fatalf("Unsubscribe got (%v, %v), want (true, nil)", ok, err)
	}
	gotAfter, err := GetSubscription(ctx)
	if err != nil || gotAfter != nil {
		t.Fatalf("GetSubscription after Unsubscribe got (%+v, %v), want (nil, nil)", gotAfter, err)
	}
	ok2, err := Unsubscribe(ctx)
	if err != nil || ok2 {
		t.Fatalf("second Unsubscribe got (%v, %v), want (false, nil)", ok2, err)
	}
}
