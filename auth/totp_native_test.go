//go:build !js || !wasm

package auth

import (
	"strings"
	"testing"
	"time"
)

// rfcSecret is the ASCII seed "12345678901234567890" from RFC 4226 Appendix D
// and RFC 6238 Appendix B, base32 encoded as the public API takes it.
const rfcSecret = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"

func TestHOTPRFC4226(t *testing.T) {
	// RFC 4226 Appendix D, Table 2.
	want := []string{"755224", "287082", "359152", "969429", "338314",
		"254676", "287922", "162583", "399871", "520489"}
	key := []byte("12345678901234567890")
	for i, w := range want {
		if got := hotp(key, uint64(i)); got != w {
			t.Fatalf("counter %d: got %s, want %s (source: RFC 4226 Appendix D)", i, got, w)
		}
	}
}

// TestVerifyTOTPRFC6238 uses the SHA-1 rows of RFC 6238 Appendix B. The RFC
// prints eight digits; the six-digit codes are its last six digits, which is
// what the authenticator shows.
func TestVerifyTOTPRFC6238(t *testing.T) {
	tests := []struct {
		unix int64
		code string
	}{
		{59, "287082"},          // RFC 94287082
		{1111111109, "081804"},  // RFC 07081804
		{1111111111, "050471"},  // RFC 14050471
		{1234567890, "005924"},  // RFC 89005924
		{2000000000, "279037"},  // RFC 69279037
		{20000000000, "353130"}, // RFC 65353130
	}
	for _, tc := range tests {
		step, ok := VerifyTOTP(rfcSecret, tc.code, time.Unix(tc.unix, 0), -1)
		if !ok || step != tc.unix/30 {
			t.Fatalf("time %d code %s: got step %d ok %v, want step %d ok true (source: RFC 6238 Appendix B)",
				tc.unix, tc.code, step, ok, tc.unix/30)
		}
	}
}

func TestVerifyTOTPSkew(t *testing.T) {
	now := time.Unix(59, 0) // step 1
	tests := []struct {
		name string
		code string // HOTP of the counter named in the comment
		ok   bool
	}{
		{"previous step accepted", "755224", true},   // counter 0
		{"current step accepted", "287082", true},    // counter 1
		{"next step accepted", "359152", true},       // counter 2
		{"two steps ahead refused", "969429", false}, // counter 3
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, ok := VerifyTOTP(rfcSecret, tc.code, now, -1)
			if ok != tc.ok {
				t.Fatalf("got ok %v, want %v", ok, tc.ok)
			}
		})
	}
	// Two steps behind is refused too: step 1 looked at from step 3.
	if _, ok := VerifyTOTP(rfcSecret, "755224", time.Unix(59+60, 0), -1); ok {
		t.Fatal("code two steps behind accepted")
	}
}

func TestVerifyTOTPReplay(t *testing.T) {
	now := time.Unix(59, 0)
	step, ok := VerifyTOTP(rfcSecret, "287082", now, -1)
	if !ok || step != 1 {
		t.Fatalf("first use: got step %d ok %v, want 1 true", step, ok)
	}
	if _, ok := VerifyTOTP(rfcSecret, "287082", now, step); ok {
		t.Fatal("replay at lastStep accepted")
	}
	// The previous step is now at or before lastStep, so its code is refused.
	if _, ok := VerifyTOTP(rfcSecret, "755224", now, step); ok {
		t.Fatal("code for a step before lastStep accepted")
	}
	// The next step is still accepted after a use of the current one.
	if s, ok := VerifyTOTP(rfcSecret, "359152", now, step); !ok || s != 2 {
		t.Fatalf("next step: got step %d ok %v, want 2 true", s, ok)
	}
}

func TestVerifyTOTPRefusesMalformedInput(t *testing.T) {
	now := time.Unix(59, 0)
	tests := []struct {
		name, secret, code string
	}{
		{"five digits", rfcSecret, "28708"},
		{"seven digits", rfcSecret, "2870822"},
		{"empty code", rfcSecret, ""},
		{"letter", rfcSecret, "28708a"},
		{"sign", rfcSecret, "+28708"},
		{"space", rfcSecret, " 28708"},
		{"short secret 19 bytes", "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQO", "287082"},
		{"not base32", "!!!!!!!!", "287082"},
		{"empty secret", "", "287082"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if step, ok := VerifyTOTP(tc.secret, tc.code, now, 0); ok || step != 0 {
				t.Fatalf("got step %d ok %v, want lastStep 0 and false", step, ok)
			}
		})
	}
}

func TestNewTOTPSecret(t *testing.T) {
	a, err := NewTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != 32 || strings.ContainsAny(a, "=") {
		t.Fatalf("secret %q: want 32 unpadded base32 chars (160 bits)", a)
	}
	if a == b {
		t.Fatal("two secrets are equal")
	}
	// A fresh secret must decode (160 bits). Its own code must verify.
	key, _ := base32Secret.DecodeString(a)
	if len(key) != totpSecretBytes {
		t.Fatalf("secret decodes to %d bytes, want %d", len(key), totpSecretBytes)
	}
	if step, ok := VerifyTOTP(a, hotp(key, 1000), time.Unix(1000*30, 0), -1); !ok || step != 1000 {
		t.Fatalf("own code: got step %d ok %v, want 1000 true", step, ok)
	}
}

func TestTOTPURI(t *testing.T) {
	tests := []struct {
		name                    string
		secret, issuer, account string
		want                    string
	}{
		{"plain", "JBSWY3DPEHPK3PXP", "Acme", "alice@example.com",
			"otpauth://totp/Acme:alice%40example.com?secret=JBSWY3DPEHPK3PXP&issuer=Acme&algorithm=SHA1&digits=6&period=30"},
		{"reserved characters", "JBSWY3DPEHPK3PXP", "Acme: Corp/&x", "a@b c",
			"otpauth://totp/Acme%3A%20Corp%2F%26x:a%40b%20c?secret=JBSWY3DPEHPK3PXP&issuer=Acme%3A%20Corp%2F%26x&algorithm=SHA1&digits=6&period=30"},
		{"plus is not a space", "JBSWY3DPEHPK3PXP", "", "a+b?c#d",
			"otpauth://totp/a%2Bb%3Fc%23d?secret=JBSWY3DPEHPK3PXP&algorithm=SHA1&digits=6&period=30"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := TOTPURI(tc.secret, tc.issuer, tc.account); got != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}
}

func TestFloorDivBeforeEpoch(t *testing.T) {
	if got := floorDiv(-1, 30); got != -1 {
		t.Fatalf("floorDiv(-1, 30) = %d, want -1", got)
	}
	if got := floorDiv(-30, 30); got != -1 {
		t.Fatalf("floorDiv(-30, 30) = %d, want -1", got)
	}
}
