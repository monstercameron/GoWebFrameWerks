// Package push provides client-side Web Push subscription management
// (PushManager) and zero-dependency server-side RFC 8291 (aes128gcm) payload
// encryption and RFC 8292 (VAPID) authenticated Web Push delivery.
package push

import (
	"encoding/base64"
	"errors"
	"strings"
)

var (
	// ErrPushUnsupported indicates that the browser or runtime does not support
	// the Web Push API (PushManager / ServiceWorker).
	ErrPushUnsupported = errors.New("push: Web Push API unsupported")
	// ErrPushDenied indicates that notification or push permission was denied.
	ErrPushDenied = errors.New("push: push notification permission denied")
	// ErrPushInvalidKey indicates an invalid VAPID or P-256 key encoding.
	ErrPushInvalidKey = errors.New("push: invalid VAPID or P-256 key")
	// ErrPushInvalidSubscription indicates a missing or malformed push subscription.
	ErrPushInvalidSubscription = errors.New("push: invalid push subscription")
	// ErrSubscriptionExpired indicates the push service reported 404/410 Gone
	// and the subscription should be removed.
	ErrSubscriptionExpired = errors.New("push: subscription expired or gone")
	// ErrRateLimited indicates the push service responded with HTTP 429 Too Many Requests.
	ErrRateLimited = errors.New("push: push service rate limited")
)

// PushSubscription represents a Web Push subscription returned by
// PushManager.subscribe() / getSubscription().
type PushSubscription struct {
	Endpoint       string `json:"endpoint"`
	P256DH         string `json:"p256dh"`
	Auth           string `json:"auth"`
	ExpirationTime int64  `json:"expirationTime,omitempty"`
}

// PushMessage represents a standard notification JSON payload handled by
// GoWebFrameWerks's generated service worker push/notificationclick listeners.
type PushMessage struct {
	Title string `json:"title,omitempty"`
	Body  string `json:"body,omitempty"`
	Icon  string `json:"icon,omitempty"`
	Badge string `json:"badge,omitempty"`
	Tag   string `json:"tag,omitempty"`
	URL   string `json:"url,omitempty"`
	Data  string `json:"data,omitempty"`
}

func decodeBase64URL(s string) ([]byte, error) {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return nil, ErrPushInvalidKey
	}
	trimmed = strings.TrimRight(trimmed, "=")
	b, err := base64.RawURLEncoding.DecodeString(trimmed)
	if err != nil {
		return nil, ErrPushInvalidKey
	}
	return b, nil
}

func encodeBase64URL(b []byte) string {
	return base64.RawURLEncoding.EncodeToString(b)
}

// decodeVAPIDPublicKey decodes a base64url-encoded 65-byte uncompressed P-256
// public key (0x04 || X || Y).
func decodeVAPIDPublicKey(vapidPublicKeyBase64URL string) ([]byte, error) {
	b, err := decodeBase64URL(vapidPublicKeyBase64URL)
	if err != nil {
		return nil, ErrPushInvalidKey
	}
	if len(b) != 65 || b[0] != 0x04 {
		return nil, ErrPushInvalidKey
	}
	return b, nil
}
