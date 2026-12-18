//go:build !js || !wasm

package crypto

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"math/big"
)

// RandomBytes returns n cryptographically secure random bytes.
func RandomBytes(n int) ([]byte, error) {
	if n < 0 {
		return nil, ErrNegativeLength
	}
	if n == 0 {
		return []byte{}, nil
	}
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
}

// RandomUUID returns a randomly generated RFC 4122 version 4 UUID string.
func RandomUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return formatUUIDv4(b), nil
}

// EncryptAESGCM encrypts plaintext with AES-GCM using a 16-, 24-, or 32-byte
// key and optional additional authenticated data (aad), returning the
// ciphertext (including the 16-byte authentication tag) and a freshly generated
// 12-byte random nonce.
func EncryptAESGCM(ctx context.Context, key, plaintext, aad []byte) (ciphertext, nonce []byte, err error) {
	if err := checkContext(ctx); err != nil {
		return nil, nil, err
	}
	if err := validateAESKeyLen(key); err != nil {
		return nil, nil, err
	}
	nonce, err = RandomBytes(aesGCMNonceSize)
	if err != nil {
		return nil, nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, nil, ErrInvalidKey
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, nil, err
	}
	ciphertext = gcm.Seal(nil, nonce, plaintext, aad)
	return ciphertext, nonce, nil
}

// DecryptAESGCM authenticates and decrypts ciphertext using AES-GCM with the
// given key, 12-byte nonce, and optional additional authenticated data (aad).
func DecryptAESGCM(ctx context.Context, key, nonce, ciphertext, aad []byte) ([]byte, error) {
	if err := checkContext(ctx); err != nil {
		return nil, err
	}
	if err := validateAESKeyLen(key); err != nil {
		return nil, err
	}
	if len(nonce) != aesGCMNonceSize {
		return nil, ErrInvalidNonce
	}
	if len(ciphertext) < aesGCMTagSize {
		return nil, ErrDecryptFailed
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, ErrInvalidKey
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	pt, err := gcm.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return nil, ErrDecryptFailed
	}
	if pt == nil {
		return []byte{}, nil
	}
	return pt, nil
}

// GenerateECDSAKeyPair generates an ECDSA P-256 key pair encoded as SPKI
// (PublicKey) and PKCS#8 (PrivateKey) DER bytes.
func GenerateECDSAKeyPair(ctx context.Context) (*ECDSAKeyPair, error) {
	if err := checkContext(ctx); err != nil {
		return nil, err
	}
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		return nil, err
	}
	privDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, err
	}
	return &ECDSAKeyPair{
		PublicKey:  pubDER,
		PrivateKey: privDER,
	}, nil
}

// SignECDSA signs data using ECDSA P-256 with SHA-256 and a PKCS#8 DER private
// key, returning a 64-byte IEEE P1363 (r || s) signature compatible with Web
// Crypto SubtleCrypto.
func SignECDSA(ctx context.Context, privateKey, data []byte) ([]byte, error) {
	if err := checkContext(ctx); err != nil {
		return nil, err
	}
	if len(privateKey) == 0 {
		return nil, ErrInvalidKey
	}
	parsed, err := x509.ParsePKCS8PrivateKey(privateKey)
	if err != nil {
		return nil, ErrInvalidKey
	}
	priv, ok := parsed.(*ecdsa.PrivateKey)
	if !ok || priv.Curve != elliptic.P256() {
		return nil, ErrInvalidKey
	}
	digest := sha256.Sum256(data)
	r, s, err := ecdsa.Sign(rand.Reader, priv, digest[:])
	if err != nil {
		return nil, err
	}
	sig := make([]byte, ecdsaP256SigSize)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return sig, nil
}

// VerifyECDSA verifies a 64-byte IEEE P1363 (r || s) ECDSA P-256 SHA-256
// signature over data using an SPKI DER public key.
func VerifyECDSA(ctx context.Context, publicKey, data, sig []byte) (bool, error) {
	if err := checkContext(ctx); err != nil {
		return false, err
	}
	if len(publicKey) == 0 {
		return false, ErrInvalidKey
	}
	parsed, err := x509.ParsePKIXPublicKey(publicKey)
	if err != nil {
		return false, ErrInvalidKey
	}
	pub, ok := parsed.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		return false, ErrInvalidKey
	}
	if len(sig) != ecdsaP256SigSize {
		return false, nil
	}
	r := new(big.Int).SetBytes(sig[:32])
	s := new(big.Int).SetBytes(sig[32:])
	digest := sha256.Sum256(data)
	return ecdsa.Verify(pub, digest[:], r, s), nil
}

// DeriveKeyPBKDF2 derives keyLen bytes from password and salt using RFC 2898
// PBKDF2 with HMAC-SHA256. Rejects iterations < 1000 or keyLen <= 0.
func DeriveKeyPBKDF2(ctx context.Context, password, salt []byte, iterations, keyLen int) ([]byte, error) {
	if err := checkContext(ctx); err != nil {
		return nil, err
	}
	if iterations < minPBKDF2Iters || keyLen <= 0 {
		return nil, ErrInvalidParam
	}

	prf := hmac.New(sha256.New, password)
	hashLen := prf.Size()
	numBlocks := (keyLen + hashLen - 1) / hashLen

	var buf [4]byte
	dk := make([]byte, 0, numBlocks*hashLen)
	u := make([]byte, hashLen)

	for block := 1; block <= numBlocks; block++ {
		if err := checkContext(ctx); err != nil {
			return nil, err
		}
		prf.Reset()
		prf.Write(salt)
		buf[0] = byte(block >> 24)
		buf[1] = byte(block >> 16)
		buf[2] = byte(block >> 8)
		buf[3] = byte(block)
		prf.Write(buf[:4])
		dk = prf.Sum(dk)
		t := dk[len(dk)-hashLen:]
		copy(u, t)

		for n := 2; n <= iterations; n++ {
			if n&1023 == 0 {
				if err := checkContext(ctx); err != nil {
					return nil, err
				}
			}
			prf.Reset()
			prf.Write(u)
			u = u[:0]
			u = prf.Sum(u)
			for x := range u {
				t[x] ^= u[x]
			}
		}
	}
	return dk[:keyLen], nil
}

// DeriveKeyHKDF derives keyLen bytes from secret, salt, and info using RFC 5869
// HKDF with HMAC-SHA256.
func DeriveKeyHKDF(ctx context.Context, secret, salt, info []byte, keyLen int) ([]byte, error) {
	if err := checkContext(ctx); err != nil {
		return nil, err
	}
	if keyLen <= 0 || keyLen > maxHKDFSHA256Bytes {
		return nil, ErrInvalidParam
	}

	// RFC 5869 §2.2 HKDF-Extract: if salt is not provided, it is set to a string
	// of HashLen zeros.
	extractSalt := salt
	if len(extractSalt) == 0 {
		extractSalt = make([]byte, sha256.Size)
	}
	extractor := hmac.New(sha256.New, extractSalt)
	extractor.Write(secret)
	prk := extractor.Sum(nil)

	// RFC 5869 §2.3 HKDF-Expand.
	n := (keyLen + sha256.Size - 1) / sha256.Size
	okm := make([]byte, 0, n*sha256.Size)
	var prev []byte
	expander := hmac.New(sha256.New, prk)
	for i := 1; i <= n; i++ {
		if err := checkContext(ctx); err != nil {
			return nil, err
		}
		expander.Reset()
		expander.Write(prev)
		expander.Write(info)
		expander.Write([]byte{byte(i)})
		prev = expander.Sum(nil)
		okm = append(okm, prev...)
	}
	return okm[:keyLen], nil
}
