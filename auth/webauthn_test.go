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
