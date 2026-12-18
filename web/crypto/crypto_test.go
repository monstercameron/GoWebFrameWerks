package crypto_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"regexp"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/web/crypto"
)

func TestRandomBytes(t *testing.T) {
	tests := []struct {
		name    string
		n       int
		wantErr error
	}{
		{name: "zero", n: 0},
		{name: "small", n: 16},
		{name: "large", n: 1024},
		{name: "negative", n: -1, wantErr: crypto.ErrNegativeLength},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := crypto.RandomBytes(tc.n)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("RandomBytes(%d) err: got %v, want %v", tc.n, err, tc.wantErr)
			}
			if tc.wantErr != nil {
				return
			}
			if len(got) != tc.n {
				t.Fatalf("RandomBytes(%d) len: got %d, want %d", tc.n, len(got), tc.n)
			}
		})
	}

	a, err := crypto.RandomBytes(32)
	if err != nil {
		t.Fatalf("RandomBytes(32): got %v, want nil", err)
	}
	b, err := crypto.RandomBytes(32)
	if err != nil {
		t.Fatalf("RandomBytes(32): got %v, want nil", err)
	}
	if bytes.Equal(a, b) {
		t.Fatalf("RandomBytes(32) produced identical outputs: %x", a)
	}
}

func TestRandomUUID(t *testing.T) {
	uuidRe := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	seen := make(map[string]struct{}, 16)
	for i := 0; i < 16; i++ {
		id, err := crypto.RandomUUID()
		if err != nil {
			t.Fatalf("RandomUUID: got %v, want nil", err)
		}
		if !uuidRe.MatchString(id) {
			t.Fatalf("RandomUUID invalid v4 format: got %q", id)
		}
		if _, dup := seen[id]; dup {
			t.Fatalf("RandomUUID duplicate: %q", id)
		}
		seen[id] = struct{}{}
	}
}

func TestHashesAndHMAC(t *testing.T) {
	ctx := context.Background()

	t.Run("sha256", func(t *testing.T) {
		// NIST/RFC test vector for "abc"
		got, err := crypto.SHA256(ctx, []byte("abc"))
		if err != nil {
			t.Fatalf("SHA256: got %v, want nil", err)
		}
		want := "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
		if hex.EncodeToString(got[:]) != want {
			t.Fatalf("SHA256(\"abc\"): got %x, want %s", got, want)
		}
	})

	t.Run("sha384", func(t *testing.T) {
		got, err := crypto.SHA384(ctx, []byte("abc"))
		if err != nil {
			t.Fatalf("SHA384: got %v, want nil", err)
		}
		want := "cb00753f45a35e8bb5a03d699ac65007272c32ab0eded1631a8b605a43ff5bed8086072ba1e7cc2358baeca134c825a7"
		if hex.EncodeToString(got[:]) != want {
			t.Fatalf("SHA384(\"abc\"): got %x, want %s", got, want)
		}
	})

	t.Run("sha512", func(t *testing.T) {
		got, err := crypto.SHA512(ctx, []byte("abc"))
		if err != nil {
			t.Fatalf("SHA512: got %v, want nil", err)
		}
		want := "ddaf35a193617abacc417349ae20413112e6fa4e89a97ea20a9eeee64b55d39a2192992a274fc1a836ba3c23a3feebbd454d4423643ce80e2a9ac94fa54ca49f"
		if hex.EncodeToString(got[:]) != want {
			t.Fatalf("SHA512(\"abc\"): got %x, want %s", got, want)
		}
	})

	t.Run("hmac_sha256", func(t *testing.T) {
		// RFC 4231 Test Case 2: key="Jefe", data="what do ya want for nothing?"
		got, err := crypto.HMACSHA256(ctx, []byte("Jefe"), []byte("what do ya want for nothing?"))
		if err != nil {
			t.Fatalf("HMACSHA256: got %v, want nil", err)
		}
		want := "5bdcc146bf60754e6a042426089575c75a003f089d2739839dec58b964ec3843"
		if hex.EncodeToString(got) != want {
			t.Fatalf("HMACSHA256: got %x, want %s", got, want)
		}
	})

	t.Run("cancelled_context", func(t *testing.T) {
		cctx, cancel := context.WithCancel(ctx)
		cancel()

		if _, err := crypto.SHA256(cctx, []byte("a")); !errors.Is(err, context.Canceled) {
			t.Errorf("SHA256 cancelled: got %v, want %v", err, context.Canceled)
		}
		if _, err := crypto.SHA384(cctx, []byte("a")); !errors.Is(err, context.Canceled) {
			t.Errorf("SHA384 cancelled: got %v, want %v", err, context.Canceled)
		}
		if _, err := crypto.SHA512(cctx, []byte("a")); !errors.Is(err, context.Canceled) {
			t.Errorf("SHA512 cancelled: got %v, want %v", err, context.Canceled)
		}
		if _, err := crypto.HMACSHA256(cctx, []byte("k"), []byte("a")); !errors.Is(err, context.Canceled) {
			t.Errorf("HMACSHA256 cancelled: got %v, want %v", err, context.Canceled)
		}
	})
}

func TestConstantTimeEqual(t *testing.T) {
	tests := []struct {
		name string
		a, b []byte
		want bool
	}{
		{name: "equal", a: []byte("secret"), b: []byte("secret"), want: true},
		{name: "empty", a: []byte{}, b: []byte{}, want: true},
		{name: "different_bytes", a: []byte("secret"), b: []byte("secrex"), want: false},
		{name: "different_length", a: []byte("secret"), b: []byte("secrets"), want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := crypto.ConstantTimeEqual(tc.a, tc.b); got != tc.want {
				t.Fatalf("ConstantTimeEqual(%q, %q): got %v, want %v", tc.a, tc.b, got, tc.want)
			}
		})
	}
}
