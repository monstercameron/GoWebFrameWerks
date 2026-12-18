// Package crypto provides cryptographic primitives backed by the Web Crypto
// API on js/wasm and the Go standard library on native targets.
package crypto

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"errors"
)

var (
	// ErrNegativeLength indicates a negative byte length was passed to RandomBytes.
	ErrNegativeLength = errors.New("crypto: length must be non-negative")
	// ErrUnavailable indicates the browser Web Crypto API is not available.
	ErrUnavailable = errors.New("crypto: web crypto API is unavailable")
	// ErrInvalidKey indicates a malformed or wrong-length cryptographic key.
	ErrInvalidKey = errors.New("crypto: invalid key")
	// ErrInvalidNonce indicates a wrong-length AEAD nonce.
	ErrInvalidNonce = errors.New("crypto: invalid nonce")
	// ErrInvalidParam indicates an invalid cryptographic parameter (such as PBKDF2 iterations or key length).
	ErrInvalidParam = errors.New("crypto: invalid parameter")
	// ErrDecryptFailed indicates authenticated decryption failed (wrong key, nonce, AAD, or tampered ciphertext).
	ErrDecryptFailed = errors.New("crypto: decryption failed")
)

const (
	aesGCMNonceSize    = 12
	aesGCMTagSize      = 16
	ecdsaP256SigSize   = 64
	minPBKDF2Iters     = 1000
	maxHKDFSHA256Bytes = 255 * sha256.Size
)

// ECDSAKeyPair holds a P-256 ECDSA key pair serialized in standard DER formats:
// PublicKey is SubjectPublicKeyInfo (SPKI) DER and PrivateKey is PKCS#8 DER.
type ECDSAKeyPair struct {
	PublicKey  []byte
	PrivateKey []byte
}

func checkContext(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	return ctx.Err()
}

func validateAESKeyLen(key []byte) error {
	switch len(key) {
	case 16, 24, 32:
		return nil
	default:
		return ErrInvalidKey
	}
}

// GenerateAESKey returns a freshly generated 256-bit (32-byte) AES key.
func GenerateAESKey(ctx context.Context) ([]byte, error) {
	if err := checkContext(ctx); err != nil {
		return nil, err
	}
	return RandomBytes(32)
}

// SHA256 returns the SHA-256 digest of data.
func SHA256(ctx context.Context, data []byte) ([32]byte, error) {
	if err := ctx.Err(); err != nil {
		return [32]byte{}, err
	}
	return sha256.Sum256(data), nil
}

// SHA384 returns the SHA-384 digest of data.
func SHA384(ctx context.Context, data []byte) ([48]byte, error) {
	if err := ctx.Err(); err != nil {
		return [48]byte{}, err
	}
	return sha512.Sum384(data), nil
}

// SHA512 returns the SHA-512 digest of data.
func SHA512(ctx context.Context, data []byte) ([64]byte, error) {
	if err := ctx.Err(); err != nil {
		return [64]byte{}, err
	}
	return sha512.Sum512(data), nil
}

// HMACSHA256 computes the HMAC-SHA256 tag of data using key.
func HMACSHA256(ctx context.Context, key, data []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(data)
	return mac.Sum(nil), nil
}

// ConstantTimeEqual reports whether a and b have equal length and contents
// without leaking timing information about their contents.
func ConstantTimeEqual(a, b []byte) bool {
	return subtle.ConstantTimeCompare(a, b) == 1
}

func formatUUIDv4(b [16]byte) string {
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80

	var dst [36]byte
	encodeHex(dst[0:8], b[0:4])
	dst[8] = '-'
	encodeHex(dst[9:13], b[4:6])
	dst[13] = '-'
	encodeHex(dst[14:18], b[6:8])
	dst[18] = '-'
	encodeHex(dst[19:23], b[8:10])
	dst[23] = '-'
	encodeHex(dst[24:36], b[10:16])
	return string(dst[:])
}

func encodeHex(dst, src []byte) {
	const hextable = "0123456789abcdef"
	for i, v := range src {
		dst[i*2] = hextable[v>>4]
		dst[i*2+1] = hextable[v&0x0f]
	}
}
