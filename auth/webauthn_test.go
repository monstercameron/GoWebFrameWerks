//go:build !js || !wasm

package auth

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"testing"
)

// --- Minimal test CBOR encoder for constructing WebAuthn test fixtures ---

func cborAppendHead(dst []byte, major byte, n uint64) []byte {
	maj := major << 5
	switch {
	case n < 24:
		return append(dst, maj|byte(n))
	case n <= 0xff:
		return append(dst, maj|24, byte(n))
	case n <= 0xffff:
		var b [2]byte
		binary.BigEndian.PutUint16(b[:], uint16(n))
		return append(dst, maj|25, b[0], b[1])
	case n <= 0xffffffff:
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], uint32(n))
		return append(dst, maj|26, b[0], b[1], b[2], b[3])
	default:
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], n)
		return append(dst, maj|27, b[0], b[1], b[2], b[3], b[4], b[5], b[6], b[7])
	}
}

func cborInt(v int64) []byte {
	if v >= 0 {
		return cborAppendHead(nil, 0, uint64(v))
	}
	return cborAppendHead(nil, 1, uint64(-1-v))
}

func cborBytes(b []byte) []byte {
	out := cborAppendHead(nil, 2, uint64(len(b)))
	return append(out, b...)
}

func cborText(s string) []byte {
	out := cborAppendHead(nil, 3, uint64(len(s)))
	return append(out, s...)
}

type cborKV struct {
	k []byte
	v []byte
}

func cborMapBytes(kvs ...cborKV) []byte {
	out := cborAppendHead(nil, 5, uint64(len(kvs)))
	for _, kv := range kvs {
		out = append(out, kv.k...)
		out = append(out, kv.v...)
	}
	return out
}

func encodeCOSEEC2(pub *ecdsa.PublicKey) []byte {
	x := make([]byte, 32)
	y := make([]byte, 32)
	pub.X.FillBytes(x)
	pub.Y.FillBytes(y)
	return cborMapBytes(
		cborKV{cborInt(1), cborInt(2)},            // kty: EC2
		cborKV{cborInt(3), cborInt(COSEAlgES256)}, // alg: ES256 (-7)
		cborKV{cborInt(-1), cborInt(1)},           // crv: P-256
		cborKV{cborInt(-2), cborBytes(x)},         // x
		cborKV{cborInt(-3), cborBytes(y)},         // y
	)
}

func encodeCOSERSA(pub *rsa.PublicKey) []byte {
	eBytes := big.NewInt(int64(pub.E)).Bytes()
	return cborMapBytes(
		cborKV{cborInt(1), cborInt(3)},            // kty: RSA
		cborKV{cborInt(3), cborInt(COSEAlgRS256)}, // alg: RS256 (-257)
		cborKV{cborInt(-1), cborBytes(pub.N.Bytes())},
		cborKV{cborInt(-2), cborBytes(eBytes)},
	)
}

func buildAuthData(rpID string, flags byte, signCount uint32, aaguid [16]byte, credID, coseKey, extCBOR []byte) []byte {
	rpHash := sha256.Sum256([]byte(rpID))
	var out []byte
	out = append(out, rpHash[:]...)
	out = append(out, flags)
	var sc [4]byte
	binary.BigEndian.PutUint32(sc[:], signCount)
	out = append(out, sc[:]...)
	if flags&AuthFlagAttestedCredentialData != 0 {
		out = append(out, aaguid[:]...)
		var cl [2]byte
		binary.BigEndian.PutUint16(cl[:], uint16(len(credID)))
		out = append(out, cl[:]...)
		out = append(out, credID...)
		out = append(out, coseKey...)
	}
	if flags&AuthFlagExtensionData != 0 {
		out = append(out, extCBOR...)
	}
	return out
}

func buildAttestationObjectNone(authData []byte) []byte {
	return cborMapBytes(
		cborKV{cborText("fmt"), cborText("none")},
		cborKV{cborText("attStmt"), cborMapBytes()},
		cborKV{cborText("authData"), cborBytes(authData)},
	)
}

func buildAttestationObjectPackedSelf(authData []byte, alg int, sig []byte) []byte {
	attStmt := cborMapBytes(
		cborKV{cborText("alg"), cborInt(int64(alg))},
		cborKV{cborText("sig"), cborBytes(sig)},
	)
	return cborMapBytes(
		cborKV{cborText("fmt"), cborText("packed")},
		cborKV{cborText("attStmt"), attStmt},
		cborKV{cborText("authData"), cborBytes(authData)},
	)
}

func signES256(t *testing.T, priv *ecdsa.PrivateKey, authData, clientDataJSON []byte) []byte {
	t.Helper()
	cdHash := sha256.Sum256(clientDataJSON)
	h := sha256.New()
	_, _ = h.Write(authData)
	_, _ = h.Write(cdHash[:])
	sig, err := ecdsa.SignASN1(rand.Reader, priv, h.Sum(nil))
	if err != nil {
		t.Fatalf("ecdsa.SignASN1: %v", err)
	}
	return sig
}

func signRS256(t *testing.T, priv *rsa.PrivateKey, authData, clientDataJSON []byte) []byte {
	t.Helper()
	cdHash := sha256.Sum256(clientDataJSON)
	h := sha256.New()
	_, _ = h.Write(authData)
	_, _ = h.Write(cdHash[:])
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, h.Sum(nil))
	if err != nil {
		t.Fatalf("rsa.SignPKCS1v15: %v", err)
	}
	return sig
}

func TestWebAuthnRoundTripES256(t *testing.T) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("ecdsa.GenerateKey: %v", err)
	}

	const (
		rpID   = "app.example.com"
		origin = "https://app.example.com"
	)
	credID := []byte("cred-es256-0123456789abcdef")
	aaguid := [16]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	coseKey := encodeCOSEEC2(&priv.PublicKey)

	for _, attFmt := range []string{"none", "packed"} {
		t.Run("attestation_"+attFmt, func(t *testing.T) {
			regChallenge := []byte("reg-challenge-es256-0123456789ab")
			regClientData := makeClientDataJSON(t, map[string]any{
				"type":      WebAuthnTypeCreate,
				"challenge": EncodeBase64URL(regChallenge),
				"origin":    origin,
			})
			extCBOR := cborMapBytes(cborKV{cborText("credProps"), cborMapBytes(cborKV{cborText("rk"), []byte{0xf5}})})
			flags := AuthFlagUserPresent | AuthFlagUserVerified | AuthFlagBackupEligible | AuthFlagAttestedCredentialData | AuthFlagExtensionData
			regAuthData := buildAuthData(rpID, flags, 1, aaguid, credID, coseKey, extCBOR)

			var attObj []byte
			if attFmt == "none" {
				attObj = buildAttestationObjectNone(regAuthData)
			} else {
				sig := signES256(t, priv, regAuthData, regClientData)
				attObj = buildAttestationObjectPackedSelf(regAuthData, COSEAlgES256, sig)
			}

			cred, err := VerifyRegistration(PasskeyVerifyOptions{
				RPID:                    rpID,
				Origin:                  origin,
				Challenge:               regChallenge,
				RequireUserVerification: true,
			}, &PasskeyAttestation{
				ID:                EncodeBase64URL(credID),
				RawID:             credID,
				ClientDataJSON:    regClientData,
				AttestationObject: attObj,
			})
			if err != nil {
				t.Fatalf("VerifyRegistration(%s): %v", attFmt, err)
			}
			if !bytes.Equal(cred.CredentialID, credID) {
				t.Fatalf("CredentialID mismatch")
			}
			if cred.Algorithm != COSEAlgES256 || cred.SignCount != 1 || cred.AAGUID != aaguid {
				t.Fatalf("unexpected credential metadata: alg=%d sc=%d aaguid=%x", cred.Algorithm, cred.SignCount, cred.AAGUID)
			}
			if !cred.UserPresent || !cred.UserVerified || !cred.BackupEligible || cred.AttestationFmt != attFmt {
				t.Fatalf("unexpected credential flags/fmt: %+v", cred)
			}

			// Simulate database persistence via JSON round-trip (CryptoPublicKey is json:"-").
			persistedJSON, err := json.Marshal(cred)
			if err != nil {
				t.Fatalf("json.Marshal cred: %v", err)
			}
			var reloaded VerifiedCredential
			if err := json.Unmarshal(persistedJSON, &reloaded); err != nil {
				t.Fatalf("json.Unmarshal cred: %v", err)
			}
			if reloaded.CryptoPublicKey != nil {
				t.Fatalf("expected CryptoPublicKey to be nil after JSON reload")
			}

			// Valid assertion with advancing signCount (1 -> 2).
			authChallenge := []byte("auth-challenge-es256-9876543210x")
			authClientData := makeClientDataJSON(t, map[string]any{
				"type":      WebAuthnTypeGet,
				"challenge": EncodeBase64URL(authChallenge),
				"origin":    origin,
			})
			assertAuthData := buildAuthData(rpID, AuthFlagUserPresent|AuthFlagUserVerified, 2, [16]byte{}, nil, nil, nil)
			sig := signES256(t, priv, assertAuthData, authClientData)

			verified, err := VerifyAssertion(PasskeyVerifyOptions{
				RPID:                    rpID,
				Origin:                  origin,
				Challenge:               authChallenge,
				RequireUserVerification: true,
			}, &reloaded, &PasskeyAssertion{
				ID:                EncodeBase64URL(credID),
				RawID:             credID,
				ClientDataJSON:    authClientData,
				AuthenticatorData: assertAuthData,
				Signature:         sig,
				UserHandle:        []byte("user-1"),
			})
			if err != nil {
				t.Fatalf("VerifyAssertion: %v", err)
			}
			if verified.SignCount != 2 || !verified.UserPresent || !verified.UserVerified || string(verified.UserHandle) != "user-1" {
				t.Fatalf("unexpected verified assertion: %+v", verified)
			}
		})
	}
}

func TestWebAuthnRoundTripRS256(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}

	const (
		rpID   = "rsa.example.com"
		origin = "https://rsa.example.com"
	)
	credID := []byte("cred-rs256-abcdef0123456789")
	coseKey := encodeCOSERSA(&priv.PublicKey)

	regChallenge := []byte("reg-challenge-rs256-0123456789ab")
	regClientData := makeClientDataJSON(t, map[string]any{
		"type":      WebAuthnTypeCreate,
		"challenge": EncodeBase64URL(regChallenge),
		"origin":    origin,
	})
	regAuthData := buildAuthData(rpID, AuthFlagUserPresent|AuthFlagAttestedCredentialData, 0, [16]byte{}, credID, coseKey, nil)
	regSig := signRS256(t, priv, regAuthData, regClientData)
	attObj := buildAttestationObjectPackedSelf(regAuthData, COSEAlgRS256, regSig)

	cred, err := VerifyRegistration(PasskeyVerifyOptions{
		RPID:      rpID,
		Origin:    origin,
		Challenge: regChallenge,
	}, &PasskeyAttestation{
		ID:                EncodeBase64URL(credID),
		RawID:             credID,
		ClientDataJSON:    regClientData,
		AttestationObject: attObj,
	})
	if err != nil {
		t.Fatalf("VerifyRegistration RS256: %v", err)
	}
	if cred.Algorithm != COSEAlgRS256 {
		t.Fatalf("expected COSEAlgRS256, got %d", cred.Algorithm)
	}

	// Verify assertion using both PKIX-backed and COSE-only stored credential.
	authChallenge := []byte("auth-challenge-rs256-0123456789x")
	authClientData := makeClientDataJSON(t, map[string]any{
		"type":      WebAuthnTypeGet,
		"challenge": EncodeBase64URL(authChallenge),
		"origin":    origin,
	})
	assertAuthData := buildAuthData(rpID, AuthFlagUserPresent, 1, [16]byte{}, nil, nil, nil)
	sig := signRS256(t, priv, assertAuthData, authClientData)

	assertResp := &PasskeyAssertion{
		ID:                EncodeBase64URL(credID),
		RawID:             credID,
		ClientDataJSON:    authClientData,
		AuthenticatorData: assertAuthData,
		Signature:         sig,
	}

	// Using in-memory credential.
	if _, err := VerifyAssertion(PasskeyVerifyOptions{
		RPID:      rpID,
		Origin:    origin,
		Challenge: authChallenge,
	}, cred, assertResp); err != nil {
		t.Fatalf("VerifyAssertion RS256 (in-memory): %v", err)
	}

	// Using COSE-only stored credential (PublicKey and CryptoPublicKey cleared).
	coseOnlyCred := &VerifiedCredential{
		CredentialID:  cred.CredentialID,
		PublicKeyCOSE: cred.PublicKeyCOSE,
		SignCount:     0,
	}
	if _, err := VerifyAssertion(PasskeyVerifyOptions{
		RPID:      rpID,
		Origin:    origin,
		Challenge: authChallenge,
	}, coseOnlyCred, assertResp); err != nil {
		t.Fatalf("VerifyAssertion RS256 (COSE-only): %v", err)
	}
}

func TestWebAuthnSecurityFailures(t *testing.T) {
	ecPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("ecdsa.GenerateKey: %v", err)
	}
	otherECPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("ecdsa.GenerateKey other: %v", err)
	}
	rsaPriv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}

	const (
		rpID   = "secure.example.com"
		origin = "https://secure.example.com"
	)
	credID := []byte("cred-sec-12345678")
	ecCOSE := encodeCOSEEC2(&ecPriv.PublicKey)
	rsaCOSE := encodeCOSERSA(&rsaPriv.PublicKey)

	// Register valid ES256 and RS256 credentials.
	regCh := []byte("reg-sec-challenge-0123456789abcd")
	regCD := makeClientDataJSON(t, map[string]any{
		"type":      WebAuthnTypeCreate,
		"challenge": EncodeBase64URL(regCh),
		"origin":    origin,
	})
	ecCred, err := VerifyRegistration(PasskeyVerifyOptions{RPID: rpID, Origin: origin, Challenge: regCh}, &PasskeyAttestation{
		ClientDataJSON:    regCD,
		AttestationObject: buildAttestationObjectNone(buildAuthData(rpID, AuthFlagUserPresent|AuthFlagAttestedCredentialData, 5, [16]byte{}, credID, ecCOSE, nil)),
	})
	if err != nil {
		t.Fatalf("setup ecCred: %v", err)
	}
	rsaCred, err := VerifyRegistration(PasskeyVerifyOptions{RPID: rpID, Origin: origin, Challenge: regCh}, &PasskeyAttestation{
		ClientDataJSON:    regCD,
		AttestationObject: buildAttestationObjectNone(buildAuthData(rpID, AuthFlagUserPresent|AuthFlagAttestedCredentialData, 0, [16]byte{}, credID, rsaCOSE, nil)),
	})
	if err != nil {
		t.Fatalf("setup rsaCred: %v", err)
	}

	authCh := []byte("auth-sec-challenge-0123456789abc")
	authCD := makeClientDataJSON(t, map[string]any{
		"type":      WebAuthnTypeGet,
		"challenge": EncodeBase64URL(authCh),
		"origin":    origin,
	})

	t.Run("tampered ES256 signature fails", func(t *testing.T) {
		ad := buildAuthData(rpID, AuthFlagUserPresent, 6, [16]byte{}, nil, nil, nil)
		sig := signES256(t, ecPriv, ad, authCD)
		sig[len(sig)-1] ^= 0xff
		_, err := VerifyAssertion(PasskeyVerifyOptions{RPID: rpID, Origin: origin, Challenge: authCh}, ecCred, &PasskeyAssertion{
			ClientDataJSON:    authCD,
			AuthenticatorData: ad,
			Signature:         sig,
		})
		if !errors.Is(err, ErrPasskeySignatureInvalid) {
			t.Fatalf("expected ErrPasskeySignatureInvalid, got %v", err)
		}

		// Signed with wrong keypair.
		wrongSig := signES256(t, otherECPriv, ad, authCD)
		_, err = VerifyAssertion(PasskeyVerifyOptions{RPID: rpID, Origin: origin, Challenge: authCh}, ecCred, &PasskeyAssertion{
			ClientDataJSON:    authCD,
			AuthenticatorData: ad,
			Signature:         wrongSig,
		})
		if !errors.Is(err, ErrPasskeySignatureInvalid) {
			t.Fatalf("expected ErrPasskeySignatureInvalid for wrong key, got %v", err)
		}
	})

	t.Run("tampered RS256 signature fails", func(t *testing.T) {
		ad := buildAuthData(rpID, AuthFlagUserPresent, 1, [16]byte{}, nil, nil, nil)
		sig := signRS256(t, rsaPriv, ad, authCD)
		sig[0] ^= 0x01
		_, err := VerifyAssertion(PasskeyVerifyOptions{RPID: rpID, Origin: origin, Challenge: authCh}, rsaCred, &PasskeyAssertion{
			ClientDataJSON:    authCD,
			AuthenticatorData: ad,
			Signature:         sig,
		})
		if !errors.Is(err, ErrPasskeySignatureInvalid) {
			t.Fatalf("expected ErrPasskeySignatureInvalid for tampered RS256, got %v", err)
		}
	})

	t.Run("tampered packed self-attestation signature fails", func(t *testing.T) {
		ad := buildAuthData(rpID, AuthFlagUserPresent|AuthFlagAttestedCredentialData, 0, [16]byte{}, credID, ecCOSE, nil)
		sig := signES256(t, ecPriv, ad, regCD)
		sig[len(sig)-1] ^= 0x55
		_, err := VerifyRegistration(PasskeyVerifyOptions{RPID: rpID, Origin: origin, Challenge: regCh}, &PasskeyAttestation{
			ClientDataJSON:    regCD,
			AttestationObject: buildAttestationObjectPackedSelf(ad, COSEAlgES256, sig),
		})
		if !errors.Is(err, ErrPasskeySignatureInvalid) {
			t.Fatalf("expected ErrPasskeySignatureInvalid for tampered packed self-attestation, got %v", err)
		}
	})

	t.Run("wrong rpIdHash fails on registration and assertion", func(t *testing.T) {
		badRegAD := buildAuthData("evil.example.com", AuthFlagUserPresent|AuthFlagAttestedCredentialData, 0, [16]byte{}, credID, ecCOSE, nil)
		_, err := VerifyRegistration(PasskeyVerifyOptions{RPID: rpID, Origin: origin, Challenge: regCh}, &PasskeyAttestation{
			ClientDataJSON:    regCD,
			AttestationObject: buildAttestationObjectNone(badRegAD),
		})
		if !errors.Is(err, ErrPasskeyRPIDMismatch) {
			t.Fatalf("registration wrong rpIdHash: expected ErrPasskeyRPIDMismatch, got %v", err)
		}

		badAuthAD := buildAuthData("evil.example.com", AuthFlagUserPresent, 6, [16]byte{}, nil, nil, nil)
		sig := signES256(t, ecPriv, badAuthAD, authCD)
		_, err = VerifyAssertion(PasskeyVerifyOptions{RPID: rpID, Origin: origin, Challenge: authCh}, ecCred, &PasskeyAssertion{
			ClientDataJSON:    authCD,
			AuthenticatorData: badAuthAD,
			Signature:         sig,
		})
		if !errors.Is(err, ErrPasskeyRPIDMismatch) {
			t.Fatalf("assertion wrong rpIdHash: expected ErrPasskeyRPIDMismatch, got %v", err)
		}
	})

	t.Run("missing UP or required UV flag fails", func(t *testing.T) {
		// Registration missing UP.
		noUPReg := buildAuthData(rpID, AuthFlagAttestedCredentialData, 0, [16]byte{}, credID, ecCOSE, nil)
		if _, err := VerifyRegistration(PasskeyVerifyOptions{RPID: rpID, Origin: origin, Challenge: regCh}, &PasskeyAttestation{
			ClientDataJSON:    regCD,
			AttestationObject: buildAttestationObjectNone(noUPReg),
		}); !errors.Is(err, ErrPasskeyUserNotPresent) {
			t.Fatalf("registration missing UP: expected ErrPasskeyUserNotPresent, got %v", err)
		}

		// Registration missing UV when required.
		noUVReg := buildAuthData(rpID, AuthFlagUserPresent|AuthFlagAttestedCredentialData, 0, [16]byte{}, credID, ecCOSE, nil)
		if _, err := VerifyRegistration(PasskeyVerifyOptions{RPID: rpID, Origin: origin, Challenge: regCh, RequireUserVerification: true}, &PasskeyAttestation{
			ClientDataJSON:    regCD,
			AttestationObject: buildAttestationObjectNone(noUVReg),
		}); !errors.Is(err, ErrPasskeyUserNotVerified) {
			t.Fatalf("registration missing UV: expected ErrPasskeyUserNotVerified, got %v", err)
		}

		// Assertion missing UP.
		noUPAuth := buildAuthData(rpID, 0x00, 6, [16]byte{}, nil, nil, nil)
		sigNoUP := signES256(t, ecPriv, noUPAuth, authCD)
		if _, err := VerifyAssertion(PasskeyVerifyOptions{RPID: rpID, Origin: origin, Challenge: authCh}, ecCred, &PasskeyAssertion{
			ClientDataJSON:    authCD,
			AuthenticatorData: noUPAuth,
			Signature:         sigNoUP,
		}); !errors.Is(err, ErrPasskeyUserNotPresent) {
			t.Fatalf("assertion missing UP: expected ErrPasskeyUserNotPresent, got %v", err)
		}

		// Assertion missing UV when required.
		noUVAuth := buildAuthData(rpID, AuthFlagUserPresent, 6, [16]byte{}, nil, nil, nil)
		sigNoUV := signES256(t, ecPriv, noUVAuth, authCD)
		if _, err := VerifyAssertion(PasskeyVerifyOptions{RPID: rpID, Origin: origin, Challenge: authCh, RequireUserVerification: true}, ecCred, &PasskeyAssertion{
			ClientDataJSON:    authCD,
			AuthenticatorData: noUVAuth,
			Signature:         sigNoUV,
		}); !errors.Is(err, ErrPasskeyUserNotVerified) {
			t.Fatalf("assertion missing UV: expected ErrPasskeyUserNotVerified, got %v", err)
		}
	})

	t.Run("signCount replay and rollback detection", func(t *testing.T) {
		// ecCred has stored SignCount == 5.
		for _, badCount := range []uint32{5, 4, 0} {
			ad := buildAuthData(rpID, AuthFlagUserPresent, badCount, [16]byte{}, nil, nil, nil)
			sig := signES256(t, ecPriv, ad, authCD)
			_, err := VerifyAssertion(PasskeyVerifyOptions{RPID: rpID, Origin: origin, Challenge: authCh}, ecCred, &PasskeyAssertion{
				ClientDataJSON:    authCD,
				AuthenticatorData: ad,
				Signature:         sig,
			})
			if !errors.Is(err, ErrPasskeySignCountRollback) {
				t.Fatalf("signCount=%d vs stored=5: expected ErrPasskeySignCountRollback, got %v", badCount, err)
			}
		}

		// Counterless authenticator (stored 0 -> assertion 0) is allowed per WebAuthn spec.
		adZero := buildAuthData(rpID, AuthFlagUserPresent, 0, [16]byte{}, nil, nil, nil)
		sigZero := signRS256(t, rsaPriv, adZero, authCD)
		if _, err := VerifyAssertion(PasskeyVerifyOptions{RPID: rpID, Origin: origin, Challenge: authCh}, rsaCred, &PasskeyAssertion{
			ClientDataJSON:    authCD,
			AuthenticatorData: adZero,
			Signature:         sigZero,
		}); err != nil {
			t.Fatalf("expected 0->0 counterless assertion to succeed, got %v", err)
		}
	})
}

func TestWebAuthnMalformedAndDeeplyNestedCBOR(t *testing.T) {
	const (
		rpID   = "cbor.example.com"
		origin = "https://cbor.example.com"
	)
	ch := []byte("cbor-challenge-0123456789abcdef0")
	cd := makeClientDataJSON(t, map[string]any{
		"type":      WebAuthnTypeCreate,
		"challenge": EncodeBase64URL(ch),
		"origin":    origin,
	})

	// Deeply nested CBOR arrays (depth 128 > maxCBORDepth=16).
	deepArray := bytes.Repeat([]byte{0x81}, 128)
	deepArray = append(deepArray, 0x00)

	// Deeply nested CBOR maps (depth 64).
	var deepMap []byte
	for i := 0; i < 64; i++ {
		deepMap = append(deepMap, 0xa1, 0x01) // map(1) { 1: ... }
	}
	deepMap = append(deepMap, 0x00)

	// Huge declared byte-string length (0xffffffffffffffff) to verify no panic/OOM.
	hugeLen := []byte{0x5b, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x01}

	// Huge declared array length.
	hugeArr := []byte{0x9b, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00}

	// Indefinite-length map / array / byte string.
	indefMap := []byte{0xbf, 0xff}
	indefArr := []byte{0x9f, 0xff}
	indefBytes := []byte{0x5f, 0xff}

	// Unhashable map key (byte string as map key) -> must NOT panic!
	unhashableKeyMap := cborMapBytes(cborKV{cborBytes([]byte{1, 2, 3}), cborText("val")})

	// Duplicate map keys -> must be rejected.
	dupKeyMap := cborMapBytes(
		cborKV{cborText("fmt"), cborText("none")},
		cborKV{cborText("fmt"), cborText("packed")},
	)

	// Invalid UTF-8 text string.
	badUTF8 := []byte{0x62, 0xff, 0xfe}

	// Oversized input (> 64 KiB).
	oversized := bytes.Repeat([]byte{0xa0}, maxCBORInputBytes+10)

	cases := []struct {
		name string
		raw  []byte
	}{
		{"deeply nested array", deepArray},
		{"deeply nested map", deepMap},
		{"huge byte-string length", hugeLen},
		{"huge array length", hugeArr},
		{"indefinite map", indefMap},
		{"indefinite array", indefArr},
		{"indefinite bytes", indefBytes},
		{"unhashable byte-string map key", unhashableKeyMap},
		{"duplicate map keys", dupKeyMap},
		{"invalid utf8", badUTF8},
		{"truncated byte string", []byte{0x45, 0x01, 0x02}},
		{"trailing garbage after map", append(cborMapBytes(), 0x00)},
		{"oversized input", oversized},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := VerifyRegistration(PasskeyVerifyOptions{
				RPID:      rpID,
				Origin:    origin,
				Challenge: ch,
			}, &PasskeyAttestation{
				ClientDataJSON:    cd,
				AttestationObject: tc.raw,
			})
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}

	// Off-curve P-256 point rejected.
	offCurveCOSE := cborMapBytes(
		cborKV{cborInt(1), cborInt(2)},
		cborKV{cborInt(3), cborInt(COSEAlgES256)},
		cborKV{cborInt(-1), cborInt(1)},
		cborKV{cborInt(-2), cborBytes(bytes.Repeat([]byte{0x01}, 32))},
		cborKV{cborInt(-3), cborBytes(bytes.Repeat([]byte{0x02}, 32))},
	)
	offCurveAD := buildAuthData(rpID, AuthFlagUserPresent|AuthFlagAttestedCredentialData, 0, [16]byte{}, []byte("id"), offCurveCOSE, nil)
	if _, err := VerifyRegistration(PasskeyVerifyOptions{RPID: rpID, Origin: origin, Challenge: ch}, &PasskeyAttestation{
		ClientDataJSON:    cd,
		AttestationObject: buildAttestationObjectNone(offCurveAD),
	}); !errors.Is(err, ErrPasskeyInvalid) {
		t.Fatalf("off-curve P-256 key: expected ErrPasskeyInvalid, got %v", err)
	}

	// Undersized RSA key (1024-bit) rejected.
	smallRSA, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatalf("rsa.GenerateKey(1024): %v", err)
	}
	smallRSACOSE := encodeCOSERSA(&smallRSA.PublicKey)
	smallRSAAD := buildAuthData(rpID, AuthFlagUserPresent|AuthFlagAttestedCredentialData, 0, [16]byte{}, []byte("id"), smallRSACOSE, nil)
	if _, err := VerifyRegistration(PasskeyVerifyOptions{RPID: rpID, Origin: origin, Challenge: ch}, &PasskeyAttestation{
		ClientDataJSON:    cd,
		AttestationObject: buildAttestationObjectNone(smallRSAAD),
	}); !errors.Is(err, ErrPasskeyInvalid) {
		t.Fatalf("1024-bit RSA key: expected ErrPasskeyInvalid, got %v", err)
	}

	// Unsupported COSE algorithm rejected.
	ed25519COSE := cborMapBytes(
		cborKV{cborInt(1), cborInt(1)},  // OKP
		cborKV{cborInt(3), cborInt(-8)}, // EdDSA
	)
	edAD := buildAuthData(rpID, AuthFlagUserPresent|AuthFlagAttestedCredentialData, 0, [16]byte{}, []byte("id"), ed25519COSE, nil)
	if _, err := VerifyRegistration(PasskeyVerifyOptions{RPID: rpID, Origin: origin, Challenge: ch}, &PasskeyAttestation{
		ClientDataJSON:    cd,
		AttestationObject: buildAttestationObjectNone(edAD),
	}); !errors.Is(err, ErrPasskeyUnsupportedAlg) {
		t.Fatalf("unsupported COSE alg: expected ErrPasskeyUnsupportedAlg, got %v", err)
	}

	// Packed attestation with x5c enterprise chain rejected with ErrPasskeyUnsupportedAlg.
	ecPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("ecdsa.GenerateKey: %v", err)
	}
	validAD := buildAuthData(rpID, AuthFlagUserPresent|AuthFlagAttestedCredentialData, 0, [16]byte{}, []byte("id"), encodeCOSEEC2(&ecPriv.PublicKey), nil)
	x5cAtt := cborMapBytes(
		cborKV{cborText("fmt"), cborText("packed")},
		cborKV{cborText("authData"), cborBytes(validAD)},
		cborKV{cborText("attStmt"), cborMapBytes(
			cborKV{cborText("alg"), cborInt(COSEAlgES256)},
			cborKV{cborText("sig"), cborBytes([]byte("sig"))},
			cborKV{cborText("x5c"), append(cborAppendHead(nil, 4, 1), cborBytes([]byte("cert"))...)},
		)},
	)
	if _, err := VerifyRegistration(PasskeyVerifyOptions{RPID: rpID, Origin: origin, Challenge: ch}, &PasskeyAttestation{
		ClientDataJSON:    cd,
		AttestationObject: x5cAtt,
	}); !errors.Is(err, ErrPasskeyUnsupportedAlg) {
		t.Fatalf("packed x5c: expected ErrPasskeyUnsupportedAlg, got %v", err)
	}

	// Missing AT flag on registration rejected.
	noAT := buildAuthData(rpID, AuthFlagUserPresent, 0, [16]byte{}, nil, nil, nil)
	if _, err := VerifyRegistration(PasskeyVerifyOptions{RPID: rpID, Origin: origin, Challenge: ch}, &PasskeyAttestation{
		ClientDataJSON:    cd,
		AttestationObject: buildAttestationObjectNone(noAT),
	}); !errors.Is(err, ErrPasskeyInvalid) {
		t.Fatalf("missing AT flag: expected ErrPasskeyInvalid, got %v", err)
	}

	// Mismatched RawID / ID on registration rejected.
	if _, err := VerifyRegistration(PasskeyVerifyOptions{RPID: rpID, Origin: origin, Challenge: ch}, &PasskeyAttestation{
		RawID:             []byte("wrong-id"),
		ClientDataJSON:    cd,
		AttestationObject: buildAttestationObjectNone(validAD),
	}); !errors.Is(err, ErrPasskeyInvalid) {
		t.Fatalf("mismatched RawID: expected ErrPasskeyInvalid, got %v", err)
	}

	// ParseAuthenticatorData edge cases: too short, trailing bytes, invalid ED.
	if _, err := ParseAuthenticatorData(make([]byte, 36)); !errors.Is(err, ErrPasskeyInvalid) {
		t.Fatalf("short authData: expected ErrPasskeyInvalid, got %v", err)
	}
	if _, err := ParseAuthenticatorData(append(buildAuthData(rpID, AuthFlagUserPresent, 0, [16]byte{}, nil, nil, nil), 0xaa)); !errors.Is(err, ErrPasskeyInvalid) {
		t.Fatalf("trailing bytes without ED: expected ErrPasskeyInvalid, got %v", err)
	}
	if _, err := ParseAuthenticatorData(buildAuthData(rpID, AuthFlagUserPresent|AuthFlagExtensionData, 0, [16]byte{}, nil, nil, cborText("not-a-map"))); !errors.Is(err, ErrPasskeyMalformedCBOR) {
		t.Fatalf("non-map ED: expected ErrPasskeyMalformedCBOR, got %v", err)
	}

	// Verify CBOR decoder handles arrays, booleans, null, tags, floats, and 32/64-bit uints cleanly.
	mixedCBOR := cborMapBytes(
		cborKV{cborText("arr"), append(cborAppendHead(nil, 4, 4), 0xf4, 0xf5, 0xf6, 0xf7)},
		cborKV{cborText("tag"), append(cborAppendHead(nil, 6, 1), cborInt(100000)...)},
		cborKV{cborText("big"), cborAppendHead(nil, 0, 1<<40)},
		cborKV{cborText("f32"), []byte{0xfa, 0x3f, 0x80, 0x00, 0x00}},
		cborKV{cborText("f64"), []byte{0xfb, 0x3f, 0xf0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00}},
	)
	if _, rest, err := decodeCBORItem(mixedCBOR); err != nil || len(rest) != 0 {
		t.Fatalf("decodeCBORItem mixed types failed: rest=%d err=%v", len(rest), err)
	}
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("hex.DecodeString(%q): %v", s, err)
	}
	return b
}

// TestWebAuthnPublishedSpecVectors verifies deterministic W3C WebAuthn Level 2,
// FIDO2, and RFC 8152 (COSE_Key) wire-format test vectors without runtime RNG.
func TestWebAuthnPublishedSpecVectors(t *testing.T) {
	const (
		rpID   = "example.com"
		origin = "https://example.com"
	)

	// Official SHA-256("example.com") digest (32 bytes).
	const rpIDHashHex = "a379a6f6eeafb9a55e378c118034e2751e682fab9f2d30ab13d2125586ce1947"

	// RFC 8152 Appendix C.7.1 P-256 public key encoded in deterministic COSE_Key
	// CBOR map key order: { 1: 2 (EC2), 3: -7 (ES256), -1: 1 (P-256), -2: x, -3: y }.
	const coseEC2RFC8152Hex = "a5" +
		"0102" + // 1 (kty): 2 (EC2)
		"0326" + // 3 (alg): -7 (ES256)
		"2001" + // -1 (crv): 1 (P-256)
		"215820bac5b11cad8f99f9c72b05cf4b9e26d244dc189f745228255a219a86d6a09eff" + // -2 (x)
		"22582020138bf82dc1b6d562be0fa54ab7804a3a64b6d72ccfed6b6fb6ed28bbfc117e" // -3 (y)

	// Deterministic 2048-bit RSA public key in RFC 8152 COSE_Key CBOR map key
	// order: { 1: 3 (RSA), 3: -257 (RS256), -1: n (256 bytes), -2: e (65537) }.
	const coseRSARFC8152Hex = "a4" +
		"0103" + // 1 (kty): 3 (RSA)
		"03390100" + // 3 (alg): -257 (RS256)
		"20590100" + // -1 (n): 256-byte modulus
		"bc055d6aaa252059315891ab69f5bc7061a0d21383cf7f231a68c98915bec1b2" +
		"df63f7053490509a45307cf00675d8168877e0afae50f0640e49f97f24d24c48" +
		"838b5dc68a9b8222a788a5d5bc3a3c48f821ef986dc6592c0469be77b283914e" +
		"75132043ec9aa24d5cbaa3a575ff298e143af5cfeebcc23c8dbef2dd8398cd06" +
		"d74ac94fc648697a4c600d2b2be02246fd3ec10f829c0c8b1b4fe916787bc7ad" +
		"984d8d63b359e9d3539f51f83dd7a5a44c99baa5665d9237e7515886c155e7ec" +
		"38018d8bd5524994f82cdf5dd9f8c91499664fe465266fd7aa2f07967063f33c" +
		"573a99feb751a18801d38825628c2aac64c47c6d00b4a5eec685febf5f957291" +
		"2143010001" // -2 (e): 0x010001 (65537)

	const (
		aaguidHex    = "f8a011f38c0a4d15800617111f9edc7d"
		credIDHex    = "30313233343536373839616263646566"
		extCBORHex   = "a1696372656450726f7073a162726bf5" // {"credProps": {"rk": true}}
		challengeHex = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"
		challengeB64 = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8"
	)

	// Exact 37-byte assertion authenticatorData:
	//   32B rpIdHash("example.com") || 1B flags (0x1d = UP|UV|BE|BS) || 4B big-endian signCount (298)
	const assertAuthDataHex = rpIDHashHex + "1d" + "0000012a"

	// Full registration authenticatorData (ES256 + extensions):
	//   32B rpIdHash || 1B flags (0xdd = UP|UV|BE|AT|ED) || 4B signCount (1)
	//   || 16B AAGUID || 2B big-endian credIDLen (0x0010) || 16B credID
	//   || COSE_Key (EC2 P-256) || CBOR extensions
	const ecRegAuthDataHex = rpIDHashHex + "dd" + "00000001" + aaguidHex + "0010" + credIDHex + coseEC2RFC8152Hex + extCBORHex

	// Full registration authenticatorData (RS256, no extensions):
	//   32B rpIdHash || 1B flags (0x45 = UP|UV|AT) || 4B signCount (10)
	//   || 16B AAGUID || 2B big-endian credIDLen (0x0010) || 16B credID
	//   || COSE_Key (RSA-2048)
	const rsaRegAuthDataHex = rpIDHashHex + "45" + "0000000a" + aaguidHex + "0010" + credIDHex + coseRSARFC8152Hex

	// Real browser-shaped clientDataJSON payloads (with crossOrigin: false,
	// tokenBinding, Chromium's other_keys_can_be_added_here, and whitespace).
	regClientData := []byte(`{"type": "webauthn.create", "challenge": "` + challengeB64 + `", "origin": "https://example.com", "crossOrigin": false, "tokenBinding": {"status": "supported"}, "other_keys_can_be_added_here": "do not compare clientDataJSON against a template"}`)
	authClientData := []byte(`{ "type": "webauthn.get", "challenge": "` + challengeB64 + `", "origin": "https://example.com", "crossOrigin": false, "tokenBinding": { "status": "present", "id": "abc" } }`)

	// Precomputed deterministic signatures over authData || SHA-256(clientDataJSON).
	const (
		ecRegSigHex   = "3046022100eade1ca51e359e65e57cd1c26547f1880f6c09b377ea2fd7372ef6c74f3ac3ff022100fa9db37a426e5b58647610dccb8c5e610899d2ddd4f8e6cd3bbee14598a8b2d6"
		ecAuthSigHex  = "3045022100e0a8f75b86f0ea717b91110fd974a24f828bcb0d14072cfafed9fc5afdf00bd902205de67142c7af6872d4e6a97d5a55d9f9bcd08cce58f1b98c0c0de291283e612b"
		rsaRegSigHex  = "271f4688e043bcc3d38e75d391e1ad9366443644c669919b713bdba09253e0d65a284586195bbc1fc6c91f34558b14417cd651748ac35e69ac92dce90fd6b8c4f1730aabf4709738ca324bbb114e8b99013eb75f074d2fe8e493cf010c08e72393f2eccbe274ea7559e762321e0735d244bff1c19dd64f8298221277d2bde7916c84fa2aa16635d8082496ddf1bf10faa0671c337fdc93cdc962eec68c9a568e5eff3f8aa8488c863e07482cb17cfca482bb290f62bfef79b670d7bb98ebfe5720aa7d1b45bbd4207c4dbe5a225405728d39f50bb22158f5069422c3e330343a48e0873ac256135eb97ecbaf01d2098500437492a7d2341d6c16a39daba9e458"
		rsaAuthSigHex = "45a2554791ba84e88608a435abf2e587e060b931368415f0a2b1a5d1f478ced7e4decf258c5498d8c75bfe2a01407889f50fce5a65e6aebc8ee76cf160617e56456141681711c7cebe7632b4e29c7ad553313e186b7c206d2f0f81fece7512e9815b60db101dff30c60f58d3b9944f79e08e04c796749660297512bcdf1120711de1ace10ba6d653ae00c218bc02af6b91444045b00d5fb8dcfb1ff1e31d261bbe7904f486a4674b627c15f02f4a1345a31957f1f71abdb74586cc8004a730b7824f3be519e626bf546060cb3686f937def88d5088374d7c83918bf433c5d8611d250fe1006d55de7865043a1e2f74124e4a9d602096eec4bbe50e77eb35f43b"
	)

	challenge := mustHex(t, challengeHex)
	credID := mustHex(t, credIDHex)
	aaguid := mustHex(t, aaguidHex)
	rpHash := mustHex(t, rpIDHashHex)
	coseEC2 := mustHex(t, coseEC2RFC8152Hex)
	coseRSA := mustHex(t, coseRSARFC8152Hex)
	extCBOR := mustHex(t, extCBORHex)
	assertAD := mustHex(t, assertAuthDataHex)
	ecRegAD := mustHex(t, ecRegAuthDataHex)
	rsaRegAD := mustHex(t, rsaRegAuthDataHex)

	t.Run("37-byte assertion authenticatorData layout", func(t *testing.T) {
		if len(assertAD) != 37 {
			t.Fatalf("expected 37-byte assertion authData, got %d", len(assertAD))
		}
		ad, err := ParseAuthenticatorData(assertAD)
		if err != nil {
			t.Fatalf("ParseAuthenticatorData(37B): %v", err)
		}
		if !bytes.Equal(ad.RPIDHash[:], rpHash) {
			t.Fatalf("rpIdHash mismatch: got %x want %x", ad.RPIDHash, rpHash)
		}
		if ad.Flags != 0x1d || !ad.UserPresent() || !ad.UserVerified() || !ad.BackupEligible() || !ad.BackupState() {
			t.Fatalf("unexpected flags 0x%02x (UP=%v UV=%v BE=%v BS=%v)", ad.Flags, ad.UserPresent(), ad.UserVerified(), ad.BackupEligible(), ad.BackupState())
		}
		if ad.HasAttestedCredentialData() || ad.HasExtensionData() {
			t.Fatalf("expected AT=false ED=false for 37-byte assertion authData")
		}
		if ad.SignCount != 298 {
			t.Fatalf("SignCount = %d, want 298 (0x0000012a)", ad.SignCount)
		}
	})

	t.Run("RFC 8152 COSE_Key EC2 P-256 and RSA parsing", func(t *testing.T) {
		ecVal, rest, err := decodeCBORItem(coseEC2)
		if err != nil || len(rest) != 0 {
			t.Fatalf("decodeCBORItem(coseEC2): rest=%d err=%v", len(rest), err)
		}
		ecPub, ecAlg, err := parseCOSEPublicKey(ecVal)
		if err != nil || ecAlg != COSEAlgES256 {
			t.Fatalf("parseCOSEPublicKey(EC2): alg=%d err=%v", ecAlg, err)
		}
		ecKey, ok := ecPub.(*ecdsa.PublicKey)
		if !ok || ecKey.Curve != elliptic.P256() {
			t.Fatalf("expected *ecdsa.PublicKey on P-256, got %T", ecPub)
		}
		// Verify exact RFC 8152 Appendix C.7.1 coordinates round-trip byte-for-byte.
		if !bytes.Equal(encodeCOSEEC2(ecKey), coseEC2) {
			t.Fatalf("encoded EC2 COSE_Key did not match RFC 8152 deterministic bytes")
		}

		rsaVal, rest, err := decodeCBORItem(coseRSA)
		if err != nil || len(rest) != 0 {
			t.Fatalf("decodeCBORItem(coseRSA): rest=%d err=%v", len(rest), err)
		}
		rsaPub, rsaAlg, err := parseCOSEPublicKey(rsaVal)
		if err != nil || rsaAlg != COSEAlgRS256 {
			t.Fatalf("parseCOSEPublicKey(RSA): alg=%d err=%v", rsaAlg, err)
		}
		rsaKey, ok := rsaPub.(*rsa.PublicKey)
		if !ok || rsaKey.N.BitLen() != 2048 || rsaKey.E != 65537 {
			t.Fatalf("unexpected RSA key: %+v", rsaPub)
		}
		if !bytes.Equal(encodeCOSERSA(rsaKey), coseRSA) {
			t.Fatalf("encoded RSA COSE_Key did not match RFC 8152 deterministic bytes")
		}
	})

	t.Run("attestedCredentialData with AAGUID COSE keys and CBOR extensions", func(t *testing.T) {
		ad, err := ParseAuthenticatorData(ecRegAD)
		if err != nil {
			t.Fatalf("ParseAuthenticatorData(ecRegAD): %v", err)
		}
		if !bytes.Equal(ad.AAGUID[:], aaguid) || !bytes.Equal(ad.CredentialID, credID) {
			t.Fatalf("AAGUID/CredentialID mismatch")
		}
		if !bytes.Equal(ad.PublicKeyCOSE, coseEC2) || ad.Algorithm != COSEAlgES256 {
			t.Fatalf("COSE key mismatch: alg=%d", ad.Algorithm)
		}
		if !ad.HasExtensionData() || !bytes.Equal(ad.ExtensionsCBOR, extCBOR) {
			t.Fatalf("ExtensionsCBOR mismatch: got %x want %x", ad.ExtensionsCBOR, extCBOR)
		}
		if ad.SignCount != 1 {
			t.Fatalf("SignCount = %d, want 1", ad.SignCount)
		}
	})

	t.Run("ES256 none and packed self-attestation registration plus assertion", func(t *testing.T) {
		for _, attFmt := range []string{"none", "packed"} {
			var attObj []byte
			if attFmt == "none" {
				attObj = buildAttestationObjectNone(ecRegAD)
			} else {
				attObj = buildAttestationObjectPackedSelf(ecRegAD, COSEAlgES256, mustHex(t, ecRegSigHex))
			}

			cred, err := VerifyRegistration(PasskeyVerifyOptions{
				RPID:                    rpID,
				Origin:                  origin,
				Challenge:               challenge,
				RequireUserVerification: true,
			}, &PasskeyAttestation{
				ID:                EncodeBase64URL(credID),
				RawID:             credID,
				ClientDataJSON:    regClientData,
				AttestationObject: attObj,
			})
			if err != nil {
				t.Fatalf("VerifyRegistration(ES256/%s): %v", attFmt, err)
			}
			if cred.AttestationFmt != attFmt || cred.Algorithm != COSEAlgES256 || cred.SignCount != 1 || !cred.BackupEligible {
				t.Fatalf("unexpected ES256 VerifiedCredential: %+v", cred)
			}

			verified, err := VerifyAssertion(PasskeyVerifyOptions{
				RPID:                    rpID,
				Origin:                  origin,
				Challenge:               challenge,
				RequireUserVerification: true,
			}, cred, &PasskeyAssertion{
				ID:                EncodeBase64URL(credID),
				RawID:             credID,
				ClientDataJSON:    authClientData,
				AuthenticatorData: assertAD,
				Signature:         mustHex(t, ecAuthSigHex),
			})
			if err != nil {
				t.Fatalf("VerifyAssertion(ES256/%s): %v", attFmt, err)
			}
			if verified.SignCount != 298 || !verified.UserPresent || !verified.UserVerified || !verified.BackupEligible || !verified.BackupState {
				t.Fatalf("unexpected ES256 VerifiedAssertion: %+v", verified)
			}
		}
	})

	t.Run("RS256 none and packed self-attestation registration plus assertion", func(t *testing.T) {
		for _, attFmt := range []string{"none", "packed"} {
			var attObj []byte
			if attFmt == "none" {
				attObj = buildAttestationObjectNone(rsaRegAD)
			} else {
				attObj = buildAttestationObjectPackedSelf(rsaRegAD, COSEAlgRS256, mustHex(t, rsaRegSigHex))
			}

			cred, err := VerifyRegistration(PasskeyVerifyOptions{
				RPID:                    rpID,
				Origin:                  origin,
				Challenge:               challenge,
				RequireUserVerification: true,
			}, &PasskeyAttestation{
				ID:                EncodeBase64URL(credID),
				RawID:             credID,
				ClientDataJSON:    regClientData,
				AttestationObject: attObj,
			})
			if err != nil {
				t.Fatalf("VerifyRegistration(RS256/%s): %v", attFmt, err)
			}
			if cred.Algorithm != COSEAlgRS256 || cred.SignCount != 10 {
				t.Fatalf("unexpected RS256 VerifiedCredential: alg=%d sc=%d", cred.Algorithm, cred.SignCount)
			}

			verified, err := VerifyAssertion(PasskeyVerifyOptions{
				RPID:                    rpID,
				Origin:                  origin,
				Challenge:               challenge,
				RequireUserVerification: true,
			}, cred, &PasskeyAssertion{
				ID:                EncodeBase64URL(credID),
				RawID:             credID,
				ClientDataJSON:    authClientData,
				AuthenticatorData: assertAD,
				Signature:         mustHex(t, rsaAuthSigHex),
			})
			if err != nil {
				t.Fatalf("VerifyAssertion(RS256/%s): %v", attFmt, err)
			}
			if verified.SignCount != 298 {
				t.Fatalf("expected RS256 SignCount=298, got %d", verified.SignCount)
			}
		}
	})

	t.Run("negative security vectors", func(t *testing.T) {
		// 1. Invalid EC point not on P-256 curve (hardcoded COSE_Key bytes).
		offCurveHex := "a5010203262001215820" +
			"0000000000000000000000000000000000000000000000000000000000000001" +
			"225820" +
			"0000000000000000000000000000000000000000000000000000000000000002"
		offCurveAD := mustHex(t, rpIDHashHex+"4100000000"+aaguidHex+"0010"+credIDHex+offCurveHex)
		if _, err := ParseAuthenticatorData(offCurveAD); !errors.Is(err, ErrPasskeyInvalid) {
			t.Fatalf("off-curve EC point: expected ErrPasskeyInvalid, got %v", err)
		}

		// 2. RSA key < 2048 bits (1024-bit deterministic modulus in COSE_Key).
		smallModulusHex := "80" + string(bytes.Repeat([]byte("ab"), 127)) // 128 bytes = 1024 bits
		smallRSAHex := "a4010303390100205880" + smallModulusHex + "2143010001"
		smallRSAAD := mustHex(t, rpIDHashHex+"4100000000"+aaguidHex+"0010"+credIDHex+smallRSAHex)
		if _, err := ParseAuthenticatorData(smallRSAAD); !errors.Is(err, ErrPasskeyInvalid) {
			t.Fatalf("1024-bit RSA key: expected ErrPasskeyInvalid, got %v", err)
		}

		// 3. Mismatched origin in browser-shaped clientDataJSON.
		badOriginCD := []byte(`{"type":"webauthn.create","challenge":"` + challengeB64 + `","origin":"https://evil.example.com","crossOrigin":false}`)
		if _, err := VerifyRegistration(PasskeyVerifyOptions{RPID: rpID, Origin: origin, Challenge: challenge}, &PasskeyAttestation{
			ClientDataJSON:    badOriginCD,
			AttestationObject: buildAttestationObjectNone(ecRegAD),
		}); !errors.Is(err, ErrPasskeyInvalid) {
			t.Fatalf("mismatched origin: expected ErrPasskeyInvalid, got %v", err)
		}

		// 4. Wrong clientDataJSON type (webauthn.get on registration, webauthn.create on assertion).
		if _, err := VerifyRegistration(PasskeyVerifyOptions{RPID: rpID, Origin: origin, Challenge: challenge}, &PasskeyAttestation{
			ClientDataJSON:    authClientData,
			AttestationObject: buildAttestationObjectNone(ecRegAD),
		}); !errors.Is(err, ErrPasskeyInvalid) {
			t.Fatalf("wrong type on registration: expected ErrPasskeyInvalid, got %v", err)
		}
		validCred, err := VerifyRegistration(PasskeyVerifyOptions{RPID: rpID, Origin: origin, Challenge: challenge}, &PasskeyAttestation{
			ClientDataJSON:    regClientData,
			AttestationObject: buildAttestationObjectNone(ecRegAD),
		})
		if err != nil {
			t.Fatalf("setup validCred: %v", err)
		}
		if _, err := VerifyAssertion(PasskeyVerifyOptions{RPID: rpID, Origin: origin, Challenge: challenge}, validCred, &PasskeyAssertion{
			ClientDataJSON:    regClientData,
			AuthenticatorData: assertAD,
			Signature:         mustHex(t, ecAuthSigHex),
		}); !errors.Is(err, ErrPasskeyInvalid) {
			t.Fatalf("wrong type on assertion: expected ErrPasskeyInvalid, got %v", err)
		}

		// 5. Missing UP bit (UV=0x04 set without UP=0x01).
		noUPAD := mustHex(t, rpIDHashHex+"040000012b")
		if _, err := VerifyAssertion(PasskeyVerifyOptions{RPID: rpID, Origin: origin, Challenge: challenge}, validCred, &PasskeyAssertion{
			ClientDataJSON:    authClientData,
			AuthenticatorData: noUPAD,
			Signature:         mustHex(t, ecAuthSigHex),
		}); !errors.Is(err, ErrPasskeyUserNotPresent) {
			t.Fatalf("missing UP bit: expected ErrPasskeyUserNotPresent, got %v", err)
		}

		// 6. UV required when absent (flags=0x01 UP only).
		noUVAD := mustHex(t, rpIDHashHex+"010000012b")
		if _, err := VerifyAssertion(PasskeyVerifyOptions{
			RPID:                    rpID,
			Origin:                  origin,
			Challenge:               challenge,
			RequireUserVerification: true,
		}, validCred, &PasskeyAssertion{
			ClientDataJSON:    authClientData,
			AuthenticatorData: noUVAD,
			Signature:         mustHex(t, ecAuthSigHex),
		}); !errors.Is(err, ErrPasskeyUserNotVerified) {
			t.Fatalf("missing UV when required: expected ErrPasskeyUserNotVerified, got %v", err)
		}

		// 7. Trailing garbage bytes in authData (both without ED and after ED map).
		if _, err := ParseAuthenticatorData(mustHex(t, assertAuthDataHex+"ff")); !errors.Is(err, ErrPasskeyInvalid) {
			t.Fatalf("trailing garbage without ED: expected ErrPasskeyInvalid, got %v", err)
		}
		if _, err := ParseAuthenticatorData(mustHex(t, ecRegAuthDataHex+"00")); !errors.Is(err, ErrPasskeyMalformedCBOR) {
			t.Fatalf("trailing garbage after ED map: expected ErrPasskeyMalformedCBOR, got %v", err)
		}

		// 8. Duplicate CBOR map keys (integer keys in COSE_Key and string keys in attestationObject).
		dupCOSEHex := "a6" +
			"0102" + "0326" + "2001" +
			"215820bac5b11cad8f99f9c72b05cf4b9e26d244dc189f745228255a219a86d6a09eff" +
			"215820bac5b11cad8f99f9c72b05cf4b9e26d244dc189f745228255a219a86d6a09eff" + // duplicate -2
			"22582020138bf82dc1b6d562be0fa54ab7804a3a64b6d72ccfed6b6fb6ed28bbfc117e"
		dupCOSEAD := mustHex(t, rpIDHashHex+"4100000000"+aaguidHex+"0010"+credIDHex+dupCOSEHex)
		if _, err := ParseAuthenticatorData(dupCOSEAD); !errors.Is(err, ErrPasskeyMalformedCBOR) {
			t.Fatalf("duplicate integer CBOR map keys in COSE_Key: expected ErrPasskeyMalformedCBOR, got %v", err)
		}
		dupStrMap := cborMapBytes(
			cborKV{cborText("fmt"), cborText("none")},
			cborKV{cborText("fmt"), cborText("none")},
			cborKV{cborText("attStmt"), cborMapBytes()},
			cborKV{cborText("authData"), cborBytes(ecRegAD)},
		)
		if _, err := VerifyRegistration(PasskeyVerifyOptions{RPID: rpID, Origin: origin, Challenge: challenge}, &PasskeyAttestation{
			ClientDataJSON:    regClientData,
			AttestationObject: dupStrMap,
		}); !errors.Is(err, ErrPasskeyMalformedCBOR) {
			t.Fatalf("duplicate string CBOR map keys in attestationObject: expected ErrPasskeyMalformedCBOR, got %v", err)
		}
	})
}
