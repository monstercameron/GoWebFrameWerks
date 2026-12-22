package auth

import (
	"encoding/base64"
	"errors"
)

const (
	// WebAuthnTypeCreate is the expected clientDataJSON type for passkey registration.
	WebAuthnTypeCreate = "webauthn.create"
	// WebAuthnTypeGet is the expected clientDataJSON type for passkey authentication.
	WebAuthnTypeGet = "webauthn.get"

	minPasskeyChallengeBytes = 16
	maxPasskeyUserIDBytes    = 64
	defaultPasskeyTimeoutMS  = 60000
)

var (
	// ErrPasskeyUnsupported is returned when WebAuthn / Passkey APIs are unavailable
	// in the current runtime environment (such as native server builds or unsupported browsers).
	ErrPasskeyUnsupported = errors.New("auth: passkeys unsupported in this environment")
	// ErrPasskeyCancelled is returned when a passkey ceremony is cancelled or aborted
	// by the user, browser, or context cancellation.
	ErrPasskeyCancelled = errors.New("auth: passkey operation cancelled")
	// ErrPasskeyInvalid is returned when passkey options, credentials, or clientDataJSON
	// fail validation.
	ErrPasskeyInvalid = errors.New("auth: invalid passkey options or data")
	// ErrChallengeNotFound is returned when a challenge does not exist or has already
	// been consumed.
	ErrChallengeNotFound = errors.New("auth: passkey challenge not found")
	// ErrChallengeExpired is returned when a stored challenge has passed its TTL.
	ErrChallengeExpired = errors.New("auth: passkey challenge expired")
)

// PasskeyRP identifies the WebAuthn Relying Party.
type PasskeyRP struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name"`
}

// PasskeyUser identifies the user account for passkey registration.
type PasskeyUser struct {
	ID          []byte `json:"id"`
	Name        string `json:"name"`
	DisplayName string `json:"displayName,omitempty"`
}

// PasskeyDescriptor identifies an existing WebAuthn public-key credential.
type PasskeyDescriptor struct {
	ID         []byte   `json:"id"`
	Transports []string `json:"transports,omitempty"`
}

// PasskeyCreateOptions configures a WebAuthn registration ceremony
// (navigator.credentials.create).
type PasskeyCreateOptions struct {
	RP                 PasskeyRP           `json:"rp"`
	User               PasskeyUser         `json:"user"`
	Challenge          []byte              `json:"challenge"`
	TimeoutMS          int                 `json:"timeout,omitempty"`
	ExcludeCredentials []PasskeyDescriptor `json:"excludeCredentials,omitempty"`
	ResidentKey        string              `json:"residentKey,omitempty"`
	UserVerification   string              `json:"userVerification,omitempty"`

	// PRF asks for the WebAuthn prf extension. Set First to ask for a result
	// at once, or leave PRF empty (&PasskeyPRF{}) to learn only whether the
	// new passkey has a PRF. Many authenticators give results only at sign-in.
	PRF *PasskeyPRF `json:"prf,omitempty"`
}

// PasskeyRequestOptions configures a WebAuthn authentication ceremony
// (navigator.credentials.get).
type PasskeyRequestOptions struct {
	RPID             string              `json:"rpId,omitempty"`
	Challenge        []byte              `json:"challenge"`
	TimeoutMS        int                 `json:"timeout,omitempty"`
	AllowCredentials []PasskeyDescriptor `json:"allowCredentials,omitempty"`
	UserVerification string              `json:"userVerification,omitempty"`

	// PRF is the WebAuthn prf input for any passkey that has no entry in
	// PRFByCredential. First is required. WebAuthn verifies the user for a
	// PRF, even if UserVerification is "discouraged".
	PRF *PasskeyPRF `json:"prf,omitempty"`
	// PRFByCredential holds inputs for single passkeys. Each key is the
	// EncodeBase64URL form of an ID in AllowCredentials.
	PRFByCredential map[string]PasskeyPRF `json:"prfByCredential,omitempty"`
}

// PasskeyAttestation holds the browser response from a WebAuthn registration ceremony.
type PasskeyAttestation struct {
	ID                string   `json:"id"`
	RawID             []byte   `json:"rawId"`
	ClientDataJSON    []byte   `json:"clientDataJSON"`
	AttestationObject []byte   `json:"attestationObject"`
	Transports        []string `json:"transports,omitempty"`

	// PRFEnabled reports that the new passkey has a PRF. It is false when
	// PasskeyCreateOptions.PRF was nil. The authenticator does not sign it.
	PRFEnabled bool `json:"prfEnabled,omitempty"`
	// PRF holds the PRF results. It is nil when the authenticator gave none.
	// If PRFEnabled is true, RequestPasskey can still get them. The results
	// are key material, so they are never part of the JSON form.
	PRF *PasskeyPRF `json:"-"`
}

// PasskeyAssertion holds the browser response from a WebAuthn authentication ceremony.
type PasskeyAssertion struct {
	ID                string `json:"id"`
	RawID             []byte `json:"rawId"`
	ClientDataJSON    []byte `json:"clientDataJSON"`
	AuthenticatorData []byte `json:"authenticatorData"`
	Signature         []byte `json:"signature"`
	UserHandle        []byte `json:"userHandle,omitempty"`

	// PRFEnabled reports that the passkey gave a PRF result. WebAuthn has no
	// separate answer at sign-in, so it is true exactly when PRF is not nil.
	PRFEnabled bool `json:"prfEnabled,omitempty"`
	// PRF holds the PRF results, or nil when the passkey has no PRF. The
	// results are key material, so they are never part of the JSON form.
	PRF *PasskeyPRF `json:"-"`
}

// EncodeBase64URL encodes b using unpadded base64url (RFC 4648 §5), the wire
// encoding used by WebAuthn challenges and credential identifiers.
func EncodeBase64URL(b []byte) string {
	return base64.RawURLEncoding.EncodeToString(b)
}

// DecodeBase64URL decodes an unpadded base64url string (RFC 4648 §5).
func DecodeBase64URL(s string) ([]byte, error) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, ErrPasskeyInvalid
	}
	return b, nil
}

// ValidatePasskeyCreateOptions validates WebAuthn registration options before
// issuing a browser ceremony or transmitting them to a client.
func ValidatePasskeyCreateOptions(opts PasskeyCreateOptions) error {
	if opts.RP.Name == "" {
		return ErrPasskeyInvalid
	}
	if len(opts.User.ID) == 0 || len(opts.User.ID) > maxPasskeyUserIDBytes {
		return ErrPasskeyInvalid
	}
	if opts.User.Name == "" {
		return ErrPasskeyInvalid
	}
	if len(opts.Challenge) < minPasskeyChallengeBytes {
		return ErrPasskeyInvalid
	}
	if opts.TimeoutMS < 0 {
		return ErrPasskeyInvalid
	}
	if !isValidWebAuthnRequirement(opts.ResidentKey) {
		return ErrPasskeyInvalid
	}
	if !isValidWebAuthnRequirement(opts.UserVerification) {
		return ErrPasskeyInvalid
	}
	if opts.PRF != nil && len(opts.PRF.First) == 0 && len(opts.PRF.Second) > 0 {
		return ErrPasskeyInvalid
	}
	return validatePasskeyDescriptors(opts.ExcludeCredentials)
}

// ValidatePasskeyRequestOptions validates WebAuthn authentication options before
// issuing a browser ceremony or transmitting them to a client.
func ValidatePasskeyRequestOptions(opts PasskeyRequestOptions) error {
	if len(opts.Challenge) < minPasskeyChallengeBytes {
		return ErrPasskeyInvalid
	}
	if opts.TimeoutMS < 0 {
		return ErrPasskeyInvalid
	}
	if !isValidWebAuthnRequirement(opts.UserVerification) {
		return ErrPasskeyInvalid
	}
	if opts.PRF != nil {
		if err := validatePasskeyPRF(*opts.PRF); err != nil {
			return err
		}
	}
	if err := validatePasskeyPRFByCredential(opts.PRFByCredential, opts.AllowCredentials); err != nil {
		return err
	}
	return validatePasskeyDescriptors(opts.AllowCredentials)
}

func isValidWebAuthnRequirement(v string) bool {
	switch v {
	case "", "discouraged", "preferred", "required":
		return true
	default:
		return false
	}
}

func validatePasskeyDescriptors(list []PasskeyDescriptor) error {
	for i := range list {
		if len(list[i].ID) == 0 {
			return ErrPasskeyInvalid
		}
	}
	return nil
}

func cloneBytes(b []byte) []byte {
	if b == nil {
		return nil
	}
	out := make([]byte, len(b))
	copy(out, b)
	return out
}

func clonePasskeyDescriptors(list []PasskeyDescriptor) []PasskeyDescriptor {
	if len(list) == 0 {
		return nil
	}
	out := make([]PasskeyDescriptor, len(list))
	for i, d := range list {
		var transports []string
		if len(d.Transports) > 0 {
			transports = make([]string, len(d.Transports))
			copy(transports, d.Transports)
		}
		out[i] = PasskeyDescriptor{
			ID:         cloneBytes(d.ID),
			Transports: transports,
		}
	}
	return out
}
