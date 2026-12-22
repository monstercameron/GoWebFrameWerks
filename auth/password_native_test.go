//go:build !js || !wasm

package auth

import (
	"errors"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/auth/internal/argon2"
)

// cliEncoded is the PHC string printed by the phc-winner-argon2 CLI for password
// "password" and salt "saltsalt" with -t 2 -m 16 -p 1 (64 MiB). It is an
// independent encoder, so it checks the parser against real output.
const cliEncoded = "$argon2id$v=19$m=65536,t=2,p=1$c2FsdHNhbHQ$Ng2i2Q/Z1vUpI/KT0UITGhOQm3gGmNrwnmdWQi69EEU"

func TestHashPasswordFormat(t *testing.T) {
	if testing.Short() {
		t.Skip("default-cost Argon2id is slow; skipped in -short mode")
	}
	enc, err := HashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	const prefix = "$argon2id$v=19$m=65536,t=3,p=4$"
	if !strings.HasPrefix(enc, prefix) {
		t.Fatalf("got %q, want prefix %q", enc, prefix)
	}
	if parts := strings.Split(enc, "$"); len(parts) != 6 || len(parts[4]) != 22 || len(parts[5]) != 43 {
		t.Fatalf("got %q: want 16-byte salt (22 chars) and 32-byte hash (43 chars)", enc)
	}
	other, err := HashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if enc == other {
		t.Fatal("two hashes of one password are equal; salt is not random")
	}
}

func TestVerifyPasswordRoundTrip(t *testing.T) {
	if testing.Short() {
		t.Skip("default-cost Argon2id is slow; skipped in -short mode")
	}
	enc, err := HashPassword("hunter2")
	if err != nil {
		t.Fatal(err)
	}
	ok, rehash, err := VerifyPassword(enc, "hunter2")
	if err != nil || !ok || rehash {
		t.Fatalf("right password: ok=%v rehash=%v err=%v; want true false nil", ok, rehash, err)
	}
	ok, rehash, err = VerifyPassword(enc, "hunter3")
	if err != nil || ok || rehash {
		t.Fatalf("wrong password: ok=%v rehash=%v err=%v; want false false nil", ok, rehash, err)
	}
}

// TestVerifyCLIEncoding checks a hash made by the independent argon2 CLI. Its
// parameters are below the current defaults, so rehash must be true.
func TestVerifyCLIEncoding(t *testing.T) {
	if testing.Short() {
		t.Skip("default-cost Argon2id is slow; skipped in -short mode")
	}
	ok, rehash, err := VerifyPassword(cliEncoded, "password")
	if err != nil || !ok || !rehash {
		t.Fatalf("ok=%v rehash=%v err=%v; want true true nil", ok, rehash, err)
	}
	if ok, _, _ := VerifyPassword(cliEncoded, "Password"); ok {
		t.Fatal("wrong password accepted")
	}
}

func TestVerifyPasswordRehash(t *testing.T) {
	if testing.Short() {
		t.Skip("default-cost Argon2id is slow; skipped in -short mode")
	}
	salt := []byte("saltsaltsaltsalt") // the default 16-byte salt length
	tests := []struct {
		name       string
		time, mem  uint32
		lanes      uint32
		wantRehash bool
	}{
		{"defaults", passwordTime, passwordMemoryKiB, passwordLanes, false},
		{"fewer passes", 2, passwordMemoryKiB, passwordLanes, true},
		{"less memory", passwordTime, 32 * 1024, passwordLanes, true},
		{"fewer lanes", passwordTime, passwordMemoryKiB, 2, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			key, err := argon2.IDKey([]byte("pw"), salt, nil, nil, tc.time, tc.mem, tc.lanes, 32)
			if err != nil {
				t.Fatal(err)
			}
			enc := encodePHC(tc.mem, tc.time, tc.lanes, salt, key)
			ok, rehash, err := VerifyPassword(enc, "pw")
			if err != nil || !ok || rehash != tc.wantRehash {
				t.Fatalf("ok=%v rehash=%v err=%v; want true %v nil", ok, rehash, err, tc.wantRehash)
			}
		})
	}
}

func TestVerifyPasswordRejectsMalformed(t *testing.T) {
	valid := cliEncoded
	parts := strings.Split(valid, "$") // ["", "argon2id", "v=19", params, salt, hash]
	with := func(i int, v string) string {
		p := append([]string(nil), parts...)
		p[i] = v
		return strings.Join(p, "$")
	}
	long := strings.Repeat("A", maxEncodedHashLen)
	tests := []struct {
		name string
		enc  string
	}{
		{"empty", ""},
		{"argon2i", with(1, "argon2i")},
		{"argon2d", with(1, "argon2d")},
		{"uppercase", with(1, "ARGON2ID")},
		{"version 16", with(2, "v=16")},
		{"missing version", with(2, "")},
		{"extra field", valid + "$extra"},
		{"no leading dollar", valid[1:]},
		{"two fields only", "$argon2id$v=19"},
		{"params reordered", with(3, "t=2,m=65536,p=1")},
		{"params missing", with(3, "m=65536,t=2")},
		{"leading zero", with(3, "m=065536,t=2,p=1")},
		{"plus sign", with(3, "m=+65536,t=2,p=1")},
		{"non-digit", with(3, "m=6553x,t=2,p=1")},
		{"overflow", with(3, "m=99999999999,t=2,p=1")},
		{"zero time", with(3, "m=65536,t=0,p=1")},
		{"time above limit", with(3, "m=65536,t=11,p=1")},
		{"zero lanes", with(3, "m=65536,t=2,p=0")},
		{"lanes above limit", with(3, "m=65536,t=2,p=17")},
		{"memory below 8 per lane", with(3, "m=7,t=2,p=1")},
		{"memory above limit", with(3, "m=262145,t=2,p=1")},
		{"salt too short", with(4, "c2FsdA")},
		{"salt with padding", with(4, "c2FsdHNhbHQ=")},
		{"salt bad base64", with(4, "c2Fs!HNhbHQ")},
		{"salt with newline", with(4, "c2FsdHNh\nbHQ")},
		{"hash with carriage return", with(5, "Ng2i2Q/Z1vUpI/KT0UITGhOQm3gGmNrw\rnmdWQi69EEU")},
		{"hash too short", with(5, "Ng2i2Q")},
		{"hash too long", with(5, long)},
		{"trailing dollar", valid + "$"},
		{"whitespace", valid + " "},
		{"string too long", valid + strings.Repeat("x", maxEncodedHashLen)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ok, rehash, err := VerifyPassword(tc.enc, "password")
			if ok || rehash || !errors.Is(err, ErrMalformedHash) {
				t.Fatalf("ok=%v rehash=%v err=%v; want false false ErrMalformedHash", ok, rehash, err)
			}
		})
	}
}

// TestDefaultsAboveOWASPMinimum pins the defaults against OWASP's current
// Argon2id minimum (19 MiB, 2 passes, 1 lane).
func TestDefaultsAboveOWASPMinimum(t *testing.T) {
	if passwordMemoryKiB < 19*1024 || passwordTime < 2 || passwordLanes < 1 {
		t.Fatalf("defaults m=%d t=%d p=%d are below OWASP minimum m=19456 t=2 p=1",
			passwordMemoryKiB, passwordTime, passwordLanes)
	}
}

// encodePHC builds a PHC string the same way HashPassword does. Tests use it to
// make hashes with other parameters.
func encodePHC(mem, time, lanes uint32, salt, key []byte) string {
	return "$argon2id$v=19$m=" + itoa(mem) + ",t=" + itoa(time) + ",p=" + itoa(lanes) + "$" +
		b64(salt) + "$" + b64(key)
}

func BenchmarkHashPassword(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if _, err := HashPassword("benchmark password"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkVerifyPassword(b *testing.B) {
	enc, err := HashPassword("benchmark password")
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if ok, _, err := VerifyPassword(enc, "benchmark password"); err != nil || !ok {
			b.Fatalf("ok=%v err=%v", ok, err)
		}
	}
}
