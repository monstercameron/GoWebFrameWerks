//go:build (!js || !wasm) && fwexp && go1.27

package auth

import (
	"bytes"
	"crypto/mldsa"
	"crypto/rand"
	"errors"
	"testing"
)

func TestMLDSASignAndVerifyVariants(t *testing.T) {
	cases := []struct {
		name       string
		params     mldsa.Parameters
		newSigner  func() (*MLDSASigner, error)
		pubKeySize int
		sigSize    int
	}{
		{
			name:       "ML-DSA-44",
			params:     mldsa.MLDSA44(),
			newSigner:  NewMLDSASigner44,
			pubKeySize: mldsa.MLDSA44PublicKeySize,
			sigSize:    mldsa.MLDSA44SignatureSize,
		},
		{
			name:       "ML-DSA-65",
			params:     mldsa.MLDSA65(),
			newSigner:  NewMLDSASigner65,
			pubKeySize: mldsa.MLDSA65PublicKeySize,
			sigSize:    mldsa.MLDSA65SignatureSize,
		},
		{
			name:       "ML-DSA-65-default-alias",
			params:     mldsa.MLDSA65(),
			newSigner:  NewMLDSASigner,
			pubKeySize: mldsa.MLDSA65PublicKeySize,
			sigSize:    mldsa.MLDSA65SignatureSize,
		},
		{
			name:       "ML-DSA-87",
			params:     mldsa.MLDSA87(),
			newSigner:  NewMLDSASigner87,
			pubKeySize: mldsa.MLDSA87PublicKeySize,
			sigSize:    mldsa.MLDSA87SignatureSize,
		},
	}

	msg := []byte("GoWebFrameWerks post-quantum FIPS 204 test message")

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			signer, err := tc.newSigner()
			if err != nil {
				t.Fatalf("newSigner: %v", err)
			}
			other, err := tc.newSigner()
			if err != nil {
				t.Fatalf("newSigner(other): %v", err)
			}

			pub := signer.PublicKeyBytes()
			if len(pub) != tc.pubKeySize {
				t.Fatalf("len(PublicKeyBytes()) = %d, want %d", len(pub), tc.pubKeySize)
			}

			// Hedged Sign + Verify + VerifyMLDSA
			sig, err := signer.Sign(msg)
			if err != nil {
				t.Fatalf("Sign: %v", err)
			}
			if len(sig) != tc.sigSize {
				t.Fatalf("len(sig) = %d, want %d", len(sig), tc.sigSize)
			}
			if err := signer.Verify(msg, sig); err != nil {
				t.Fatalf("Verify(valid): %v", err)
			}
			if err := VerifyMLDSA(tc.params, pub, msg, sig); err != nil {
				t.Fatalf("VerifyMLDSA(valid): %v", err)
			}

			// Deterministic SignDeterministic
			det1, err := signer.SignDeterministic(msg)
			if err != nil {
				t.Fatalf("SignDeterministic(1): %v", err)
			}
			det2, err := signer.SignDeterministic(msg)
			if err != nil {
				t.Fatalf("SignDeterministic(2): %v", err)
			}
			if !bytes.Equal(det1, det2) {
				t.Fatal("SignDeterministic produced different signatures for same key and message")
			}
			if err := signer.Verify(msg, det1); err != nil {
				t.Fatalf("Verify(deterministic): %v", err)
			}

			// Tampered message rejected
			tamperedMsg := append([]byte(nil), msg...)
			tamperedMsg[0] ^= 0xff
			if err := signer.Verify(tamperedMsg, sig); err == nil {
				t.Fatal("Verify accepted tampered message")
			}
			if err := VerifyMLDSA(tc.params, pub, tamperedMsg, sig); err == nil {
				t.Fatal("VerifyMLDSA accepted tampered message")
			}

			// Tampered signature rejected
			tamperedSig := append([]byte(nil), sig...)
			tamperedSig[len(tamperedSig)-1] ^= 0x01
			if err := signer.Verify(msg, tamperedSig); err == nil {
				t.Fatal("Verify accepted tampered signature")
			}
			if err := VerifyMLDSA(tc.params, pub, msg, tamperedSig); err == nil {
				t.Fatal("VerifyMLDSA accepted tampered signature")
			}

			// Wrong key rejected
			if err := other.Verify(msg, sig); err == nil {
				t.Fatal("other.Verify accepted signature from different key")
			}
			if err := VerifyMLDSA(tc.params, other.PublicKeyBytes(), msg, sig); err == nil {
				t.Fatal("VerifyMLDSA accepted signature with wrong public key")
			}
		})
	}
}

func TestMLDSAFromSeedDeterministicRestore(t *testing.T) {
	seed := make([]byte, mldsa.PrivateKeySize)
	if _, err := rand.Read(seed); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	msg := []byte("deterministic seed restore")

	s1, err := NewMLDSASignerFromSeed(mldsa.MLDSA65(), seed)
	if err != nil {
		t.Fatalf("NewMLDSASignerFromSeed(1): %v", err)
	}
	s2, err := NewMLDSASignerFromSeed(mldsa.MLDSA65(), seed)
	if err != nil {
		t.Fatalf("NewMLDSASignerFromSeed(2): %v", err)
	}

	if !bytes.Equal(s1.PublicKeyBytes(), s2.PublicKeyBytes()) {
		t.Fatal("restored signer public key differs from original")
	}

	sig1, err := s1.SignDeterministic(msg)
	if err != nil {
		t.Fatalf("s1.SignDeterministic: %v", err)
	}
	sig2, err := s2.SignDeterministic(msg)
	if err != nil {
		t.Fatalf("s2.SignDeterministic: %v", err)
	}
	if !bytes.Equal(sig1, sig2) {
		t.Fatal("restored signer deterministic signature differs")
	}
	if err := s2.Verify(msg, sig1); err != nil {
		t.Fatalf("s2.Verify(sig1): %v", err)
	}
}

func TestMLDSAErrorCases(t *testing.T) {
	if _, err := NewMLDSASignerFromSeed(mldsa.MLDSA65(), []byte("too-short")); !errors.Is(err, ErrMLDSAInvalidSeed) {
		t.Fatalf("short seed err = %v, want ErrMLDSAInvalidSeed", err)
	}
	var nilSigner *MLDSASigner
	if _, err := nilSigner.Sign([]byte("x")); !errors.Is(err, ErrMLDSANilSigner) {
		t.Fatalf("nil Sign err = %v, want ErrMLDSANilSigner", err)
	}
	if _, err := nilSigner.SignDeterministic([]byte("x")); !errors.Is(err, ErrMLDSANilSigner) {
		t.Fatalf("nil SignDeterministic err = %v, want ErrMLDSANilSigner", err)
	}
	if err := nilSigner.Verify([]byte("x"), []byte("y")); !errors.Is(err, ErrMLDSANilSigner) {
		t.Fatalf("nil Verify err = %v, want ErrMLDSANilSigner", err)
	}
	if pub := nilSigner.PublicKeyBytes(); pub != nil {
		t.Fatalf("nil PublicKeyBytes = %v, want nil", pub)
	}
	if err := VerifyMLDSA(mldsa.MLDSA65(), []byte("bad"), []byte("msg"), []byte("sig")); err == nil {
		t.Fatal("VerifyMLDSA accepted invalid public key encoding")
	}
}
