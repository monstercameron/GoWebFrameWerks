//go:build !js || !wasm

package auth

import (
	"crypto"
	"crypto/sha256"
	"errors"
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
