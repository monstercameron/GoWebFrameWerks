package auth

import (
	"errors"
	"strings"
)

// passkeyPRFResultBytes is the length of every PRF result (WebAuthn Level 3
// §10.1.4). A result of another length is not used as a key.
const passkeyPRFResultBytes = 32

// errPasskeyPRFSecret names no value on purpose: the results are keys.
var errPasskeyPRFSecret = errors.New("auth: passkey PRF results are key material and have no JSON form")

// PasskeyPRF holds one or two inputs of the WebAuthn prf extension, or the
// results for them.
//
// As inputs, First and Second are salts of any length above zero. Second is
// optional. The same passkey gives the same results for the same inputs, and
// different ones for other inputs. Inputs are not secret: keep them next to
// the data they protect.
//
// As results, First and Second are 32 bytes each and are KEY MATERIAL. Anyone
// who has them can open what they protect. Never log them, store them or send
// them to a server; derive a key from them on the device and drop them.
// PasskeyAttestation and PasskeyAssertion leave the results out of their JSON,
// a result passed to a JSON encoder on its own returns an error, and String
// never shows the bytes. Copying the bytes out of First or Second leaves that
// protection behind.
//
// The JSON form of inputs is the WebAuthn one: {"first":"...","second":"..."}
// with unpadded base64url values.
type PasskeyPRF struct {
	First  []byte
	Second []byte

	// result marks values that came from an authenticator.
	result bool
}

// String returns a fixed text without the bytes.
func (PasskeyPRF) String() string { return "PasskeyPRF[redacted]" }

// GoString returns a fixed text without the bytes, for the %#v verb.
func (PasskeyPRF) GoString() string { return "auth.PasskeyPRF[redacted]" }

// MarshalJSON encodes PRF inputs. It returns an error for the results of a
// ceremony, so that they cannot reach a log or a server by accident.
func (p PasskeyPRF) MarshalJSON() ([]byte, error) {
	if p.result {
		return nil, errPasskeyPRFSecret
	}
	var b strings.Builder
	b.WriteByte('{')
	if len(p.First) > 0 {
		b.WriteString(`"first":"` + EncodeBase64URL(p.First) + `"`)
	}
	if len(p.Second) > 0 {
		if len(p.First) > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`"second":"` + EncodeBase64URL(p.Second) + `"`)
	}
	b.WriteByte('}')
	return []byte(b.String()), nil
}

// UnmarshalJSON decodes PRF inputs. It returns ErrPasskeyInvalid for anything
// but the members first and second with unpadded base64url values.
//
// It is written by hand because this package does not link encoding/json into
// the browser build. Neither the member names nor base64url can contain a
// comma, a colon or a quote.
func (p *PasskeyPRF) UnmarshalJSON(data []byte) error {
	const space = " \t\r\n"
	s := strings.Trim(string(data), space)
	if s == "null" {
		return nil
	}
	if len(s) < 2 || s[0] != '{' || s[len(s)-1] != '}' {
		return ErrPasskeyInvalid
	}
	var out PasskeyPRF
	if s = strings.Trim(s[1:len(s)-1], space); s != "" {
		for _, member := range strings.Split(s, ",") {
			name, value, _ := strings.Cut(member, ":")
			value = strings.Trim(value, space)
			if len(value) < 2 || value[0] != '"' || value[len(value)-1] != '"' {
				return ErrPasskeyInvalid
			}
			b, err := DecodeBase64URL(value[1 : len(value)-1])
			if err != nil {
				return err
			}
			switch strings.Trim(name, space) {
			case `"first"`:
				out.First = b
			case `"second"`:
				out.Second = b
			default:
				return ErrPasskeyInvalid
			}
		}
	}
	*p = out
	return nil
}

// validatePasskeyPRF checks inputs for a sign-in, where First is required.
func validatePasskeyPRF(p PasskeyPRF) error {
	if len(p.First) == 0 {
		return ErrPasskeyInvalid
	}
	return nil
}

// validatePasskeyPRFByCredential applies the rules of WebAuthn Level 3
// §10.1.4: every key is the base64url ID of an allowed credential.
func validatePasskeyPRFByCredential(byCredential map[string]PasskeyPRF, allowed []PasskeyDescriptor) error {
	for key, inputs := range byCredential {
		found := false
		for i := range allowed {
			if key == EncodeBase64URL(allowed[i].ID) {
				found = true
				break
			}
		}
		if !found {
			return ErrPasskeyInvalid
		}
		if err := validatePasskeyPRF(inputs); err != nil {
			return err
		}
	}
	return nil
}
