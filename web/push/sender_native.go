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
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	defaultVAPIDTTL   = 12 * time.Hour
	maxVAPIDTTL       = 24 * time.Hour
	defaultPushTTL    = 24 * time.Hour
	defaultRecordSize = 4096
	aesGCMTagSize     = 16
	aes128KeySize     = 16
	aesGCMNonceSize   = 12
	p256PubKeySize    = 65
	p256PrivKeySize   = 32
	authSecretSize    = 16
	saltSize          = 16
	headerPrefixSize  = saltSize + 4 + 1 + p256PubKeySize // 86 bytes
)

// VAPIDKeys holds a raw P-256 VAPID keypair encoded as unpadded base64url.
// PublicKey is the 65-byte uncompressed point (0x04 || X || Y) and PrivateKey
// is the 32-byte big-endian private scalar.
type VAPIDKeys struct {
	PublicKey  string `json:"publicKey"`
	PrivateKey string `json:"privateKey"`
}

// GenerateVAPIDKeys generates a fresh P-256 VAPID keypair encoded as base64url.
func GenerateVAPIDKeys() (*VAPIDKeys, error) {
	priv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("push: generate VAPID key: %w", err)
	}
	return &VAPIDKeys{
		PublicKey:  encodeBase64URL(priv.PublicKey().Bytes()),
		PrivateKey: encodeBase64URL(priv.Bytes()),
	}, nil
}

type vapidJWTClaims struct {
	Aud string `json:"aud"`
	Exp int64  `json:"exp"`
	Sub string `json:"sub"`
}

// BuildVAPIDHeader builds an RFC 8292 Authorization header value of the form
// "vapid t=<ES256 JWT>, k=<base64url public key>".
func BuildVAPIDHeader(endpoint, subscriber string, keys VAPIDKeys, ttl time.Duration, now time.Time) (string, error) {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", ErrPushInvalidSubscription
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return "", ErrPushInvalidSubscription
	}
	aud := u.Scheme + "://" + u.Host

	sub := strings.TrimSpace(subscriber)
	if sub == "" || (!strings.HasPrefix(sub, "mailto:") && !strings.HasPrefix(sub, "https:") && !strings.HasPrefix(sub, "http:")) {
		return "", fmt.Errorf("%w: subscriber must be a mailto: or https: URI", ErrPushInvalidKey)
	}

	privBytes, err := decodeBase64URL(keys.PrivateKey)
	if err != nil || len(privBytes) != p256PrivKeySize {
		return "", ErrPushInvalidKey
	}
	ecdhPriv, err := ecdh.P256().NewPrivateKey(privBytes)
	if err != nil {
		return "", ErrPushInvalidKey
	}
	derivedPubBytes := ecdhPriv.PublicKey().Bytes()

	if strings.TrimSpace(keys.PublicKey) != "" {
		pubBytes, err := decodeVAPIDPublicKey(keys.PublicKey)
		if err != nil || !bytes.Equal(pubBytes, derivedPubBytes) {
			return "", ErrPushInvalidKey
		}
	}

	if ttl <= 0 {
		ttl = defaultVAPIDTTL
	}
	if ttl > maxVAPIDTTL {
		ttl = maxVAPIDTTL
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}

	ecdsaPriv := &ecdsa.PrivateKey{
		PublicKey: ecdsa.PublicKey{
			Curve: elliptic.P256(),
			X:     new(big.Int).SetBytes(derivedPubBytes[1:33]),
			Y:     new(big.Int).SetBytes(derivedPubBytes[33:65]),
		},
		D: new(big.Int).SetBytes(privBytes),
	}

	headerB64 := encodeBase64URL([]byte(`{"typ":"JWT","alg":"ES256"}`))
	claimsJSON, err := json.Marshal(vapidJWTClaims{
		Aud: aud,
		Exp: now.Add(ttl).Unix(),
		Sub: sub,
	})
	if err != nil {
		return "", err
	}
	claimsB64 := encodeBase64URL(claimsJSON)
	signingInput := headerB64 + "." + claimsB64

	digest := sha256.Sum256([]byte(signingInput))
	r, s, err := ecdsa.Sign(rand.Reader, ecdsaPriv, digest[:])
	if err != nil {
		return "", fmt.Errorf("push: sign VAPID JWT: %w", err)
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[0:32])
	s.FillBytes(sig[32:64])

	token := signingInput + "." + encodeBase64URL(sig)
	return "vapid t=" + token + ", k=" + encodeBase64URL(derivedPubBytes), nil
}

// EncryptPayload encrypts plaintext for sub using RFC 8291 (aes128gcm) Web Push
// content encryption with an ephemeral P-256 keypair and 16-byte random salt.
func EncryptPayload(sub PushSubscription, plaintext []byte) ([]byte, error) {
	uaPubBytes, authSecret, err := decodeSubscriptionKeys(sub)
	if err != nil {
		return nil, err
	}
	asPriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("push: generate ephemeral key: %w", err)
	}
	salt := make([]byte, saltSize)
	if _, err := rand.Read(salt); err != nil {
		return nil, fmt.Errorf("push: generate salt: %w", err)
	}
	return encryptPayloadDeterministic(uaPubBytes, authSecret, plaintext, asPriv, salt, defaultRecordSize)
}

func decodeSubscriptionKeys(sub PushSubscription) ([]byte, []byte, error) {
	uaPubBytes, err := decodeBase64URL(sub.P256DH)
	if err != nil || len(uaPubBytes) != p256PubKeySize || uaPubBytes[0] != 0x04 {
		return nil, nil, ErrPushInvalidSubscription
	}
	if _, err := ecdh.P256().NewPublicKey(uaPubBytes); err != nil {
		return nil, nil, ErrPushInvalidSubscription
	}
	authSecret, err := decodeBase64URL(sub.Auth)
	if err != nil || len(authSecret) != authSecretSize {
		return nil, nil, ErrPushInvalidSubscription
	}
	return uaPubBytes, authSecret, nil
}

func encryptPayloadDeterministic(uaPubBytes, authSecret, plaintext []byte, asPriv *ecdh.PrivateKey, salt []byte, recordSize uint32) ([]byte, error) {
	if len(uaPubBytes) != p256PubKeySize || uaPubBytes[0] != 0x04 {
		return nil, ErrPushInvalidSubscription
	}
	if len(authSecret) != authSecretSize {
		return nil, ErrPushInvalidSubscription
	}
	if asPriv == nil || len(salt) != saltSize {
		return nil, ErrPushInvalidKey
	}
	if recordSize < aesGCMTagSize+2 || uint64(recordSize) > uint64(math.MaxInt) {
		return nil, errors.New("push: record size out of range")
	}

	uaPub, err := ecdh.P256().NewPublicKey(uaPubBytes)
	if err != nil {
		return nil, ErrPushInvalidSubscription
	}
	asPubBytes := asPriv.PublicKey().Bytes()

	ecdhSecret, err := asPriv.ECDH(uaPub)
	if err != nil {
		return nil, fmt.Errorf("push: ECDH failed: %w", err)
	}

	cek, baseNonce := deriveRFC8291Keys(ecdhSecret, authSecret, uaPubBytes, asPubBytes, salt)

	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	// RFC 8188 §2.1 header: salt(16) || rs(4) || idlen(1=65) || keyid(65)
	maxChunk := int(recordSize) - aesGCMTagSize - 1
	numRecords := 1
	if len(plaintext) > maxChunk {
		numRecords = (len(plaintext) + maxChunk - 1) / maxChunk
	}
	out := make([]byte, 0, headerPrefixSize+len(plaintext)+numRecords*(1+aesGCMTagSize))
	out = append(out, salt...)
	var rsBuf [4]byte
	binary.BigEndian.PutUint32(rsBuf[:], recordSize)
	out = append(out, rsBuf[:]...)
	out = append(out, byte(len(asPubBytes)))
	out = append(out, asPubBytes...)

	var seq uint64
	offset := 0
	for {
		end := len(plaintext)
		final := true
		if maxChunk < len(plaintext)-offset {
			end = offset + maxChunk
			final = false
		}
		chunk := plaintext[offset:end]
		recordPlain := make([]byte, len(chunk)+1)
		copy(recordPlain, chunk)
		if final {
			recordPlain[len(chunk)] = 0x02
		} else {
			recordPlain[len(chunk)] = 0x01
		}

		nonce := xorNonce(baseNonce, seq)
		out = aead.Seal(out, nonce, recordPlain, nil)

		if final {
			break
		}
		offset = end
		seq++
	}
	return out, nil
}

// DecryptPayloadForTest decrypts an RFC 8291 (aes128gcm) Web Push payload given
// the user agent's base64url P-256 private key and 16-byte auth secret.
func DecryptPayloadForTest(uaPrivKeyBase64URL, authSecretBase64URL string, encrypted []byte) ([]byte, error) {
	if len(encrypted) < headerPrefixSize+aesGCMTagSize+1 {
		return nil, errors.New("push: encrypted payload too short")
	}
	uaPrivBytes, err := decodeBase64URL(uaPrivKeyBase64URL)
	if err != nil || len(uaPrivBytes) != p256PrivKeySize {
		return nil, ErrPushInvalidKey
	}
	uaPriv, err := ecdh.P256().NewPrivateKey(uaPrivBytes)
	if err != nil {
		return nil, ErrPushInvalidKey
	}
	authSecret, err := decodeBase64URL(authSecretBase64URL)
	if err != nil || len(authSecret) != authSecretSize {
		return nil, ErrPushInvalidKey
	}

	salt := encrypted[0:saltSize]
	rs := binary.BigEndian.Uint32(encrypted[saltSize : saltSize+4])
	idLen := int(encrypted[saltSize+4])
	if idLen != p256PubKeySize {
		return nil, fmt.Errorf("push: unexpected keyid length %d", idLen)
	}
	if len(encrypted) < saltSize+5+idLen+aesGCMTagSize+1 {
		return nil, errors.New("push: truncated aes128gcm header")
	}
	asPubBytes := encrypted[saltSize+5 : saltSize+5+idLen]
	asPub, err := ecdh.P256().NewPublicKey(asPubBytes)
	if err != nil {
		return nil, fmt.Errorf("push: invalid ephemeral key: %w", err)
	}

	ecdhSecret, err := uaPriv.ECDH(asPub)
	if err != nil {
		return nil, fmt.Errorf("push: ECDH failed: %w", err)
	}

	cek, baseNonce := deriveRFC8291Keys(ecdhSecret, authSecret, uaPriv.PublicKey().Bytes(), asPubBytes, salt)

	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	ciphertext := encrypted[saltSize+5+idLen:]
	if rs < aesGCMTagSize+2 || uint64(rs) > uint64(math.MaxInt) {
		return nil, errors.New("push: invalid record size")
	}
	recordLen := int(rs)

	var plaintext []byte
	var seq uint64
	for offset := 0; offset < len(ciphertext); {
		end := len(ciphertext)
		isLast := true
		// Compare against remaining bytes before adding to offset to prevent int overflow.
		if recordLen < len(ciphertext)-offset {
			end = offset + recordLen
			isLast = false
		}
		record := ciphertext[offset:end]
		nonce := xorNonce(baseNonce, seq)
		decrypted, err := aead.Open(nil, nonce, record, nil)
		if err != nil {
			return nil, fmt.Errorf("push: decrypt record %d: %w", seq, err)
		}

		// Strip trailing 0x00 padding bytes and inspect the RFC 8188 delimiter.
		delimIdx := len(decrypted) - 1
		for delimIdx >= 0 && decrypted[delimIdx] == 0x00 {
			delimIdx--
		}
		if delimIdx < 0 {
			return nil, errors.New("push: missing RFC 8188 record delimiter")
		}
		delim := decrypted[delimIdx]
		if isLast {
			if delim != 0x02 {
				return nil, fmt.Errorf("push: final record delimiter got 0x%02x, want 0x02", delim)
			}
		} else {
			if delim != 0x01 {
				return nil, fmt.Errorf("push: intermediate record delimiter got 0x%02x, want 0x01", delim)
			}
		}

		plaintext = append(plaintext, decrypted[:delimIdx]...)
		offset = end
		seq++
	}
	return plaintext, nil
}

func deriveRFC8291Keys(ecdhSecret, authSecret, uaPubBytes, asPubBytes, salt []byte) (cek, nonce []byte) {
	// RFC 8291 §3.3:
	//   PRK_key = HMAC-SHA-256(auth_secret, ecdh_secret)
	//   key_info = "WebPush: info" || 0x00 || ua_public || as_public
	//   IKM = HKDF-Expand(PRK_key, key_info, 32)
	prkKey := hkdfExtract(authSecret, ecdhSecret)
	keyInfo := make([]byte, 0, 14+len(uaPubBytes)+len(asPubBytes))
	keyInfo = append(keyInfo, "WebPush: info\x00"...)
	keyInfo = append(keyInfo, uaPubBytes...)
	keyInfo = append(keyInfo, asPubBytes...)
	ikm := hkdfExpand(prkKey, keyInfo, 32)

	// RFC 8291 §3.4 & RFC 8188 §2.2-2.3:
	//   PRK = HMAC-SHA-256(salt, IKM)
	//   CEK = HKDF-Expand(PRK, "Content-Encoding: aes128gcm\x00", 16)
	//   NONCE = HKDF-Expand(PRK, "Content-Encoding: nonce\x00", 12)
	prk := hkdfExtract(salt, ikm)
	cek = hkdfExpand(prk, []byte("Content-Encoding: aes128gcm\x00"), aes128KeySize)
	nonce = hkdfExpand(prk, []byte("Content-Encoding: nonce\x00"), aesGCMNonceSize)
	return cek, nonce
}

func hkdfExtract(salt, ikm []byte) []byte {
	mac := hmac.New(sha256.New, salt)
	mac.Write(ikm)
	return mac.Sum(nil)
}

func hkdfExpand(prk, info []byte, length int) []byte {
	out := make([]byte, 0, length)
	var prev []byte
	for counter := byte(1); len(out) < length; counter++ {
		mac := hmac.New(sha256.New, prk)
		mac.Write(prev)
		mac.Write(info)
		mac.Write([]byte{counter})
		prev = mac.Sum(nil)
		need := length - len(out)
		if need > len(prev) {
			need = len(prev)
		}
		out = append(out, prev[:need]...)
	}
	return out
}

func xorNonce(baseNonce []byte, seq uint64) []byte {
	nonce := make([]byte, aesGCMNonceSize)
	copy(nonce, baseNonce)
	var seqBuf [8]byte
	binary.BigEndian.PutUint64(seqBuf[:], seq)
	for i := 0; i < 8; i++ {
		nonce[aesGCMNonceSize-8+i] ^= seqBuf[i]
	}
	return nonce
}

// SendOptions configures an RFC 8030 / 8291 / 8292 Web Push delivery request.
type SendOptions struct {
	Subscriber string
	VAPID      VAPIDKeys
	TTL        time.Duration
	Urgency    string // optional: "very-low", "low", "normal", "high"
	Topic      string
	HTTPClient *http.Client
}

// SendResult describes the HTTP response from the push service.
type SendResult struct {
	StatusCode int
	Location   string
	RetryAfter time.Duration
}

// Send encrypts payload (when non-empty) using RFC 8291 aes128gcm, signs an
// RFC 8292 VAPID Authorization header, and delivers the push message to
// sub.Endpoint.
func Send(ctx context.Context, sub PushSubscription, payload []byte, opts SendOptions) (*SendResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	authHeader, err := BuildVAPIDHeader(sub.Endpoint, opts.Subscriber, opts.VAPID, opts.TTL, time.Now().UTC())
	if err != nil {
		return nil, err
	}

	var bodyReader io.Reader
	var encrypted []byte
	if len(payload) > 0 {
		encrypted, err = EncryptPayload(sub, payload)
		if err != nil {
			return nil, err
		}
		bodyReader = bytes.NewReader(encrypted)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("push: build request: %w", err)
	}
	req.Header.Set("Authorization", authHeader)

	ttl := opts.TTL
	if ttl <= 0 {
		ttl = defaultPushTTL
	}
	req.Header.Set("TTL", strconv.FormatInt(int64(ttl/time.Second), 10))

	if len(encrypted) > 0 {
		req.Header.Set("Content-Encoding", "aes128gcm")
		req.Header.Set("Content-Type", "application/octet-stream")
		req.ContentLength = int64(len(encrypted))
	}

	if opts.Urgency != "" {
		switch opts.Urgency {
		case "very-low", "low", "normal", "high":
			req.Header.Set("Urgency", opts.Urgency)
		default:
			return nil, fmt.Errorf("push: invalid urgency %q", opts.Urgency)
		}
	}
	if opts.Topic != "" {
		req.Header.Set("Topic", opts.Topic)
	}

	client := opts.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("push: send request: %w", err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()

	res := &SendResult{
		StatusCode: resp.StatusCode,
		Location:   resp.Header.Get("Location"),
	}

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return res, nil
	}
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		return res, ErrSubscriptionExpired
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		res.RetryAfter = parseRetryAfter(resp.Header.Get("Retry-After"), time.Now().UTC())
		return res, fmt.Errorf("%w: HTTP 429 (retry-after=%s)", ErrRateLimited, res.RetryAfter)
	}
	return res, fmt.Errorf("push: push service returned HTTP %d", resp.StatusCode)
}

const maxRetryAfterSeconds = math.MaxInt64 / int64(time.Second)

func parseRetryAfter(raw string, now time.Time) time.Duration {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if secs, err := strconv.ParseInt(raw, 10, 64); err == nil || errors.Is(err, strconv.ErrRange) {
		if secs <= 0 {
			return 0
		}
		// Bound Retry-After seconds before multiplying by time.Second so attacker-controlled
		// headers cannot overflow int64 and wrap negative.
		if secs > maxRetryAfterSeconds {
			return time.Duration(math.MaxInt64)
		}
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(raw); err == nil {
		if d := t.Sub(now); d > 0 {
			return d
		}
	}
	return 0
}
