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
	"errors"
	"math"
	"math/big"
	"unicode/utf8"
)

const (
	// COSEAlgES256 is the COSE algorithm identifier for ECDSA w/ SHA-256 on P-256.
	COSEAlgES256 = -7
	// COSEAlgRS256 is the COSE algorithm identifier for RSASSA-PKCS1-v1_5 w/ SHA-256.
	COSEAlgRS256 = -257

	coseKeyTypeEC2 = 2
	coseKeyTypeRSA = 3
	coseCurveP256  = 1

	// AuthFlagUserPresent (UP, bit 0) indicates the user was present.
	AuthFlagUserPresent byte = 1 << 0
	// AuthFlagUserVerified (UV, bit 2) indicates the user was verified.
	AuthFlagUserVerified byte = 1 << 2
	// AuthFlagBackupEligible (BE, bit 3) indicates the credential is backup-eligible.
	AuthFlagBackupEligible byte = 1 << 3
	// AuthFlagBackupState (BS, bit 4) indicates the credential is currently backed up.
	AuthFlagBackupState byte = 1 << 4
	// AuthFlagAttestedCredentialData (AT, bit 6) indicates attested credential data follows signCount.
	AuthFlagAttestedCredentialData byte = 1 << 6
	// AuthFlagExtensionData (ED, bit 7) indicates CBOR extension data follows.
	AuthFlagExtensionData byte = 1 << 7

	minAuthDataBytes  = 37 // 32 rpIdHash + 1 flags + 4 signCount
	aaguidBytes       = 16
	p256CoordBytes    = 32
	minRSAModulusBits = 2048
	maxRSAModulusBits = 8192

	maxCBORInputBytes = 64 * 1024
	maxCBORDepth      = 16
	maxCBORItems      = 256
	maxCBORTotalItems = 1024
)

var (
	// ErrPasskeyRPIDMismatch is returned when authenticatorData.rpIdHash does not match SHA-256(RPID).
	ErrPasskeyRPIDMismatch = errors.New("auth: passkey rpIdHash mismatch")
	// ErrPasskeyUserNotPresent is returned when the UP flag (0x01) is not set in authenticatorData.
	ErrPasskeyUserNotPresent = errors.New("auth: passkey user presence flag not set")
	// ErrPasskeyUserNotVerified is returned when UV is required but the UV flag (0x04) is not set.
	ErrPasskeyUserNotVerified = errors.New("auth: passkey user verification flag not set")
	// ErrPasskeySignCountRollback is returned when an assertion signCount does not advance (possible cloned authenticator).
	ErrPasskeySignCountRollback = errors.New("auth: passkey signCount did not advance")
	// ErrPasskeySignatureInvalid is returned when WebAuthn cryptographic signature verification fails.
	ErrPasskeySignatureInvalid = errors.New("auth: passkey signature verification failed")
	// ErrPasskeyUnsupportedAlg is returned when a credential uses an unsupported COSE algorithm, key type, or attestation format.
	ErrPasskeyUnsupportedAlg = errors.New("auth: unsupported passkey COSE algorithm or attestation format")
	// ErrPasskeyMalformedCBOR is returned when WebAuthn CBOR data is malformed or exceeds safety bounds.
	ErrPasskeyMalformedCBOR = errors.New("auth: malformed or oversized WebAuthn CBOR")
)

// PasskeyVerifyOptions configures server-side WebAuthn Level 2 verification
// for VerifyRegistration and VerifyAssertion.
type PasskeyVerifyOptions struct {
	// RPID is the expected Relying Party ID (e.g., "example.com"). Required.
	// authenticatorData.rpIdHash must equal SHA-256(RPID).
	RPID string
	// Origin is the exact expected client origin (e.g., "https://example.com"). Required.
	Origin string
	// Challenge is the single-use CSPRNG challenge issued for this ceremony. Required.
	Challenge []byte
	// RequireUserVerification requires the UV flag (0x04) to be set in
	// authenticatorData (use when UserVerification was "required").
	RequireUserVerification bool
}

// AuthenticatorData holds the parsed fields of a WebAuthn authenticatorData
// binary structure (W3C WebAuthn Level 2 §6.1).
type AuthenticatorData struct {
	RPIDHash  [sha256.Size]byte
	Flags     byte
	SignCount uint32

	// Attested credential data fields, populated when HasAttestedCredentialData() is true.
	AAGUID          [aaguidBytes]byte
	CredentialID    []byte
	PublicKeyCOSE   []byte
	CryptoPublicKey crypto.PublicKey
	Algorithm       int

	// Raw CBOR extension data bytes when HasExtensionData() is true.
	ExtensionsCBOR []byte
}

// UserPresent reports whether the UP flag (0x01) is set.
func (d *AuthenticatorData) UserPresent() bool {
	return d != nil && d.Flags&AuthFlagUserPresent != 0
}

// UserVerified reports whether the UV flag (0x04) is set.
func (d *AuthenticatorData) UserVerified() bool {
	return d != nil && d.Flags&AuthFlagUserVerified != 0
}

// BackupEligible reports whether the BE flag (0x08) is set.
func (d *AuthenticatorData) BackupEligible() bool {
	return d != nil && d.Flags&AuthFlagBackupEligible != 0
}

// BackupState reports whether the BS flag (0x10) is set.
func (d *AuthenticatorData) BackupState() bool {
	return d != nil && d.Flags&AuthFlagBackupState != 0
}

// HasAttestedCredentialData reports whether the AT flag (0x40) is set.
func (d *AuthenticatorData) HasAttestedCredentialData() bool {
	return d != nil && d.Flags&AuthFlagAttestedCredentialData != 0
}

// HasExtensionData reports whether the ED flag (0x80) is set.
func (d *AuthenticatorData) HasExtensionData() bool {
	return d != nil && d.Flags&AuthFlagExtensionData != 0
}

// VerifiedCredential holds the server-verified passkey credential returned by
// VerifyRegistration. Persist this record (including SignCount) and pass it
// back to VerifyAssertion on subsequent logins.
type VerifiedCredential struct {
	CredentialID    []byte            `json:"credentialId"`
	PublicKey       []byte            `json:"publicKey"`               // PKIX / SubjectPublicKeyInfo DER bytes
	PublicKeyCOSE   []byte            `json:"publicKeyCose,omitempty"` // Original COSE_Key CBOR bytes
	CryptoPublicKey crypto.PublicKey  `json:"-"`                       // Parsed *ecdsa.PublicKey or *rsa.PublicKey
	Algorithm       int               `json:"algorithm"`               // COSE algorithm ID (COSEAlgES256 or COSEAlgRS256)
	SignCount       uint32            `json:"signCount"`
	AAGUID          [aaguidBytes]byte `json:"aaguid"`
	AttestationFmt  string            `json:"attestationFmt,omitempty"`
	UserPresent     bool              `json:"userPresent"`
	UserVerified    bool              `json:"userVerified"`
	BackupEligible  bool              `json:"backupEligible"`
	BackupState     bool              `json:"backupState"`
}

// VerifiedAssertion holds the server-verified result returned by VerifyAssertion.
// Callers MUST persist the updated SignCount on the stored credential to
// maintain cloned-authenticator detection on future logins.
type VerifiedAssertion struct {
	CredentialID   []byte
	SignCount      uint32
	UserPresent    bool
	UserVerified   bool
	BackupEligible bool
	BackupState    bool
	UserHandle     []byte
}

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

func parseCOSEPublicKey(val any) (crypto.PublicKey, int, error) {
	m, ok := val.(cborMap)
	if !ok {
		return nil, 0, ErrPasskeyMalformedCBOR
	}

	ktyRaw, ok := m.getInt(1)
	if !ok {
		return nil, 0, ErrPasskeyMalformedCBOR
	}
	kty, ok := ktyRaw.(int64)
	if !ok {
		return nil, 0, ErrPasskeyMalformedCBOR
	}

	algRaw, ok := m.getInt(3)
	if !ok {
		return nil, 0, ErrPasskeyMalformedCBOR
	}
	algVal, ok := algRaw.(int64)
	if !ok {
		return nil, 0, ErrPasskeyMalformedCBOR
	}

	switch kty {
	case coseKeyTypeEC2:
		if algVal != COSEAlgES256 {
			return nil, 0, ErrPasskeyUnsupportedAlg
		}
		crvRaw, ok := m.getInt(-1)
		if !ok {
			return nil, 0, ErrPasskeyMalformedCBOR
		}
		crv, ok := crvRaw.(int64)
		if !ok || crv != coseCurveP256 {
			return nil, 0, ErrPasskeyUnsupportedAlg
		}
		xRaw, ok := m.getInt(-2)
		if !ok {
			return nil, 0, ErrPasskeyMalformedCBOR
		}
		xBytes, ok := xRaw.([]byte)
		if !ok || len(xBytes) != p256CoordBytes {
			return nil, 0, ErrPasskeyInvalid
		}
		yRaw, ok := m.getInt(-3)
		if !ok {
			return nil, 0, ErrPasskeyMalformedCBOR
		}
		yBytes, ok := yRaw.([]byte)
		if !ok || len(yBytes) != p256CoordBytes {
			return nil, 0, ErrPasskeyInvalid
		}

		pub := &ecdsa.PublicKey{
			Curve: elliptic.P256(),
			X:     new(big.Int).SetBytes(xBytes),
			Y:     new(big.Int).SetBytes(yBytes),
		}
		if _, err := pub.ECDH(); err != nil {
			return nil, 0, ErrPasskeyInvalid
		}
		return pub, COSEAlgES256, nil

	case coseKeyTypeRSA:
		if algVal != COSEAlgRS256 {
			return nil, 0, ErrPasskeyUnsupportedAlg
		}
		nRaw, ok := m.getInt(-1)
		if !ok {
			return nil, 0, ErrPasskeyMalformedCBOR
		}
		nBytes, ok := nRaw.([]byte)
		if !ok || len(nBytes) == 0 {
			return nil, 0, ErrPasskeyInvalid
		}
		eRaw, ok := m.getInt(-2)
		if !ok {
			return nil, 0, ErrPasskeyMalformedCBOR
		}
		eBytes, ok := eRaw.([]byte)
		if !ok || len(eBytes) == 0 || len(eBytes) > 8 {
			return nil, 0, ErrPasskeyInvalid
		}

		nInt := new(big.Int).SetBytes(nBytes)
		if nInt.BitLen() < minRSAModulusBits || nInt.BitLen() > maxRSAModulusBits {
			return nil, 0, ErrPasskeyInvalid
		}
		eInt := new(big.Int).SetBytes(eBytes)
		if !eInt.IsInt64() {
			return nil, 0, ErrPasskeyInvalid
		}
		ev := eInt.Int64()
		if ev < 3 || ev > math.MaxInt32 || ev%2 == 0 {
			return nil, 0, ErrPasskeyInvalid
		}
		return &rsa.PublicKey{N: nInt, E: int(ev)}, COSEAlgRS256, nil

	default:
		return nil, 0, ErrPasskeyUnsupportedAlg
	}
}

// --- Minimal, bounds-checked, DoS-safe CBOR decoder (RFC 8949 subset) ---

type cborMapEntry struct {
	key any
	val any
}

// cborMap stores decoded CBOR map entries as a slice rather than a Go map so
// unhashable CBOR map keys (such as byte strings or arrays) can never panic.
type cborMap []cborMapEntry

func (m cborMap) getString(k string) (any, bool) {
	for _, e := range m {
		if ks, ok := e.key.(string); ok && ks == k {
			return e.val, true
		}
	}
	return nil, false
}

func (m cborMap) getInt(k int64) (any, bool) {
	for _, e := range m {
		if ki, ok := e.key.(int64); ok && ki == k {
			return e.val, true
		}
	}
	return nil, false
}

type cborDecoder struct {
	data       []byte
	pos        int
	totalItems int
}

func decodeCBORItem(data []byte) (any, []byte, error) {
	if len(data) == 0 || len(data) > maxCBORInputBytes {
		return nil, nil, ErrPasskeyMalformedCBOR
	}
	d := &cborDecoder{data: data}
	val, err := d.readValue(0)
	if err != nil {
		return nil, nil, err
	}
	return val, data[d.pos:], nil
}

func (d *cborDecoder) remaining() int {
	return len(d.data) - d.pos
}

func (d *cborDecoder) readByte() (byte, error) {
	if d.pos >= len(d.data) {
		return 0, ErrPasskeyMalformedCBOR
	}
	b := d.data[d.pos]
	d.pos++
	return b, nil
}

func (d *cborDecoder) readBytes(n int) ([]byte, error) {
	if n < 0 || n > d.remaining() {
		return nil, ErrPasskeyMalformedCBOR
	}
	out := d.data[d.pos : d.pos+n]
	d.pos += n
	return out, nil
}

func (d *cborDecoder) readUintArg(ai byte) (uint64, error) {
	switch {
	case ai < 24:
		return uint64(ai), nil
	case ai == 24:
		b, err := d.readByte()
		return uint64(b), err
	case ai == 25:
		b, err := d.readBytes(2)
		if err != nil {
			return 0, err
		}
		return uint64(binary.BigEndian.Uint16(b)), nil
	case ai == 26:
		b, err := d.readBytes(4)
		if err != nil {
			return 0, err
		}
		return uint64(binary.BigEndian.Uint32(b)), nil
	case ai == 27:
		b, err := d.readBytes(8)
		if err != nil {
			return 0, err
		}
		return binary.BigEndian.Uint64(b), nil
	default:
		// Reject reserved additional info (28..30) and indefinite length (31).
		return 0, ErrPasskeyMalformedCBOR
	}
}

func (d *cborDecoder) readValue(depth int) (any, error) {
	if depth > maxCBORDepth {
		return nil, ErrPasskeyMalformedCBOR
	}
	d.totalItems++
	if d.totalItems > maxCBORTotalItems {
		return nil, ErrPasskeyMalformedCBOR
	}

	head, err := d.readByte()
	if err != nil {
		return nil, err
	}
	major := head >> 5
	ai := head & 0x1f

	switch major {
	case 0: // Unsigned integer
		u, err := d.readUintArg(ai)
		if err != nil {
			return nil, err
		}
		if u <= math.MaxInt64 {
			return int64(u), nil
		}
		return u, nil

	case 1: // Negative integer (-1 - u)
		u, err := d.readUintArg(ai)
		if err != nil {
			return nil, err
		}
		if u > math.MaxInt64 {
			return nil, ErrPasskeyMalformedCBOR
		}
		return int64(-1) - int64(u), nil

	case 2: // Byte string
		n, err := d.readUintArg(ai)
		if err != nil {
			return nil, err
		}
		if n > uint64(d.remaining()) {
			return nil, ErrPasskeyMalformedCBOR
		}
		raw, err := d.readBytes(int(n))
		if err != nil {
			return nil, err
		}
		return cloneBytes(raw), nil

	case 3: // UTF-8 text string
		n, err := d.readUintArg(ai)
		if err != nil {
			return nil, err
		}
		if n > uint64(d.remaining()) {
			return nil, ErrPasskeyMalformedCBOR
		}
		raw, err := d.readBytes(int(n))
		if err != nil {
			return nil, err
		}
		if !utf8.Valid(raw) {
			return nil, ErrPasskeyMalformedCBOR
		}
		return string(raw), nil

	case 4: // Array
		n, err := d.readUintArg(ai)
		if err != nil {
			return nil, err
		}
		if n > maxCBORItems || n > uint64(d.remaining()) {
			return nil, ErrPasskeyMalformedCBOR
		}
		arr := make([]any, 0, int(n))
		for i := uint64(0); i < n; i++ {
			v, err := d.readValue(depth + 1)
			if err != nil {
				return nil, err
			}
			arr = append(arr, v)
		}
		return arr, nil

	case 5: // Map
		n, err := d.readUintArg(ai)
		if err != nil {
			return nil, err
		}
		if n > maxCBORItems || n*2 > uint64(d.remaining()) {
			return nil, ErrPasskeyMalformedCBOR
		}
		seenStr := make(map[string]struct{}, int(n))
		seenInt := make(map[int64]struct{}, int(n))
		m := make(cborMap, 0, int(n))
		for i := uint64(0); i < n; i++ {
			k, err := d.readValue(depth + 1)
			if err != nil {
				return nil, err
			}
			switch kv := k.(type) {
			case string:
				if _, dup := seenStr[kv]; dup {
					return nil, ErrPasskeyMalformedCBOR
				}
				seenStr[kv] = struct{}{}
			case int64:
				if _, dup := seenInt[kv]; dup {
					return nil, ErrPasskeyMalformedCBOR
				}
				seenInt[kv] = struct{}{}
			}
			v, err := d.readValue(depth + 1)
			if err != nil {
				return nil, err
			}
			m = append(m, cborMapEntry{key: k, val: v})
		}
		return m, nil

	case 6: // Semantic tag
		if _, err := d.readUintArg(ai); err != nil {
			return nil, err
		}
		return d.readValue(depth + 1)

	case 7: // Simple values & floats
		switch ai {
		case 20:
			return false, nil
		case 21:
			return true, nil
		case 22, 23:
			return nil, nil
		case 24:
			b, err := d.readByte()
			if err != nil || b < 32 {
				return nil, ErrPasskeyMalformedCBOR
			}
			return b, nil
		case 25: // float16
			b, err := d.readBytes(2)
			if err != nil {
				return nil, err
			}
			return cloneBytes(b), nil
		case 26: // float32
			b, err := d.readBytes(4)
			if err != nil {
				return nil, err
			}
			return math.Float32frombits(binary.BigEndian.Uint32(b)), nil
		case 27: // float64
			b, err := d.readBytes(8)
			if err != nil {
				return nil, err
			}
			return math.Float64frombits(binary.BigEndian.Uint64(b)), nil
		default:
			if ai < 20 {
				return ai, nil
			}
			return nil, ErrPasskeyMalformedCBOR
		}

	default:
		return nil, ErrPasskeyMalformedCBOR
	}
}
