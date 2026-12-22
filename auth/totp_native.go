//go:build !js || !wasm

package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"net/url"
	"strings"
	"time"
)

const (
	// totpSecretBytes is 160 bits, the minimum RFC 4226 section 4 recommends.
	totpSecretBytes = 20
	totpPeriod      = 30 // seconds per step (RFC 6238 default)
	totpDigits      = 6
	// totpSkew is the number of steps accepted on each side of the current
	// step, to absorb clock drift between the server and the authenticator.
	totpSkew = 1
)

// base32Secret is RFC 4648 base32 without padding, the form authenticator apps
// expect in the otpauth URI.
var base32Secret = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewTOTPSecret returns a new random 160-bit TOTP secret, base32 encoded without
// padding. Store it on the server, and give it to the user in TOTPURI.
func NewTOTPSecret() (string, error) {
	key := make([]byte, totpSecretBytes)
	if _, err := rand.Read(key); err != nil {
		return "", err
	}
	return base32Secret.EncodeToString(key), nil
}

// TOTPURI returns the otpauth://totp URI (Google Key Uri Format) for a secret,
// for use in a QR code. The issuer and account are percent-encoded, so ':', '/',
// '?', '&', '#' and spaces in them cannot change the URI's structure. issuer may
// be empty, in which case the issuer parameter is omitted.
func TOTPURI(secret, issuer, account string) string {
	label := totpEscape(account)
	if issuer != "" {
		label = totpEscape(issuer) + ":" + label
	}
	q := "secret=" + url.QueryEscape(secret)
	if issuer != "" {
		q += "&issuer=" + totpEscape(issuer)
	}
	q += "&algorithm=SHA1&digits=6&period=30"
	return "otpauth://totp/" + label + "?" + q
}

// totpEscape percent-encodes s for use inside a URI component. url.QueryEscape
// writes spaces as '+', which a URI path reads literally, so they are rewritten
// to %20.
func totpEscape(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

// VerifyTOTP checks a 6-digit TOTP code against secret at time now.
//
// It accepts the steps current-1, current and current+1, where a step is
// floor(now / 30s). A step at or before lastStep is refused, so each code works
// once. On success it returns the highest matching step, which the caller must
// store as the new lastStep. On failure it returns lastStep and false.
//
// The secret is the base32 string from NewTOTPSecret and must decode to at least
// 160 bits. The code must be exactly six ASCII digits. Every candidate is compared
// in constant time.
func VerifyTOTP(secret, code string, now time.Time, lastStep int64) (int64, bool) {
	key, err := base32Secret.DecodeString(strings.ToUpper(secret))
	if err != nil || len(key) < totpSecretBytes {
		return lastStep, false
	}
	if len(code) != totpDigits || !allDigits(code) {
		return lastStep, false
	}
	current := floorDiv(now.Unix(), totpPeriod)
	best := lastStep
	matched := false
	for d := -totpSkew; d <= totpSkew; d++ {
		step := current + int64(d)
		if step <= lastStep {
			continue
		}
		want := hotp(key, uint64(step))
		// Compare every candidate even after a match, so the work does not
		// depend on which step matched.
		if subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
			if !matched || step > best {
				best = step
			}
			matched = true
		}
	}
	if !matched {
		return lastStep, false
	}
	return best, true
}

// hotp is the HMAC-based one-time password of RFC 4226 section 5.3 (SHA-1,
// six digits), returned as a zero-padded decimal string.
func hotp(key []byte, counter uint64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)
	mac := hmac.New(sha1.New, key)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	bin := binary.BigEndian.Uint32(sum[off:]) & 0x7fffffff
	n := bin % 1000000
	var out [totpDigits]byte
	for i := totpDigits - 1; i >= 0; i-- {
		out[i] = byte('0' + n%10)
		n /= 10
	}
	return string(out[:])
}

func allDigits(s string) bool {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// floorDiv divides toward negative infinity, so times before 1970 map to the
// correct step.
func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}
