package argon2

import (
	"bytes"
	"encoding/hex"
	"errors"
	"testing"
)

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("bad hex %q: %v", s, err)
	}
	return b
}

// TestRFC9106ArgonIDVector is the Argon2id sample from RFC 9106 section 5.3:
// 32 KiB, 3 passes, 4 lanes, 32-byte tag, with secret and associated data.
// The OpenSSL 4.1 KDF ARGON2ID gives the same tag with the same inputs.
func TestRFC9106ArgonIDVector(t *testing.T) {
	password := bytes.Repeat([]byte{0x01}, 32)
	salt := bytes.Repeat([]byte{0x02}, 16)
	secret := bytes.Repeat([]byte{0x03}, 8)
	ad := bytes.Repeat([]byte{0x04}, 12)
	want := mustHex(t, "0d640df58d78766c08c037a34a8b53c9d01ef0452d75b65eb52520e96b01e659")

	got, err := IDKey(password, salt, secret, ad, 3, 32, 4, 32)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("got %x, want %x (source: RFC 9106 section 5.3)", got, want)
	}
}

// TestCrossCheckedVectors covers several lane, pass and memory settings with
// password "password" and salt "saltsalt". Each tag was produced by OpenSSL
// 4.1 (ARGON2ID KDF) and checked against the phc-winner-argon2 CLI where the
// CLI can express the parameters. The m=1000,p=3 and m=33,p=1 cases are
// OpenSSL-only: the CLI takes memory as a power of two. Both cases exercise
// the rounding of memory down to a multiple of 4*lanes.
func TestCrossCheckedVectors(t *testing.T) {
	tests := []struct {
		name            string
		t, m, p, keyLen uint32
		want            string
		src             string
	}{
		{"t1-m8-p1", 1, 8, 1, 32, "78f1d7ead7a95d6bac7fa6fa307f5327e4951ad79ddd1fc5b42931abf5f9515a", "OpenSSL, argon2 CLI"},
		{"t2-m16-p1", 2, 16, 1, 32, "4ec2074dcbdaa7e5d444e4b4a14ab25d9917c4c8104397727343e613adcfebf5", "OpenSSL, argon2 CLI"},
		{"t3-m64-p2", 3, 64, 2, 32, "262cdb1ece889f935090d2ebcad60b7d1ff59244a7cc31f8df763b4d0bc50615", "OpenSSL, argon2 CLI"},
		{"t1-m32-p4", 1, 32, 4, 32, "3ab46f9cb6360e680cfc63ce00474a655f2e4fab29649a1ed3078f8ce94260e1", "OpenSSL, argon2 CLI"},
		{"t4-m256-p8-T64", 4, 256, 8, 64, "30d60fd6932252903626939d5f3003bdb56e8f161349e2308c9165078f783b7131cccd8778deeea6dbe6e7d152a472847b8780b56e4a147b9153414e67011632", "OpenSSL, argon2 CLI"},
		{"t2-m64MiB-p1", 2, 65536, 1, 32, "360da2d90fd9d6f52923f293d142131a13909b780698daf09e6756422ebd1045", "OpenSSL, argon2 CLI"},
		{"t3-m64MiB-p2", 3, 65536, 2, 32, "95732243ad14d5dd874cecfa6386d4b9ff5d56d5e974bb17cceec16df0fbbba7", "argon2 CLI"},
		{"t2-m1000-p3", 2, 1000, 3, 32, "936dbc79391b1fa36f6388cebe6568fdc74ea5864d5b95b97ee764a0eda19b4e", "OpenSSL only"},
		{"t3-m33-p1-T17", 3, 33, 1, 17, "8c939905ed277682208c355940dbc07a19", "OpenSSL only"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if testing.Short() && tc.m >= 65536 {
				t.Skip("64 MiB case skipped in -short mode")
			}
			got, err := IDKey([]byte("password"), []byte("saltsalt"), nil, nil, tc.t, tc.m, tc.p, tc.keyLen)
			if err != nil {
				t.Fatal(err)
			}
			if want := mustHex(t, tc.want); !bytes.Equal(got, want) {
				t.Fatalf("got %x, want %x (source: %s)", got, want, tc.src)
			}
		})
	}
}

func TestParameterValidation(t *testing.T) {
	pw := []byte("pw")
	salt := []byte("saltsalt")
	tests := []struct {
		name            string
		t, m, p, keyLen uint32
		salt            []byte
	}{
		{"zero time", 0, 64, 1, 32, salt},
		{"zero lanes", 1, 64, 0, 32, salt},
		{"memory below 8 per lane", 1, 15, 2, 32, salt},
		{"short key", 1, 64, 1, 3, salt},
		{"short salt", 1, 64, 1, 32, []byte("short")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := IDKey(pw, tc.salt, nil, nil, tc.t, tc.m, tc.p, tc.keyLen)
			if !errors.Is(err, ErrParams) {
				t.Fatalf("got err %v, want ErrParams", err)
			}
		})
	}
}

// TestHPrimeLongOutput checks the chained H' construction for outputs longer
// than 64 bytes, which Argon2 uses to fill the 1 KiB blocks. The tau=65 value
// is V1[0:32] || BLAKE2b-33(V1) with V1 = BLAKE2b-64(LE32(65) || "x"),
// computed with Python's hashlib.blake2b (independent of this package).
func TestHPrimeLongOutput(t *testing.T) {
	for _, tau := range []uint32{64, 65, 96, 1024} {
		if got := hPrime([]byte("x"), tau); len(got) != int(tau) {
			t.Fatalf("hPrime(tau=%d) len %d", tau, len(got))
		}
	}
	want := mustHex(t, "a9b94fa578d4f44c050232e1eeba8827b2deabe26e436d127e1a09054ce40a481a551770421b25ebed417903442d33a29c5c763040ecf771fd454393d8433d0003")
	if got := hPrime([]byte("x"), 65); !bytes.Equal(got, want) {
		t.Fatalf("got %x, want %x", got, want)
	}
}
