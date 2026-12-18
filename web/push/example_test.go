//go:build !js || !wasm

package push_test

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/web/push"
)

func ExampleGenerateVAPIDKeys() {
	keys, err := push.GenerateVAPIDKeys()
	if err != nil {
		panic(err)
	}
	pub, err := base64.RawURLEncoding.DecodeString(keys.PublicKey)
	if err != nil {
		panic(err)
	}
	priv, err := base64.RawURLEncoding.DecodeString(keys.PrivateKey)
	if err != nil {
		panic(err)
	}
	fmt.Printf("pubLen=%d uncompressed=%v privLen=%d\n", len(pub), len(pub) > 0 && pub[0] == 0x04, len(priv))
	// Output:
	// pubLen=65 uncompressed=true privLen=32
}

func ExampleEncryptPayload() {
	uaPriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	authSecret := make([]byte, 16)
	if _, err := rand.Read(authSecret); err != nil {
		panic(err)
	}

	sub := push.PushSubscription{
		Endpoint: "https://push.example.test/sub/1",
		P256DH:   base64.RawURLEncoding.EncodeToString(uaPriv.PublicKey().Bytes()),
		Auth:     base64.RawURLEncoding.EncodeToString(authSecret),
	}

	plaintext := []byte(`{"title":"Deploy","body":"v1.2.0 live"}`)
	encrypted, err := push.EncryptPayload(sub, plaintext)
	if err != nil {
		panic(err)
	}

	decrypted, err := push.DecryptPayloadForTest(
		base64.RawURLEncoding.EncodeToString(uaPriv.Bytes()),
		sub.Auth,
		encrypted,
	)
	if err != nil {
		panic(err)
	}

	// RFC 8188/8291 overhead is 86-byte header + 1-byte delimiter + 16-byte AES-GCM tag.
	fmt.Printf("overhead=%d roundtrip=%s\n", len(encrypted)-len(plaintext), string(decrypted))
	// Output:
	// overhead=103 roundtrip={"title":"Deploy","body":"v1.2.0 live"}
}

func ExampleBuildVAPIDHeader() {
	keys, err := push.GenerateVAPIDKeys()
	if err != nil {
		panic(err)
	}

	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	hdr, err := push.BuildVAPIDHeader(
		"https://fcm.googleapis.com/fcm/send/token-123",
		"mailto:ops@example.com",
		*keys,
		2*time.Hour,
		now,
	)
	if err != nil {
		panic(err)
	}

	parts := strings.Split(strings.TrimPrefix(hdr, "vapid "), ", ")
	jwtSegs := strings.Split(strings.TrimPrefix(parts[0], "t="), ".")
	claimsJSON, err := base64.RawURLEncoding.DecodeString(jwtSegs[1])
	if err != nil {
		panic(err)
	}
	var claims struct {
		Aud string `json:"aud"`
		Sub string `json:"sub"`
		Exp int64  `json:"exp"`
	}
	if err := json.Unmarshal(claimsJSON, &claims); err != nil {
		panic(err)
	}

	fmt.Printf("scheme=%v keyMatch=%v aud=%s sub=%s ttlSec=%d\n",
		strings.HasPrefix(hdr, "vapid t="),
		parts[1] == "k="+keys.PublicKey,
		claims.Aud,
		claims.Sub,
		claims.Exp-now.Unix(),
	)
	// Output:
	// scheme=true keyMatch=true aud=https://fcm.googleapis.com sub=mailto:ops@example.com ttlSec=7200
}
