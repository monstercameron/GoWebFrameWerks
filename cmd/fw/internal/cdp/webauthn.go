package cdp

import "context"

// VirtualAuthenticator is the options of WebAuthn.addVirtualAuthenticator.
type VirtualAuthenticator struct {
	Protocol                    string `json:"protocol"`
	Transport                   string `json:"transport"`
	HasResidentKey              bool   `json:"hasResidentKey"`
	HasUserVerification         bool   `json:"hasUserVerification"`
	IsUserVerified              bool   `json:"isUserVerified"`
	AutomaticPresenceSimulation bool   `json:"automaticPresenceSimulation"`
}

// WebAuthnCredential is one credential a virtual authenticator holds.
type WebAuthnCredential struct {
	CredentialID         string `json:"credentialId"`
	RPID                 string `json:"rpId"`
	IsResidentCredential bool   `json:"isResidentCredential"`
	SignCount            int    `json:"signCount"`
}

// WebAuthnEnable turns on the WebAuthn domain; enableUI stays off for tests.
func (s *Session) WebAuthnEnable(ctx context.Context, enableUI bool) error {
	return s.Call(ctx, "WebAuthn.enable", map[string]any{"enableUI": enableUI}, nil)
}

// WebAuthnAddVirtualAuthenticator adds an authenticator and returns its ID.
func (s *Session) WebAuthnAddVirtualAuthenticator(ctx context.Context, opts VirtualAuthenticator) (string, error) {
	var out struct {
		AuthenticatorID string `json:"authenticatorId"`
	}
	if err := s.Call(ctx, "WebAuthn.addVirtualAuthenticator", map[string]any{"options": opts}, &out); err != nil {
		return "", err
	}
	return out.AuthenticatorID, nil
}

// WebAuthnRemoveVirtualAuthenticator removes an authenticator.
func (s *Session) WebAuthnRemoveVirtualAuthenticator(ctx context.Context, authenticatorID string) error {
	return s.Call(ctx, "WebAuthn.removeVirtualAuthenticator", map[string]any{"authenticatorId": authenticatorID}, nil)
}

// WebAuthnSetUserVerified sets whether an authenticator reports user verification.
func (s *Session) WebAuthnSetUserVerified(ctx context.Context, authenticatorID string, verified bool) error {
	return s.Call(ctx, "WebAuthn.setUserVerified", map[string]any{"authenticatorId": authenticatorID, "isUserVerified": verified}, nil)
}

// WebAuthnGetCredentials lists the credentials an authenticator holds.
func (s *Session) WebAuthnGetCredentials(ctx context.Context, authenticatorID string) ([]WebAuthnCredential, error) {
	var out struct {
		Credentials []WebAuthnCredential `json:"credentials"`
	}
	if err := s.Call(ctx, "WebAuthn.getCredentials", map[string]any{"authenticatorId": authenticatorID}, &out); err != nil {
		return nil, err
	}
	return out.Credentials, nil
}
