//go:build (!js || !wasm) && fwexp && go1.27

package auth

import (
	"crypto/mldsa"
	"crypto/rand"
	"errors"
)

var (
	// ErrMLDSANilSigner is returned when signing or verifying with a nil MLDSASigner.
	ErrMLDSANilSigner = errors.New("auth: ML-DSA signer is nil")
	// ErrMLDSAInvalidSeed is returned when a seed does not match mldsa.PrivateKeySize bytes.
	ErrMLDSAInvalidSeed = errors.New("auth: ML-DSA seed must be 32 bytes")
)

// MLDSASigner wraps a FIPS 204 post-quantum ML-DSA private key.
//
// Available only on native targets when built with -tags fwexp on Go 1.27+.
type MLDSASigner struct {
	key *mldsa.PrivateKey
}

// NewMLDSASigner generates a new ML-DSA-65 signer (recommended NIST Level 3 default).
func NewMLDSASigner() (*MLDSASigner, error) {
	return NewMLDSASigner65()
}

// NewMLDSASigner44 generates a new ML-DSA-44 signer (NIST Level 2).
func NewMLDSASigner44() (*MLDSASigner, error) {
	return generateMLDSASigner(mldsa.MLDSA44())
}

// NewMLDSASigner65 generates a new ML-DSA-65 signer (NIST Level 3).
func NewMLDSASigner65() (*MLDSASigner, error) {
	return generateMLDSASigner(mldsa.MLDSA65())
}

// NewMLDSASigner87 generates a new ML-DSA-87 signer (NIST Level 5).
func NewMLDSASigner87() (*MLDSASigner, error) {
	return generateMLDSASigner(mldsa.MLDSA87())
}

func generateMLDSASigner(params mldsa.Parameters) (*MLDSASigner, error) {
	key, err := mldsa.GenerateKey(params)
	if err != nil {
		return nil, err
	}
	return &MLDSASigner{key: key}, nil
}

// NewMLDSASignerFromSeed reconstructs an ML-DSA signer from a 32-byte seed and
// FIPS 204 parameter set.
func NewMLDSASignerFromSeed(params mldsa.Parameters, seed []byte) (*MLDSASigner, error) {
	if len(seed) != mldsa.PrivateKeySize {
		return nil, ErrMLDSAInvalidSeed
	}
	key, err := mldsa.NewPrivateKey(params, seed)
	if err != nil {
		return nil, err
	}
	return &MLDSASigner{key: key}, nil
}

// Sign creates a hedged (randomized) FIPS 204 ML-DSA signature over message.
func (s *MLDSASigner) Sign(message []byte) ([]byte, error) {
	if s == nil || s.key == nil {
		return nil, ErrMLDSANilSigner
	}
	return s.key.Sign(rand.Reader, message, nil)
}

// SignDeterministic creates a deterministic FIPS 204 ML-DSA signature over message.
func (s *MLDSASigner) SignDeterministic(message []byte) ([]byte, error) {
	if s == nil || s.key == nil {
		return nil, ErrMLDSANilSigner
	}
	return s.key.SignDeterministic(message, nil)
}

// Verify reports whether sig is a valid ML-DSA signature for message produced by s.
func (s *MLDSASigner) Verify(message, sig []byte) error {
	if s == nil || s.key == nil {
		return ErrMLDSANilSigner
	}
	return mldsa.Verify(s.key.PublicKey(), message, sig, nil)
}

// PublicKeyBytes returns the encoded FIPS 204 public key bytes for s.
func (s *MLDSASigner) PublicKeyBytes() []byte {
	if s == nil || s.key == nil {
		return nil
	}
	return s.key.PublicKey().Bytes()
}

// VerifyMLDSA verifies a FIPS 204 ML-DSA signature against raw encoded public key bytes.
func VerifyMLDSA(params mldsa.Parameters, pubKeyBytes, message, sig []byte) error {
	pk, err := mldsa.NewPublicKey(params, pubKeyBytes)
	if err != nil {
		return err
	}
	return mldsa.Verify(pk, message, sig, nil)
}
