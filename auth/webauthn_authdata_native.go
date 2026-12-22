//go:build !js || !wasm

package auth

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/binary"
)

// ParseAuthenticatorData parses and validates a binary WebAuthn
// authenticatorData payload, including attested credential data (COSE public
// key) when the AT flag is set and CBOR extension data when the ED flag is set.
func ParseAuthenticatorData(raw []byte) (*AuthenticatorData, error) {
	if len(raw) < minAuthDataBytes || len(raw) > maxCBORInputBytes {
		return nil, ErrPasskeyInvalid
	}

	ad := &AuthenticatorData{
		Flags:     raw[32],
		SignCount: binary.BigEndian.Uint32(raw[33:37]),
	}
	copy(ad.RPIDHash[:], raw[:32])
	rest := raw[minAuthDataBytes:]

	if ad.HasAttestedCredentialData() {
		if len(rest) < aaguidBytes+2 {
			return nil, ErrPasskeyInvalid
		}
		copy(ad.AAGUID[:], rest[:aaguidBytes])
		credIDLen := int(binary.BigEndian.Uint16(rest[aaguidBytes : aaguidBytes+2]))
		if credIDLen == 0 || len(rest) < aaguidBytes+2+credIDLen {
			return nil, ErrPasskeyInvalid
		}
		ad.CredentialID = cloneBytes(rest[aaguidBytes+2 : aaguidBytes+2+credIDLen])
		coseStart := rest[aaguidBytes+2+credIDLen:]
		if len(coseStart) == 0 {
			return nil, ErrPasskeyMalformedCBOR
		}
		coseVal, afterCOSE, err := decodeCBORItem(coseStart)
		if err != nil {
			return nil, err
		}
		coseLen := len(coseStart) - len(afterCOSE)
		pub, alg, err := parseCOSEPublicKey(coseVal)
		if err != nil {
			return nil, err
		}
		ad.PublicKeyCOSE = cloneBytes(coseStart[:coseLen])
		ad.CryptoPublicKey = pub
		ad.Algorithm = alg
		rest = afterCOSE
	}

	if ad.HasExtensionData() {
		if len(rest) == 0 {
			return nil, ErrPasskeyMalformedCBOR
		}
		extVal, afterExt, err := decodeCBORItem(rest)
		if err != nil {
			return nil, err
		}
		if _, ok := extVal.(cborMap); !ok {
			return nil, ErrPasskeyMalformedCBOR
		}
		if len(afterExt) != 0 {
			return nil, ErrPasskeyMalformedCBOR
		}
		ad.ExtensionsCBOR = cloneBytes(rest)
	} else if len(rest) != 0 {
		return nil, ErrPasskeyInvalid
	}

	return ad, nil
}

// VerifyRegistration performs server-side W3C WebAuthn Level 2 registration
// verification on resp:
//   - Verifies clientDataJSON (type == "webauthn.create", exact origin, single-use challenge, crossOrigin == false)
//   - Parses and bounds-checks the CBOR attestationObject ({fmt, authData, attStmt})
//   - Verifies rpIdHash == SHA-256(opts.RPID), UP flag (and UV if required), and AT flag
//   - Parses and validates the COSE public key (ES256 / P-256 or RS256 / RSA >= 2048-bit)
//   - Verifies "none" attestation or "packed" self-attestation signature
//
// For enterprise deployments requiring full FIDO Metadata Service (MDS) x5c
// attestation certificate chain validation, integrate github.com/go-webauthn/webauthn.
func VerifyRegistration(opts PasskeyVerifyOptions, resp *PasskeyAttestation) (*VerifiedCredential, error) {
	if resp == nil || opts.RPID == "" || opts.Origin == "" || len(opts.Challenge) == 0 {
		return nil, ErrPasskeyInvalid
	}
	if len(resp.AttestationObject) == 0 || len(resp.AttestationObject) > maxCBORInputBytes {
		return nil, ErrPasskeyInvalid
	}

	if err := VerifyClientDataJSON(resp.ClientDataJSON, WebAuthnTypeCreate, opts.Origin, opts.Challenge); err != nil {
		return nil, err
	}

	attVal, rest, err := decodeCBORItem(resp.AttestationObject)
	if err != nil {
		return nil, err
	}
	if len(rest) != 0 {
		return nil, ErrPasskeyMalformedCBOR
	}
	attObj, ok := attVal.(cborMap)
	if !ok {
		return nil, ErrPasskeyMalformedCBOR
	}

	fmtRaw, ok := attObj.getString("fmt")
	if !ok {
		return nil, ErrPasskeyMalformedCBOR
	}
	attFmt, ok := fmtRaw.(string)
	if !ok {
		return nil, ErrPasskeyMalformedCBOR
	}

	authDataRaw, ok := attObj.getString("authData")
	if !ok {
		return nil, ErrPasskeyMalformedCBOR
	}
	authDataBytes, ok := authDataRaw.([]byte)
	if !ok || len(authDataBytes) == 0 {
		return nil, ErrPasskeyMalformedCBOR
	}

	attStmtRaw, ok := attObj.getString("attStmt")
	if !ok {
		return nil, ErrPasskeyMalformedCBOR
	}
	attStmt, ok := attStmtRaw.(cborMap)
	if !ok {
		return nil, ErrPasskeyMalformedCBOR
	}

	ad, err := ParseAuthenticatorData(authDataBytes)
	if err != nil {
		return nil, err
	}

	expectedRPIDHash := sha256.Sum256([]byte(opts.RPID))
	if subtle.ConstantTimeCompare(ad.RPIDHash[:], expectedRPIDHash[:]) != 1 {
		return nil, ErrPasskeyRPIDMismatch
	}
	if !ad.UserPresent() {
		return nil, ErrPasskeyUserNotPresent
	}
	if opts.RequireUserVerification && !ad.UserVerified() {
		return nil, ErrPasskeyUserNotVerified
	}
	if !ad.HasAttestedCredentialData() || len(ad.CredentialID) == 0 || ad.CryptoPublicKey == nil {
		return nil, ErrPasskeyInvalid
	}

	if len(resp.RawID) > 0 && subtle.ConstantTimeCompare(resp.RawID, ad.CredentialID) != 1 {
		return nil, ErrPasskeyInvalid
	}
	if resp.ID != "" && resp.ID != EncodeBase64URL(ad.CredentialID) {
		return nil, ErrPasskeyInvalid
	}

	switch attFmt {
	case "none":
		if len(attStmt) != 0 {
			return nil, ErrPasskeyMalformedCBOR
		}
	case "packed":
		// Support packed self-attestation (no x5c / ecdaaKeyId).
		// Full FIDO MDS x5c certificate chain validation is out of scope.
		if _, hasX5C := attStmt.getString("x5c"); hasX5C {
			return nil, ErrPasskeyUnsupportedAlg
		}
		if _, hasECDAA := attStmt.getString("ecdaaKeyId"); hasECDAA {
			return nil, ErrPasskeyUnsupportedAlg
		}
		algRaw, ok := attStmt.getString("alg")
		if !ok {
			return nil, ErrPasskeyMalformedCBOR
		}
		algVal, ok := algRaw.(int64)
		if !ok || int(algVal) != ad.Algorithm {
			return nil, ErrPasskeyUnsupportedAlg
		}
		sigRaw, ok := attStmt.getString("sig")
		if !ok {
			return nil, ErrPasskeyMalformedCBOR
		}
		sig, ok := sigRaw.([]byte)
		if !ok || len(sig) == 0 {
			return nil, ErrPasskeyMalformedCBOR
		}
		if err := verifyWebAuthnSignature(ad.CryptoPublicKey, ad.Algorithm, authDataBytes, resp.ClientDataJSON, sig); err != nil {
			return nil, err
		}
	default:
		return nil, ErrPasskeyUnsupportedAlg
	}

	spki, err := x509.MarshalPKIXPublicKey(ad.CryptoPublicKey)
	if err != nil {
		return nil, ErrPasskeyInvalid
	}

	return &VerifiedCredential{
		CredentialID:    cloneBytes(ad.CredentialID),
		PublicKey:       spki,
		PublicKeyCOSE:   cloneBytes(ad.PublicKeyCOSE),
		CryptoPublicKey: ad.CryptoPublicKey,
		Algorithm:       ad.Algorithm,
		SignCount:       ad.SignCount,
		AAGUID:          ad.AAGUID,
		AttestationFmt:  attFmt,
		UserPresent:     ad.UserPresent(),
		UserVerified:    ad.UserVerified(),
		BackupEligible:  ad.BackupEligible(),
		BackupState:     ad.BackupState(),
	}, nil
}

// VerifyAssertion performs server-side W3C WebAuthn Level 2 authentication
// verification on resp against storedCred:
//   - Verifies clientDataJSON (type == "webauthn.get", exact origin, single-use challenge, crossOrigin == false)
//   - Parses authenticatorData and verifies rpIdHash == SHA-256(opts.RPID), UP flag (and UV if required)
//   - Verifies the cryptographic signature over authenticatorData || SHA-256(clientDataJSON)
//     using ES256 (ecdsa.VerifyASN1) or RS256 (rsa.VerifyPKCS1v15)
//   - Enforces signCount monotonicity when either stored or new signCount is non-zero
//     to detect cloned authenticators
func VerifyAssertion(opts PasskeyVerifyOptions, storedCred *VerifiedCredential, resp *PasskeyAssertion) (*VerifiedAssertion, error) {
	if resp == nil || storedCred == nil || opts.RPID == "" || opts.Origin == "" || len(opts.Challenge) == 0 {
		return nil, ErrPasskeyInvalid
	}
	if len(resp.AuthenticatorData) == 0 || len(resp.Signature) == 0 {
		return nil, ErrPasskeyInvalid
	}

	if len(storedCred.CredentialID) > 0 {
		if len(resp.RawID) > 0 && subtle.ConstantTimeCompare(resp.RawID, storedCred.CredentialID) != 1 {
			return nil, ErrPasskeyInvalid
		}
		if resp.ID != "" && resp.ID != EncodeBase64URL(storedCred.CredentialID) {
			return nil, ErrPasskeyInvalid
		}
	}

	if err := VerifyClientDataJSON(resp.ClientDataJSON, WebAuthnTypeGet, opts.Origin, opts.Challenge); err != nil {
		return nil, err
	}

	ad, err := ParseAuthenticatorData(resp.AuthenticatorData)
	if err != nil {
		return nil, err
	}

	expectedRPIDHash := sha256.Sum256([]byte(opts.RPID))
	if subtle.ConstantTimeCompare(ad.RPIDHash[:], expectedRPIDHash[:]) != 1 {
		return nil, ErrPasskeyRPIDMismatch
	}
	if !ad.UserPresent() {
		return nil, ErrPasskeyUserNotPresent
	}
	if opts.RequireUserVerification && !ad.UserVerified() {
		return nil, ErrPasskeyUserNotVerified
	}

	pub, alg, err := resolveStoredPublicKey(storedCred)
	if err != nil {
		return nil, err
	}

	if err := verifyWebAuthnSignature(pub, alg, resp.AuthenticatorData, resp.ClientDataJSON, resp.Signature); err != nil {
		return nil, err
	}

	// WebAuthn Level 2 §7.2 step 21: if either counter is non-zero, the new
	// signCount MUST strictly exceed storedCred.SignCount (clone detection).
	if storedCred.SignCount > 0 || ad.SignCount > 0 {
		if ad.SignCount <= storedCred.SignCount {
			return nil, ErrPasskeySignCountRollback
		}
	}

	credID := cloneBytes(storedCred.CredentialID)
	if len(credID) == 0 {
		credID = cloneBytes(resp.RawID)
	}
	return &VerifiedAssertion{
		CredentialID:   credID,
		SignCount:      ad.SignCount,
		UserPresent:    ad.UserPresent(),
		UserVerified:   ad.UserVerified(),
		BackupEligible: ad.BackupEligible(),
		BackupState:    ad.BackupState(),
		UserHandle:     cloneBytes(resp.UserHandle),
	}, nil
}

func resolveStoredPublicKey(cred *VerifiedCredential) (crypto.PublicKey, int, error) {
	var (
		pub crypto.PublicKey
		alg = cred.Algorithm
		err error
	)
	switch {
	case cred.CryptoPublicKey != nil:
		pub = cred.CryptoPublicKey
	case len(cred.PublicKey) > 0:
		pub, err = x509.ParsePKIXPublicKey(cred.PublicKey)
		if err != nil {
			return nil, 0, ErrPasskeyInvalid
		}
	case len(cred.PublicKeyCOSE) > 0:
		coseVal, rest, decErr := decodeCBORItem(cred.PublicKeyCOSE)
		if decErr != nil || len(rest) != 0 {
			return nil, 0, ErrPasskeyMalformedCBOR
		}
		var coseAlg int
		pub, coseAlg, err = parseCOSEPublicKey(coseVal)
		if err != nil {
			return nil, 0, err
		}
		if alg == 0 {
			alg = coseAlg
		} else if alg != coseAlg {
			return nil, 0, ErrPasskeyUnsupportedAlg
		}
	default:
		return nil, 0, ErrPasskeyInvalid
	}

	switch k := pub.(type) {
	case *ecdsa.PublicKey:
		if k.Curve != elliptic.P256() {
			return nil, 0, ErrPasskeyUnsupportedAlg
		}
		if _, err := k.ECDH(); err != nil {
			return nil, 0, ErrPasskeyInvalid
		}
		if alg == 0 {
			alg = COSEAlgES256
		}
		if alg != COSEAlgES256 {
			return nil, 0, ErrPasskeyUnsupportedAlg
		}
		return k, alg, nil
	case *rsa.PublicKey:
		if k.N == nil || k.N.BitLen() < minRSAModulusBits || k.N.BitLen() > maxRSAModulusBits || k.E < 3 || k.E%2 == 0 {
			return nil, 0, ErrPasskeyInvalid
		}
		if alg == 0 {
			alg = COSEAlgRS256
		}
		if alg != COSEAlgRS256 {
			return nil, 0, ErrPasskeyUnsupportedAlg
		}
		return k, alg, nil
	default:
		return nil, 0, ErrPasskeyUnsupportedAlg
	}
}

func verifyWebAuthnSignature(pub crypto.PublicKey, alg int, authData, clientDataJSON, signature []byte) error {
	clientDataHash := sha256.Sum256(clientDataJSON)
	h := sha256.New()
	_, _ = h.Write(authData)
	_, _ = h.Write(clientDataHash[:])
	digest := h.Sum(nil)

	switch alg {
	case COSEAlgES256:
		ecPub, ok := pub.(*ecdsa.PublicKey)
		if !ok || ecPub.Curve != elliptic.P256() {
			return ErrPasskeyUnsupportedAlg
		}
		if !ecdsa.VerifyASN1(ecPub, digest, signature) {
			return ErrPasskeySignatureInvalid
		}
		return nil
	case COSEAlgRS256:
		rsaPub, ok := pub.(*rsa.PublicKey)
		if !ok {
			return ErrPasskeyUnsupportedAlg
		}
		if err := rsa.VerifyPKCS1v15(rsaPub, crypto.SHA256, digest, signature); err != nil {
			return ErrPasskeySignatureInvalid
		}
		return nil
	default:
		return ErrPasskeyUnsupportedAlg
	}
}

// --- COSE_Key (RFC 8152) parser ---
