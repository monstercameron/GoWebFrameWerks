//go:build !js || !wasm

package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/auth/internal/argon2"
)

// Password hashing parameters. The defaults follow RFC 9106 section 4's second
// recommended option (64 MiB, 3 passes, 4 lanes), which is well above OWASP's
// current minimum for Argon2id (19 MiB, 2 passes, 1 lane). The limits bound
// what VerifyPassword will compute, so a hostile encoded string cannot make it
// allocate gigabytes or run for minutes.
const (
	passwordTime      = 3
	passwordMemoryKiB = 64 * 1024
	passwordLanes     = 4
	passwordSaltLen   = 16
	passwordKeyLen    = 32

	maxPasswordTime      = 10
	maxPasswordMemoryKiB = 256 * 1024 // 256 MiB
	maxPasswordLanes     = 16
	minPasswordSaltLen   = 8
	maxPasswordSaltLen   = 64
	minPasswordKeyLen    = 16
	maxPasswordKeyLen    = 64
	// maxEncodedHashLen rejects oversized strings before any decoding.
	maxEncodedHashLen = 512
)

// ErrMalformedHash is returned by VerifyPassword when the encoded string is not
// an Argon2id PHC string this package produced or accepts.
var ErrMalformedHash = errors.New("auth: malformed password hash")

// HashPassword returns pw hashed with Argon2id, encoded as a PHC string:
// $argon2id$v=19$m=65536,t=3,p=4$<salt>$<hash>, with unpadded standard base64.
// The salt is 16 random bytes from crypto/rand. Store the whole string.
func HashPassword(pw string) (string, error) {
	salt := make([]byte, passwordSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := argon2.IDKey([]byte(pw), salt, nil, nil, passwordTime, passwordMemoryKiB, passwordLanes, passwordKeyLen)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("$argon2id$v=")
	b.WriteString(strconv.Itoa(argon2.Version))
	b.WriteString("$m=")
	b.WriteString(strconv.Itoa(passwordMemoryKiB))
	b.WriteString(",t=")
	b.WriteString(strconv.Itoa(passwordTime))
	b.WriteString(",p=")
	b.WriteString(strconv.Itoa(passwordLanes))
	b.WriteByte('$')
	b.WriteString(base64.RawStdEncoding.EncodeToString(salt))
	b.WriteByte('$')
	b.WriteString(base64.RawStdEncoding.EncodeToString(key))
	return b.String(), nil
}

// VerifyPassword checks pw against an encoded hash from HashPassword.
//
// ok is true when pw matches. rehash is true when ok is true and the stored
// parameters are below the current defaults (or the salt or key is shorter than
// the current length), so the caller should store HashPassword(pw) again. err
// is ErrMalformedHash when encoded is not a valid string within the accepted
// limits. A wrong password is not an error. The
// comparison is constant-time.
func VerifyPassword(encoded, pw string) (ok, rehash bool, err error) {
	p, err := parsePasswordHash(encoded)
	if err != nil {
		return false, false, err
	}
	got, err := argon2.IDKey([]byte(pw), p.salt, nil, nil, p.time, p.memoryKiB, p.lanes, uint32(len(p.key)))
	if err != nil {
		return false, false, err
	}
	if subtle.ConstantTimeCompare(got, p.key) != 1 {
		return false, false, nil
	}
	rehash = p.time < passwordTime || p.memoryKiB < passwordMemoryKiB || p.lanes < passwordLanes ||
		len(p.salt) < passwordSaltLen || len(p.key) < passwordKeyLen
	return true, rehash, nil
}

type passwordHash struct {
	time, memoryKiB, lanes uint32
	salt, key              []byte
}

// parsePasswordHash decodes and validates a PHC string. Every field must be
// canonical: no extra fields, no leading zeros, no signs, and strict base64
// with zero trailing bits. Parameters are checked against the limits before
// any allocation happens.
func parsePasswordHash(s string) (passwordHash, error) {
	var p passwordHash
	if len(s) > maxEncodedHashLen {
		return p, ErrMalformedHash
	}
	parts := strings.Split(s, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != "v=19" {
		return p, ErrMalformedHash
	}
	fields := strings.Split(parts[3], ",")
	if len(fields) != 3 {
		return p, ErrMalformedHash
	}
	var ok bool
	if p.memoryKiB, ok = parseDecimalParam(fields[0], "m="); !ok {
		return p, ErrMalformedHash
	}
	if p.time, ok = parseDecimalParam(fields[1], "t="); !ok {
		return p, ErrMalformedHash
	}
	if p.lanes, ok = parseDecimalParam(fields[2], "p="); !ok {
		return p, ErrMalformedHash
	}
	if p.time < 1 || p.time > maxPasswordTime ||
		p.lanes < 1 || p.lanes > maxPasswordLanes ||
		p.memoryKiB < 8*p.lanes || p.memoryKiB > maxPasswordMemoryKiB {
		return p, ErrMalformedHash
	}
	var err error
	if p.salt, err = decodeRawBase64(parts[4], minPasswordSaltLen, maxPasswordSaltLen); err != nil {
		return p, err
	}
	if p.key, err = decodeRawBase64(parts[5], minPasswordKeyLen, maxPasswordKeyLen); err != nil {
		return p, err
	}
	return p, nil
}

// parseDecimalParam reads one "name=value" field whose value is a canonical
// decimal number that fits in uint32.
func parseDecimalParam(field, name string) (uint32, bool) {
	val, found := strings.CutPrefix(field, name)
	if !found || val == "" || len(val) > 10 || (len(val) > 1 && val[0] == '0') {
		return 0, false
	}
	for i := range len(val) {
		if val[i] < '0' || val[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseUint(val, 10, 32)
	if err != nil {
		return 0, false
	}
	return uint32(n), true
}

func decodeRawBase64(s string, minLen, maxLen int) ([]byte, error) {
	if len(s) > base64.RawStdEncoding.EncodedLen(maxLen) {
		return nil, ErrMalformedHash
	}
	// base64 decoding skips \r and \n, so the alphabet is checked first.
	for i := range len(s) {
		c := s[i]
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '+' || c == '/') {
			return nil, ErrMalformedHash
		}
	}
	b, err := base64.RawStdEncoding.Strict().DecodeString(s)
	if err != nil || len(b) < minLen || len(b) > maxLen {
		return nil, ErrMalformedHash
	}
	return b, nil
}
