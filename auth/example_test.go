//go:build !js || !wasm

package auth_test

import (
	"errors"
	"fmt"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/auth"
)

func ExampleNewCookieCodec() {
	type user struct {
		Name string `json:"name"`
	}

	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	codec, err := auth.NewCookieCodec[user](auth.CookieConfig{
		Secret: []byte("0123456789abcdef0123456789abcdef"),
		TTL:    time.Hour,
		Now:    func() time.Time { return now },
	})
	if err != nil {
		panic(err)
	}

	token, err := codec.Encode(auth.Session[user]{
		ID:   "sess-42",
		User: user{Name: "Ada"},
	})
	if err != nil {
		panic(err)
	}

	decoded, err := codec.Decode(token)
	if err != nil {
		panic(err)
	}

	tampered := "A" + token[1:]
	if token[0] == 'A' {
		tampered = "B" + token[1:]
	}
	_, tamperErr := codec.Decode(tampered)
	fmt.Printf("id=%s user=%s tampered=%v\n",
		decoded.ID, decoded.User.Name, errors.Is(tamperErr, auth.ErrInvalidSignature))
	// Output:
	// id=sess-42 user=Ada tampered=true
}

func ExampleNewAccountLockout() {
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	lockout := auth.NewAccountLockout(auth.LockoutConfig{
		MaxAttempts: 3,
		Window:      15 * time.Minute,
		BaseLockout: time.Minute,
		Now:         func() time.Time { return now },
	})

	lockout.RecordFailure("ada@example.com")
	lockout.RecordFailure("ada@example.com")
	locked, retryAfter := lockout.RecordFailure("ada@example.com")
	fmt.Println("after 3 failures:", locked, retryAfter)

	lockout.RecordSuccess("ada@example.com")
	lockedAfterReset, _ := lockout.Check("ada@example.com")
	fmt.Println("after success:", lockedAfterReset)
	// Output:
	// after 3 failures: true 1m0s
	// after success: false
}

func ExampleSafeReturnURL() {
	fmt.Println(auth.SafeReturnURL("/settings?tab=security", "/"))
	fmt.Println(auth.SafeReturnURL("https://evil.example/phish", "/dashboard"))
	fmt.Println(auth.SafeReturnURL("//evil.example/redirect", "/dashboard"))
	// Output:
	// /settings?tab=security
	// /dashboard
	// /dashboard
}
