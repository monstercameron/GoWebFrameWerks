package crypto_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/web/crypto"
)

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("hex.DecodeString(%q): %v", s, err)
	}
	return b
}

func TestGenerateAESKey(t *testing.T) {
	ctx := context.Background()

	k1, err := crypto.GenerateAESKey(ctx)
	if err != nil {
		t.Fatalf("GenerateAESKey: %v", err)
	}
	if len(k1) != 32 {
		t.Fatalf("key len: got %d, want 32", len(k1))
	}
	k2, err := crypto.GenerateAESKey(ctx)
	if err != nil {
		t.Fatalf("GenerateAESKey second call: %v", err)
	}
	if bytes.Equal(k1, k2) {
		t.Fatalf("GenerateAESKey produced identical keys: %x", k1)
	}

	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := crypto.GenerateAESKey(cctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled GenerateAESKey: got %v, want %v", err, context.Canceled)
	}
}

func TestAESGCMRoundTripAndTamperRejection(t *testing.T) {
	ctx := context.Background()

	for _, keySize := range []int{16, 24, 32} {
		key, err := crypto.RandomBytes(keySize)
		if err != nil {
			t.Fatalf("RandomBytes(%d): %v", keySize, err)
		}

		for _, tc := range []struct {
			name      string
			plaintext []byte
			aad       []byte
		}{
			{name: "basic", plaintext: []byte("hello GoWebFrameWerks"), aad: []byte("ctx:v1")},
			{name: "empty_plaintext", plaintext: []byte{}, aad: []byte("aad-only")},
			{name: "no_aad", plaintext: []byte("confidential payload"), aad: nil},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ct, nonce, err := crypto.EncryptAESGCM(ctx, key, tc.plaintext, tc.aad)
				if err != nil {
					t.Fatalf("EncryptAESGCM(%d-byte key): %v", keySize, err)
				}
				if len(nonce) != 12 {
					t.Fatalf("nonce len: got %d, want 12", len(nonce))
				}
				if len(ct) != len(tc.plaintext)+16 {
					t.Fatalf("ciphertext len: got %d, want %d", len(ct), len(tc.plaintext)+16)
				}

				got, err := crypto.DecryptAESGCM(ctx, key, nonce, ct, tc.aad)
				if err != nil {
					t.Fatalf("DecryptAESGCM: %v", err)
				}
				if !bytes.Equal(got, tc.plaintext) {
					t.Fatalf("DecryptAESGCM plaintext mismatch: got %q, want %q", got, tc.plaintext)
				}

				// Tampered ciphertext must fail authentication.
				tampered := append([]byte(nil), ct...)
				tampered[0] ^= 0xff
				if _, err := crypto.DecryptAESGCM(ctx, key, nonce, tampered, tc.aad); !errors.Is(err, crypto.ErrDecryptFailed) {
					t.Fatalf("tampered ciphertext: got %v, want ErrDecryptFailed", err)
				}

				// Tampered tag byte must fail authentication.
				tamperedTag := append([]byte(nil), ct...)
				tamperedTag[len(tamperedTag)-1] ^= 0x01
				if _, err := crypto.DecryptAESGCM(ctx, key, nonce, tamperedTag, tc.aad); !errors.Is(err, crypto.ErrDecryptFailed) {
					t.Fatalf("tampered tag: got %v, want ErrDecryptFailed", err)
				}

				// Wrong AAD must fail authentication.
				wrongAAD := append(append([]byte(nil), tc.aad...), 'X')
				if _, err := crypto.DecryptAESGCM(ctx, key, nonce, ct, wrongAAD); !errors.Is(err, crypto.ErrDecryptFailed) {
					t.Fatalf("wrong AAD: got %v, want ErrDecryptFailed", err)
				}

				// Wrong nonce must fail authentication.
				wrongNonce := append([]byte(nil), nonce...)
				wrongNonce[0] ^= 0x80
				if _, err := crypto.DecryptAESGCM(ctx, key, wrongNonce, ct, tc.aad); !errors.Is(err, crypto.ErrDecryptFailed) {
					t.Fatalf("wrong nonce: got %v, want ErrDecryptFailed", err)
				}

				// Wrong key must fail authentication.
				wrongKey := append([]byte(nil), key...)
				wrongKey[0] ^= 0x55
				if _, err := crypto.DecryptAESGCM(ctx, wrongKey, nonce, ct, tc.aad); !errors.Is(err, crypto.ErrDecryptFailed) {
					t.Fatalf("wrong key: got %v, want ErrDecryptFailed", err)
				}
			})
		}
	}

	// Nonces should be unique across consecutive encryptions.
	key, _ := crypto.GenerateAESKey(ctx)
	_, n1, err := crypto.EncryptAESGCM(ctx, key, []byte("same"), nil)
	if err != nil {
		t.Fatalf("first EncryptAESGCM: %v", err)
	}
	_, n2, err := crypto.EncryptAESGCM(ctx, key, []byte("same"), nil)
	if err != nil {
		t.Fatalf("second EncryptAESGCM: %v", err)
	}
	if bytes.Equal(n1, n2) {
		t.Fatalf("consecutive AES-GCM encryptions reused nonce %x", n1)
	}
}

func TestAESGCMValidationErrors(t *testing.T) {
	ctx := context.Background()
	validKey, _ := crypto.GenerateAESKey(ctx)
	validNonce := make([]byte, 12)

	for _, badLen := range []int{0, 8, 15, 17, 31, 33} {
		badKey := make([]byte, badLen)
		if _, _, err := crypto.EncryptAESGCM(ctx, badKey, []byte("x"), nil); !errors.Is(err, crypto.ErrInvalidKey) {
			t.Errorf("EncryptAESGCM(keyLen=%d): got %v, want ErrInvalidKey", badLen, err)
		}
		if _, err := crypto.DecryptAESGCM(ctx, badKey, validNonce, make([]byte, 32), nil); !errors.Is(err, crypto.ErrInvalidKey) {
			t.Errorf("DecryptAESGCM(keyLen=%d): got %v, want ErrInvalidKey", badLen, err)
		}
	}

	for _, badNonceLen := range []int{0, 11, 13, 16} {
		if _, err := crypto.DecryptAESGCM(ctx, validKey, make([]byte, badNonceLen), make([]byte, 32), nil); !errors.Is(err, crypto.ErrInvalidNonce) {
			t.Errorf("DecryptAESGCM(nonceLen=%d): got %v, want ErrInvalidNonce", badNonceLen, err)
		}
	}

	if _, err := crypto.DecryptAESGCM(ctx, validKey, validNonce, make([]byte, 15), nil); !errors.Is(err, crypto.ErrDecryptFailed) {
		t.Errorf("DecryptAESGCM(short ciphertext): got %v, want ErrDecryptFailed", err)
	}

	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := crypto.EncryptAESGCM(cctx, validKey, []byte("x"), nil); !errors.Is(err, context.Canceled) {
		t.Errorf("EncryptAESGCM cancelled: got %v, want context.Canceled", err)
	}
	if _, err := crypto.DecryptAESGCM(cctx, validKey, validNonce, make([]byte, 32), nil); !errors.Is(err, context.Canceled) {
		t.Errorf("DecryptAESGCM cancelled: got %v, want context.Canceled", err)
	}
}

func TestECDSAP256SignVerifyAndTamperRejection(t *testing.T) {
	ctx := context.Background()

	kp, err := crypto.GenerateECDSAKeyPair(ctx)
	if err != nil {
		t.Fatalf("GenerateECDSAKeyPair: %v", err)
	}
	if len(kp.PublicKey) == 0 || len(kp.PrivateKey) == 0 {
		t.Fatalf("GenerateECDSAKeyPair returned empty keys")
	}

	msg := []byte("signed message for P-256 verification")
	sig, err := crypto.SignECDSA(ctx, kp.PrivateKey, msg)
	if err != nil {
		t.Fatalf("SignECDSA: %v", err)
	}
	if len(sig) != 64 {
		t.Fatalf("ECDSA P-256 signature len: got %d, want 64", len(sig))
	}

	ok, err := crypto.VerifyECDSA(ctx, kp.PublicKey, msg, sig)
	if err != nil {
		t.Fatalf("VerifyECDSA valid: %v", err)
	}
	if !ok {
		t.Fatalf("VerifyECDSA valid: got false, want true")
	}

	// Empty payload should also sign and verify cleanly.
	emptySig, err := crypto.SignECDSA(ctx, kp.PrivateKey, nil)
	if err != nil {
		t.Fatalf("SignECDSA empty: %v", err)
	}
	ok, err = crypto.VerifyECDSA(ctx, kp.PublicKey, nil, emptySig)
	if err != nil || !ok {
		t.Fatalf("VerifyECDSA empty: got (%v, %v), want (true, nil)", ok, err)
	}

	// Tampered data must not verify.
	tamperedMsg := append([]byte(nil), msg...)
	tamperedMsg[0] ^= 0x01
	ok, err = crypto.VerifyECDSA(ctx, kp.PublicKey, tamperedMsg, sig)
	if err != nil || ok {
		t.Fatalf("VerifyECDSA tampered msg: got (%v, %v), want (false, nil)", ok, err)
	}

	// Tampered signature must not verify.
	tamperedSig := append([]byte(nil), sig...)
	tamperedSig[len(tamperedSig)-1] ^= 0xff
	ok, err = crypto.VerifyECDSA(ctx, kp.PublicKey, msg, tamperedSig)
	if err != nil || ok {
		t.Fatalf("VerifyECDSA tampered sig: got (%v, %v), want (false, nil)", ok, err)
	}

	// Wrong signature length must return (false, nil).
	ok, err = crypto.VerifyECDSA(ctx, kp.PublicKey, msg, sig[:63])
	if err != nil || ok {
		t.Fatalf("VerifyECDSA short sig: got (%v, %v), want (false, nil)", ok, err)
	}

	// Verification with another keypair's public key must return (false, nil).
	other, err := crypto.GenerateECDSAKeyPair(ctx)
	if err != nil {
		t.Fatalf("GenerateECDSAKeyPair other: %v", err)
	}
	ok, err = crypto.VerifyECDSA(ctx, other.PublicKey, msg, sig)
	if err != nil || ok {
		t.Fatalf("VerifyECDSA wrong pubkey: got (%v, %v), want (false, nil)", ok, err)
	}

	// Invalid keys must return ErrInvalidKey.
	if _, err := crypto.SignECDSA(ctx, []byte("not-pkcs8"), msg); !errors.Is(err, crypto.ErrInvalidKey) {
		t.Fatalf("SignECDSA invalid key: got %v, want ErrInvalidKey", err)
	}
	if _, err := crypto.VerifyECDSA(ctx, []byte("not-spki"), msg, sig); !errors.Is(err, crypto.ErrInvalidKey) {
		t.Fatalf("VerifyECDSA invalid key: got %v, want ErrInvalidKey", err)
	}

	// Cancelled context must fail with context.Canceled.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := crypto.GenerateECDSAKeyPair(cctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("GenerateECDSAKeyPair cancelled: got %v, want context.Canceled", err)
	}
	if _, err := crypto.SignECDSA(cctx, kp.PrivateKey, msg); !errors.Is(err, context.Canceled) {
		t.Fatalf("SignECDSA cancelled: got %v, want context.Canceled", err)
	}
	if _, err := crypto.VerifyECDSA(cctx, kp.PublicKey, msg, sig); !errors.Is(err, context.Canceled) {
		t.Fatalf("VerifyECDSA cancelled: got %v, want context.Canceled", err)
	}
}

func TestDeriveKeyPBKDF2VectorsAndValidation(t *testing.T) {
	ctx := context.Background()

	// PBKDF2-HMAC-SHA256 test vectors (RFC 6070 inputs with HMAC-SHA256, c=4096).
	vectors := []struct {
		name     string
		password []byte
		salt     []byte
		iters    int
		keyLen   int
		wantHex  string
	}{
		{
			name:     "rfc6070_sha256_c4096_32",
			password: []byte("password"),
			salt:     []byte("salt"),
			iters:    4096,
			keyLen:   32,
			wantHex:  "c5e478d59288c841aa530db6845c4c8d962893a001ce4e11a4963873aa98134a",
		},
		{
			name:     "rfc6070_sha256_long_inputs_40",
			password: []byte("passwordPASSWORDpassword"),
			salt:     []byte("saltSALTsaltSALTsaltSALTsaltSALTsalt"),
			iters:    4096,
			keyLen:   40,
			wantHex:  "348c89dbcbd32b2f32d814b8116e84cf2b17347ebc1800181c4e2a1fb8dd53e1c635518c7dac47e9",
		},
		{
			name:     "rfc6070_sha256_nul_bytes_16",
			password: []byte("pass\x00word"),
			salt:     []byte("sa\x00lt"),
			iters:    4096,
			keyLen:   16,
			wantHex:  "89b69d0516f829893c696226650a8687",
		},
	}

	for _, tc := range vectors {
		t.Run(tc.name, func(t *testing.T) {
			got, err := crypto.DeriveKeyPBKDF2(ctx, tc.password, tc.salt, tc.iters, tc.keyLen)
			if err != nil {
				t.Fatalf("DeriveKeyPBKDF2: %v", err)
			}
			if hex.EncodeToString(got) != tc.wantHex {
				t.Fatalf("DeriveKeyPBKDF2: got %x, want %s", got, tc.wantHex)
			}
		})
	}

	// Reject iterations < 1000 and keyLen <= 0.
	for _, badIters := range []int{-1, 0, 1, 999} {
		if _, err := crypto.DeriveKeyPBKDF2(ctx, []byte("pw"), []byte("salt"), badIters, 32); !errors.Is(err, crypto.ErrInvalidParam) {
			t.Errorf("DeriveKeyPBKDF2(iters=%d): got %v, want ErrInvalidParam", badIters, err)
		}
	}
	for _, badLen := range []int{-16, 0} {
		if _, err := crypto.DeriveKeyPBKDF2(ctx, []byte("pw"), []byte("salt"), 1000, badLen); !errors.Is(err, crypto.ErrInvalidParam) {
			t.Errorf("DeriveKeyPBKDF2(keyLen=%d): got %v, want ErrInvalidParam", badLen, err)
		}
	}

	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := crypto.DeriveKeyPBKDF2(cctx, []byte("pw"), []byte("salt"), 1000, 32); !errors.Is(err, context.Canceled) {
		t.Fatalf("DeriveKeyPBKDF2 cancelled: got %v, want context.Canceled", err)
	}
}

func TestDeriveKeyHKDFRFC5869Vectors(t *testing.T) {
	ctx := context.Background()

	// RFC 5869 Appendix A Test Cases 1, 2, 3 (SHA-256).
	vectors := []struct {
		name    string
		ikmHex  string
		saltHex string
		infoHex string
		keyLen  int
		wantHex string
	}{
		{
			name:    "rfc5869_case1_basic",
			ikmHex:  "0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b",
			saltHex: "000102030405060708090a0b0c",
			infoHex: "f0f1f2f3f4f5f6f7f8f9",
			keyLen:  42,
			wantHex: "3cb25f25faacd57a90434f64d0362f2a2d2d0a90cf1a5a4c5db02d56ecc4c5bf34007208d5b887185865",
		},
		{
			name: "rfc5869_case2_long",
			ikmHex: "000102030405060708090a0b0c0d0e0f" +
				"101112131415161718191a1b1c1d1e1f" +
				"202122232425262728292a2b2c2d2e2f" +
				"303132333435363738393a3b3c3d3e3f" +
				"404142434445464748494a4b4c4d4e4f",
			saltHex: "606162636465666768696a6b6c6d6e6f" +
				"707172737475767778797a7b7c7d7e7f" +
				"808182838485868788898a8b8c8d8e8f" +
				"909192939495969798999a9b9c9d9e9f" +
				"a0a1a2a3a4a5a6a7a8a9aaabacadaeaf",
			infoHex: "b0b1b2b3b4b5b6b7b8b9babbbcbdbebf" +
				"c0c1c2c3c4c5c6c7c8c9cacbcccdcecf" +
				"d0d1d2d3d4d5d6d7d8d9dadbdcdddedf" +
				"e0e1e2e3e4e5e6e7e8e9eaebecedeeef" +
				"f0f1f2f3f4f5f6f7f8f9fafbfcfdfeff",
			keyLen: 82,
			wantHex: "b11e398dc80327a1c8e7f78c596a4934" +
				"4f012eda2d4efad8a050cc4c19afa97c" +
				"59045a99cac7827271cb41c65e590e09" +
				"da3275600c2f09b8367793a9aca3db71" +
				"cc30c58179ec3e87c14c01d5c1f3434f" +
				"1d87",
		},
		{
			name:    "rfc5869_case3_empty_salt_info",
			ikmHex:  "0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b",
			saltHex: "",
			infoHex: "",
			keyLen:  42,
			wantHex: "8da4e775a563c18f715f802a063c5a31b8a11f5c5ee1879ec3454e5f3c738d2d9d201395faa4b61a96c8",
		},
	}

	for _, tc := range vectors {
		t.Run(tc.name, func(t *testing.T) {
			ikm := mustHex(t, tc.ikmHex)
			salt := mustHex(t, tc.saltHex)
			info := mustHex(t, tc.infoHex)
			got, err := crypto.DeriveKeyHKDF(ctx, ikm, salt, info, tc.keyLen)
			if err != nil {
				t.Fatalf("DeriveKeyHKDF: %v", err)
			}
			if hex.EncodeToString(got) != tc.wantHex {
				t.Fatalf("DeriveKeyHKDF: got %x, want %s", got, tc.wantHex)
			}
		})
	}

	// Invalid key lengths.
	for _, badLen := range []int{-1, 0, 255*32 + 1} {
		if _, err := crypto.DeriveKeyHKDF(ctx, []byte("secret"), nil, nil, badLen); !errors.Is(err, crypto.ErrInvalidParam) {
			t.Errorf("DeriveKeyHKDF(keyLen=%d): got %v, want ErrInvalidParam", badLen, err)
		}
	}

	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := crypto.DeriveKeyHKDF(cctx, []byte("secret"), nil, nil, 32); !errors.Is(err, context.Canceled) {
		t.Fatalf("DeriveKeyHKDF cancelled: got %v, want context.Canceled", err)
	}
}
