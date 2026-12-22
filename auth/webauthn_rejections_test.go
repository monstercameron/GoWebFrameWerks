//go:build !js || !wasm

package auth

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"errors"
	"math"
	"math/big"
	"reflect"
	"testing"
)

const (
	rejRPID   = "reject.example.com"
	rejOrigin = "https://reject.example.com"
)

var rejChallenge = []byte("challenge-0123456789abcdef012345")

// cborKVs builds a map from alternating key and value encodings.
func cborKVs(parts ...[]byte) []byte {
	kvs := make([]cborKV, 0, len(parts)/2)
	for i := 0; i+1 < len(parts); i += 2 {
		kvs = append(kvs, cborKV{parts[i], parts[i+1]})
	}
	return cborMapBytes(kvs...)
}

func rejECKey(t *testing.T, curve elliptic.Curve) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(curve, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func rejClientData(t *testing.T, typ string) []byte {
	t.Helper()
	return makeClientDataJSON(t, map[string]any{"type": typ, "challenge": EncodeBase64URL(rejChallenge), "origin": rejOrigin})
}

func rejOptions() PasskeyVerifyOptions {
	return PasskeyVerifyOptions{RPID: rejRPID, Origin: rejOrigin, Challenge: rejChallenge}
}

// A registration whose attestation object is wrong in exactly one way must be
// rejected with no credential.
func TestVerifyRegistrationRejectsMalformedAttestation(t *testing.T) {
	priv := rejECKey(t, elliptic.P256())
	credID := []byte("credential-id-0123456789")
	cose := encodeCOSEEC2(&priv.PublicKey)
	clientData := rejClientData(t, WebAuthnTypeCreate)
	authData := func(flags byte) []byte {
		return buildAuthData(rejRPID, flags, 0, [16]byte{}, credID, cose, nil)
	}
	good := authData(AuthFlagUserPresent | AuthFlagAttestedCredentialData)
	sig := signES256(t, priv, good, clientData)

	object := func(format, stmt, data []byte) []byte {
		return cborKVs(cborText("fmt"), format, cborText("attStmt"), stmt, cborText("authData"), data)
	}
	noneObject := func(data []byte) []byte { return object(cborText("none"), cborMapBytes(), cborBytes(data)) }
	packed := func(stmt ...[]byte) []byte { return object(cborText("packed"), cborKVs(stmt...), cborBytes(good)) }
	alg, sigKey := cborText("alg"), cborText("sig")

	cases := []struct {
		name string
		att  []byte
		want error
	}{
		{"truncated CBOR", []byte{0xa1}, ErrPasskeyMalformedCBOR},
		{"trailing bytes", append(noneObject(good), 0), ErrPasskeyMalformedCBOR},
		{"not a map", cborText("none"), ErrPasskeyMalformedCBOR},
		{"no fmt", cborKVs(cborText("attStmt"), cborMapBytes(), cborText("authData"), cborBytes(good)), ErrPasskeyMalformedCBOR},
		{"fmt not text", object(cborInt(1), cborMapBytes(), cborBytes(good)), ErrPasskeyMalformedCBOR},
		{"no authData", cborKVs(cborText("fmt"), cborText("none"), cborText("attStmt"), cborMapBytes()), ErrPasskeyMalformedCBOR},
		{"authData not bytes", object(cborText("none"), cborMapBytes(), cborText("x")), ErrPasskeyMalformedCBOR},
		{"authData empty", object(cborText("none"), cborMapBytes(), cborBytes(nil)), ErrPasskeyMalformedCBOR},
		{"no attStmt", cborKVs(cborText("fmt"), cborText("none"), cborText("authData"), cborBytes(good)), ErrPasskeyMalformedCBOR},
		{"attStmt not a map", object(cborText("none"), cborInt(1), cborBytes(good)), ErrPasskeyMalformedCBOR},
		{"authData too short", noneObject(good[:36]), ErrPasskeyInvalid},
		{"user not present", noneObject(authData(AuthFlagAttestedCredentialData)), ErrPasskeyUserNotPresent},
		{"no attested credential", noneObject(buildAuthData(rejRPID, AuthFlagUserPresent, 0, [16]byte{}, nil, nil, nil)), ErrPasskeyInvalid},
		{"none with a statement", object(cborText("none"), cborKVs(alg, cborInt(-7)), cborBytes(good)), ErrPasskeyMalformedCBOR},
		{"unknown format", object(cborText("tpm"), cborMapBytes(), cborBytes(good)), ErrPasskeyUnsupportedAlg},
		{"packed with certificate chain", packed(alg, cborInt(-7), sigKey, cborBytes(sig), cborText("x5c"), cborBytes(nil)), ErrPasskeyUnsupportedAlg},
		{"packed with ECDAA", packed(alg, cborInt(-7), sigKey, cborBytes(sig), cborText("ecdaaKeyId"), cborBytes(nil)), ErrPasskeyUnsupportedAlg},
		{"packed without alg", packed(sigKey, cborBytes(sig)), ErrPasskeyMalformedCBOR},
		{"packed alg differs from key", packed(alg, cborInt(COSEAlgRS256), sigKey, cborBytes(sig)), ErrPasskeyUnsupportedAlg},
		{"packed alg not an integer", packed(alg, cborText("ES256"), sigKey, cborBytes(sig)), ErrPasskeyUnsupportedAlg},
		{"packed without sig", packed(alg, cborInt(-7)), ErrPasskeyMalformedCBOR},
		{"packed sig not bytes", packed(alg, cborInt(-7), sigKey, cborText("s")), ErrPasskeyMalformedCBOR},
		{"packed sig empty", packed(alg, cborInt(-7), sigKey, cborBytes(nil)), ErrPasskeyMalformedCBOR},
		{"packed sig wrong", packed(alg, cborInt(-7), sigKey, cborBytes([]byte("nonsense"))), ErrPasskeySignatureInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cred, err := VerifyRegistration(rejOptions(), &PasskeyAttestation{ClientDataJSON: clientData, AttestationObject: tc.att})
			if !errors.Is(err, tc.want) || cred != nil {
				t.Fatalf("got credential %v, error %v; want %v", cred, err, tc.want)
			}
		})
	}
}

func TestVerifyRegistrationRejectsBadRequests(t *testing.T) {
	priv := rejECKey(t, elliptic.P256())
	credID := []byte("credential-id-0123456789")
	data := buildAuthData(rejRPID, AuthFlagUserPresent|AuthFlagAttestedCredentialData, 0, [16]byte{}, credID, encodeCOSEEC2(&priv.PublicKey), nil)
	good := func() *PasskeyAttestation {
		return &PasskeyAttestation{ClientDataJSON: rejClientData(t, WebAuthnTypeCreate), AttestationObject: buildAttestationObjectNone(data)}
	}
	if _, err := VerifyRegistration(rejOptions(), good()); err != nil {
		t.Fatalf("control registration: %v", err)
	}
	cases := []struct {
		name string
		edit func(*PasskeyVerifyOptions, *PasskeyAttestation)
		want error
	}{
		{"no RPID", func(o *PasskeyVerifyOptions, _ *PasskeyAttestation) { o.RPID = "" }, ErrPasskeyInvalid},
		{"no origin", func(o *PasskeyVerifyOptions, _ *PasskeyAttestation) { o.Origin = "" }, ErrPasskeyInvalid},
		{"no challenge", func(o *PasskeyVerifyOptions, _ *PasskeyAttestation) { o.Challenge = nil }, ErrPasskeyInvalid},
		{"other RPID", func(o *PasskeyVerifyOptions, _ *PasskeyAttestation) { o.RPID = "evil.example.com" }, ErrPasskeyRPIDMismatch},
		{"UV required", func(o *PasskeyVerifyOptions, _ *PasskeyAttestation) { o.RequireUserVerification = true }, ErrPasskeyUserNotVerified},
		{"no attestation object", func(_ *PasskeyVerifyOptions, a *PasskeyAttestation) { a.AttestationObject = nil }, ErrPasskeyInvalid},
		{"oversized object", func(_ *PasskeyVerifyOptions, a *PasskeyAttestation) {
			a.AttestationObject = make([]byte, maxCBORInputBytes+1)
		}, ErrPasskeyInvalid},
		{"raw ID of another credential", func(_ *PasskeyVerifyOptions, a *PasskeyAttestation) { a.RawID = []byte("other") }, ErrPasskeyInvalid},
		{"ID of another credential", func(_ *PasskeyVerifyOptions, a *PasskeyAttestation) { a.ID = "b3RoZXI" }, ErrPasskeyInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts, att := rejOptions(), good()
			tc.edit(&opts, att)
			if cred, err := VerifyRegistration(opts, att); !errors.Is(err, tc.want) || cred != nil {
				t.Fatalf("got credential %v, error %v; want %v", cred, err, tc.want)
			}
		})
	}
	if _, err := VerifyRegistration(rejOptions(), nil); !errors.Is(err, ErrPasskeyInvalid) {
		t.Errorf("nil response: got %v", err)
	}
}

func TestParseAuthenticatorDataRejectsBadStructure(t *testing.T) {
	priv := rejECKey(t, elliptic.P256())
	cose := encodeCOSEEC2(&priv.PublicKey)
	const at, ed = AuthFlagAttestedCredentialData, AuthFlagExtensionData
	header := func(flags byte) []byte { return buildAuthData(rejRPID, flags&^(at|ed), 0, [16]byte{}, nil, nil, nil) }
	raw := func(flags byte, tail ...byte) []byte {
		b := header(flags)
		b[32] = flags
		return append(b, tail...)
	}
	attested := func(idLen int, rest ...byte) []byte {
		tail := make([]byte, 16, 18)
		tail = append(tail, byte(idLen>>8), byte(idLen))
		return raw(at, append(tail, rest...)...)
	}
	cases := []struct {
		name string
		data []byte
		want error
	}{
		{"short header", raw(0)[:36], ErrPasskeyInvalid},
		{"oversized", make([]byte, maxCBORInputBytes+1), ErrPasskeyInvalid},
		{"attested data missing", raw(at), ErrPasskeyInvalid},
		{"zero length credential id", attested(0), ErrPasskeyInvalid},
		{"credential id overruns", attested(4, 1, 2), ErrPasskeyInvalid},
		{"key missing", attested(1, 9), ErrPasskeyMalformedCBOR},
		{"key truncated", attested(1, 9, 0xa1), ErrPasskeyMalformedCBOR},
		{"key not a map", attested(1, 9, 0x01), ErrPasskeyMalformedCBOR},
		{"extensions missing", raw(ed), ErrPasskeyMalformedCBOR},
		{"extensions truncated", raw(ed, 0xa1), ErrPasskeyMalformedCBOR},
		{"extensions not a map", raw(ed, 0x01), ErrPasskeyMalformedCBOR},
		{"bytes after extensions", raw(ed, 0xa0, 0x00), ErrPasskeyMalformedCBOR},
		{"unflagged trailing bytes", raw(0, 0x00), ErrPasskeyInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if ad, err := ParseAuthenticatorData(tc.data); !errors.Is(err, tc.want) || ad != nil {
				t.Fatalf("got %v, %v; want %v", ad, err, tc.want)
			}
		})
	}
	ad, err := ParseAuthenticatorData(buildAuthData(rejRPID, at, 7, [16]byte{}, []byte("id"), cose, nil))
	if err != nil || ad.SignCount != 7 || string(ad.CredentialID) != "id" || ad.Algorithm != COSEAlgES256 {
		t.Fatalf("control: got %+v, %v", ad, err)
	}
}

func TestParseAuthenticatorDataRejectsBadPublicKeys(t *testing.T) {
	priv := rejECKey(t, elliptic.P256())
	x, y := priv.X.FillBytes(make([]byte, 32)), priv.Y.FillBytes(make([]byte, 32))
	bigN := new(big.Int).Lsh(big.NewInt(1), 2047)
	n := bigN.Bytes()

	k := func(i int64) []byte { return cborInt(i) }
	b := cborBytes
	ec := func(extra ...[]byte) []byte { return cborKVs(append([][]byte{k(1), k(2), k(3), k(-7)}, extra...)...) }
	rs := func(extra ...[]byte) []byte { return cborKVs(append([][]byte{k(1), k(3), k(3), k(-257)}, extra...)...) }

	cases := []struct {
		name string
		key  []byte
		want error
	}{
		{"no kty", cborKVs(k(3), k(-7)), ErrPasskeyMalformedCBOR},
		{"kty not integer", cborKVs(k(1), cborText("EC"), k(3), k(-7)), ErrPasskeyMalformedCBOR},
		{"no alg", cborKVs(k(1), k(2)), ErrPasskeyMalformedCBOR},
		{"alg not integer", cborKVs(k(1), k(2), k(3), cborText("ES256")), ErrPasskeyMalformedCBOR},
		{"unknown kty", cborKVs(k(1), k(1), k(3), k(-7)), ErrPasskeyUnsupportedAlg},
		{"EC with RSA alg", cborKVs(k(1), k(2), k(3), k(-257)), ErrPasskeyUnsupportedAlg},
		{"RSA with EC alg", cborKVs(k(1), k(3), k(3), k(-7)), ErrPasskeyUnsupportedAlg},
		{"EC no curve", ec(), ErrPasskeyMalformedCBOR},
		{"EC other curve", ec(k(-1), k(2)), ErrPasskeyUnsupportedAlg},
		{"EC curve not integer", ec(k(-1), cborText("P-256")), ErrPasskeyUnsupportedAlg},
		{"EC no x", ec(k(-1), k(1)), ErrPasskeyMalformedCBOR},
		{"EC short x", ec(k(-1), k(1), k(-2), b(x[1:])), ErrPasskeyInvalid},
		{"EC no y", ec(k(-1), k(1), k(-2), b(x)), ErrPasskeyMalformedCBOR},
		{"EC short y", ec(k(-1), k(1), k(-2), b(x), k(-3), b(y[1:])), ErrPasskeyInvalid},
		{"EC point off the curve", ec(k(-1), k(1), k(-2), b(x), k(-3), b(x)), ErrPasskeyInvalid},
		{"RSA no n", rs(), ErrPasskeyMalformedCBOR},
		{"RSA empty n", rs(k(-1), b(nil)), ErrPasskeyInvalid},
		{"RSA no e", rs(k(-1), b(n)), ErrPasskeyMalformedCBOR},
		{"RSA empty e", rs(k(-1), b(n), k(-2), b(nil)), ErrPasskeyInvalid},
		{"RSA e over eight bytes", rs(k(-1), b(n), k(-2), b(make([]byte, 9))), ErrPasskeyInvalid},
		{"RSA 1024-bit modulus", rs(k(-1), b(n[:128]), k(-2), b([]byte{1, 0, 1})), ErrPasskeyInvalid},
		{"RSA e beyond int64", rs(k(-1), b(n), k(-2), b([]byte{0xff, 0, 0, 0, 0, 0, 0, 1})), ErrPasskeyInvalid},
		{"RSA e of one", rs(k(-1), b(n), k(-2), b([]byte{1})), ErrPasskeyInvalid},
		{"RSA even e", rs(k(-1), b(n), k(-2), b([]byte{4})), ErrPasskeyInvalid},
		{"RSA e beyond int32", rs(k(-1), b(n), k(-2), b([]byte{1, 0, 0, 0, 1})), ErrPasskeyInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := buildAuthData(rejRPID, AuthFlagAttestedCredentialData, 0, [16]byte{}, []byte("id"), tc.key, nil)
			if ad, err := ParseAuthenticatorData(data); !errors.Is(err, tc.want) || ad != nil {
				t.Fatalf("got %v, %v; want %v", ad, err, tc.want)
			}
		})
	}
}

func TestDecodeCBORBounds(t *testing.T) {
	rejected := map[string][]byte{
		"empty":                          {},
		"oversized":                      make([]byte, maxCBORInputBytes+1),
		"uint8 argument missing":         {0x18},
		"uint16 argument missing":        {0x19, 0},
		"uint32 argument missing":        {0x1a, 0},
		"uint64 argument missing":        {0x1b, 0},
		"reserved additional info":       {0x1c},
		"reserved info in negative":      {0x3c},
		"negative below int64":           {0x3b, 0x80, 0, 0, 0, 0, 0, 0, 0},
		"bytes length missing":           {0x58},
		"bytes overrun":                  {0x42, 1},
		"text length missing":            {0x78},
		"text overrun":                   {0x62, 'a'},
		"text not UTF-8":                 {0x61, 0xff},
		"array length missing":           {0x98},
		"array overrun":                  {0x82, 1},
		"array element broken":           {0x81, 0x18},
		"map length missing":             {0xb8},
		"map overrun":                    {0xa2, 1, 1},
		"map key broken":                 {0xa1, 0x18, 0x01},
		"map value broken":               {0xa1, 0x01, 0x18},
		"duplicate text key":             {0xa2, 0x61, 'a', 1, 0x61, 'a', 2},
		"duplicate integer key":          {0xa2, 1, 1, 1, 2},
		"tag argument missing":           {0xd8},
		"simple value missing":           {0xf8},
		"two byte simple below 32":       {0xf8, 1},
		"float16 truncated":              {0xf9, 0},
		"float32 truncated":              {0xfa, 0},
		"float64 truncated":              {0xfb, 0},
		"indefinite break":               {0xff},
		"nesting beyond the depth limit": append(bytesOf(0x81, maxCBORDepth+2), 0),
	}
	for name, data := range rejected {
		if v, _, err := decodeCBORItem(data); !errors.Is(err, ErrPasskeyMalformedCBOR) {
			t.Errorf("%s: got %v, %v; want ErrPasskeyMalformedCBOR", name, v, err)
		}
	}

	// Many small items are refused even though no single array is over its limit.
	many := []byte{0x85}
	for range 5 {
		many = append(many, 0x98, 250)
		many = append(many, make([]byte, 250)...)
	}
	if _, _, err := decodeCBORItem(many); !errors.Is(err, ErrPasskeyMalformedCBOR) {
		t.Errorf("total item limit: got %v", err)
	}

	accepted := []struct {
		name string
		data []byte
		want any
	}{
		{"uint16", []byte{0x19, 1, 0}, int64(256)},
		{"uint32", []byte{0x1a, 0, 1, 0, 0}, int64(65536)},
		{"uint64 above int64", []byte{0x1b, 0x80, 0, 0, 0, 0, 0, 0, 0}, uint64(1) << 63},
		{"negative", []byte{0x20}, int64(-1)},
		{"false", []byte{0xf4}, false},
		{"true", []byte{0xf5}, true},
		{"null", []byte{0xf6}, nil},
		{"undefined", []byte{0xf7}, nil},
		{"simple", []byte{0xe1}, byte(1)},
		{"two byte simple", []byte{0xf8, 40}, byte(40)},
		{"float16 kept raw", []byte{0xf9, 1, 2}, []byte{1, 2}},
		{"float32", []byte{0xfa, 0x3f, 0x80, 0, 0}, float32(1)},
		{"float64", []byte{0xfb, 0x7f, 0xf0, 0, 0, 0, 0, 0, 0}, math.Inf(1)},
		{"tag is transparent", []byte{0xc1, 0x02}, int64(2)},
		{"array", []byte{0x82, 1, 2}, []any{int64(1), int64(2)}},
	}
	for _, tc := range accepted {
		got, rest, err := decodeCBORItem(append(tc.data, 0xaa))
		if err != nil || !reflect.DeepEqual(got, tc.want) || len(rest) != 1 {
			t.Errorf("%s: got %#v, rest %d, %v; want %#v", tc.name, got, len(rest), err, tc.want)
		}
	}
}

func bytesOf(b byte, n int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = b
	}
	return out
}

// A stored credential that is inconsistent or too weak must never verify, even
// with an otherwise genuine signature.
func TestVerifyAssertionRejectsBadStoredCredential(t *testing.T) {
	priv := rejECKey(t, elliptic.P256())
	p384 := rejECKey(t, elliptic.P384())
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	clientData := rejClientData(t, WebAuthnTypeGet)
	data := buildAuthData(rejRPID, AuthFlagUserPresent, 0, [16]byte{}, nil, nil, nil)
	resp := func() *PasskeyAssertion {
		return &PasskeyAssertion{RawID: []byte("id"), ClientDataJSON: clientData, AuthenticatorData: data, Signature: signES256(t, priv, data, clientData)}
	}
	ed25519SPKI := []byte{0x30, 0x2a, 0x30, 0x05, 0x06, 0x03, 0x2b, 0x65, 0x70, 0x03, 0x21, 0x00,
		1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32}
	if _, err := x509.ParsePKIXPublicKey(ed25519SPKI); err != nil {
		t.Fatalf("Ed25519 fixture: %v", err)
	}
	offCurve := &ecdsa.PublicKey{Curve: elliptic.P256(), X: big.NewInt(1), Y: big.NewInt(1)}
	weakRSA := &rsa.PublicKey{N: big.NewInt(3233), E: 65537}
	evenRSA := &rsa.PublicKey{N: rsaKey.N, E: 4}
	cose := encodeCOSEEC2(&priv.PublicKey)

	cases := []struct {
		name string
		cred VerifiedCredential
		want error
	}{
		{"no key", VerifiedCredential{}, ErrPasskeyInvalid},
		{"unparsable SPKI", VerifiedCredential{PublicKey: []byte("junk")}, ErrPasskeyInvalid},
		{"unsupported key type", VerifiedCredential{PublicKey: ed25519SPKI}, ErrPasskeyUnsupportedAlg},
		{"truncated COSE", VerifiedCredential{PublicKeyCOSE: []byte{0xa1}}, ErrPasskeyMalformedCBOR},
		{"COSE with trailing bytes", VerifiedCredential{PublicKeyCOSE: append(append([]byte{}, cose...), 0)}, ErrPasskeyMalformedCBOR},
		{"COSE not a key", VerifiedCredential{PublicKeyCOSE: []byte{0x01}}, ErrPasskeyMalformedCBOR},
		{"COSE algorithm contradicts record", VerifiedCredential{PublicKeyCOSE: cose, Algorithm: COSEAlgRS256}, ErrPasskeyUnsupportedAlg},
		{"P-384 key", VerifiedCredential{CryptoPublicKey: &p384.PublicKey}, ErrPasskeyUnsupportedAlg},
		{"point off the curve", VerifiedCredential{CryptoPublicKey: offCurve}, ErrPasskeyInvalid},
		{"EC key labelled RS256", VerifiedCredential{CryptoPublicKey: &priv.PublicKey, Algorithm: COSEAlgRS256}, ErrPasskeyUnsupportedAlg},
		{"short RSA modulus", VerifiedCredential{CryptoPublicKey: weakRSA}, ErrPasskeyInvalid},
		{"even RSA exponent", VerifiedCredential{CryptoPublicKey: evenRSA}, ErrPasskeyInvalid},
		{"RSA key labelled ES256", VerifiedCredential{CryptoPublicKey: &rsaKey.PublicKey, Algorithm: COSEAlgES256}, ErrPasskeyUnsupportedAlg},
		{"signature for another key", VerifiedCredential{CryptoPublicKey: &rsaKey.PublicKey}, ErrPasskeySignatureInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := VerifyAssertion(rejOptions(), &tc.cred, resp())
			if !errors.Is(err, tc.want) || got != nil {
				t.Fatalf("got %v, %v; want %v", got, err, tc.want)
			}
		})
	}

	// A COSE-only record takes its algorithm from the key, and a record without
	// a credential ID reports the one the browser sent.
	got, err := VerifyAssertion(rejOptions(), &VerifiedCredential{PublicKeyCOSE: cose}, resp())
	if err != nil || string(got.CredentialID) != "id" {
		t.Fatalf("COSE-only record: got %+v, %v", got, err)
	}
	// A record with no algorithm takes it from the key type.
	if got, err := VerifyAssertion(rejOptions(), &VerifiedCredential{CryptoPublicKey: &priv.PublicKey}, resp()); err != nil {
		t.Fatalf("record without an algorithm: got %+v, %v", got, err)
	}
}

func TestVerifyAssertionRejectsBadRequests(t *testing.T) {
	priv := rejECKey(t, elliptic.P256())
	clientData := rejClientData(t, WebAuthnTypeGet)
	stored := &VerifiedCredential{CredentialID: []byte("id"), CryptoPublicKey: &priv.PublicKey}
	signed := func(flags byte, count uint32) *PasskeyAssertion {
		data := buildAuthData(rejRPID, flags, count, [16]byte{}, nil, nil, nil)
		return &PasskeyAssertion{ClientDataJSON: clientData, AuthenticatorData: data, Signature: signES256(t, priv, data, clientData)}
	}
	edited := func(edit func(*PasskeyAssertion)) *PasskeyAssertion {
		a := signed(AuthFlagUserPresent, 0)
		edit(a)
		return a
	}
	uv := rejOptions()
	uv.RequireUserVerification = true

	cases := []struct {
		name string
		opts PasskeyVerifyOptions
		resp *PasskeyAssertion
		want error
	}{
		{"nil response", rejOptions(), nil, ErrPasskeyInvalid},
		{"no authenticator data", rejOptions(), edited(func(a *PasskeyAssertion) { a.AuthenticatorData = nil }), ErrPasskeyInvalid},
		{"no signature", rejOptions(), edited(func(a *PasskeyAssertion) { a.Signature = nil }), ErrPasskeyInvalid},
		{"raw ID of another credential", rejOptions(), edited(func(a *PasskeyAssertion) { a.RawID = []byte("x") }), ErrPasskeyInvalid},
		{"ID of another credential", rejOptions(), edited(func(a *PasskeyAssertion) { a.ID = "eA" }), ErrPasskeyInvalid},
		{"registration client data", rejOptions(), edited(func(a *PasskeyAssertion) { a.ClientDataJSON = rejClientData(t, WebAuthnTypeCreate) }), ErrPasskeyInvalid},
		{"short authenticator data", rejOptions(), edited(func(a *PasskeyAssertion) { a.AuthenticatorData = a.AuthenticatorData[:36] }), ErrPasskeyInvalid},
		{"other relying party", rejOptions(), edited(func(a *PasskeyAssertion) {
			a.AuthenticatorData = buildAuthData("evil.example.com", AuthFlagUserPresent, 0, [16]byte{}, nil, nil, nil)
		}), ErrPasskeyRPIDMismatch},
		{"user not present", rejOptions(), signed(0, 0), ErrPasskeyUserNotPresent},
		{"user not verified", uv, signed(AuthFlagUserPresent, 0), ErrPasskeyUserNotVerified},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := VerifyAssertion(tc.opts, stored, tc.resp)
			if !errors.Is(err, tc.want) || got != nil {
				t.Fatalf("got %v, %v; want %v", got, err, tc.want)
			}
		})
	}
	if _, err := VerifyAssertion(rejOptions(), nil, signed(AuthFlagUserPresent, 0)); !errors.Is(err, ErrPasskeyInvalid) {
		t.Errorf("nil stored credential: got %v", err)
	}
}

// resolveStoredPublicKey keeps the algorithm and key type consistent, so these
// mismatches cannot arrive through VerifyAssertion; the signature check still
// refuses them on its own.
func TestVerifyWebAuthnSignatureRefusesKeyTypeMismatch(t *testing.T) {
	priv := rejECKey(t, elliptic.P256())
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	data, clientData := []byte("data"), []byte("{}")
	sig := signES256(t, priv, data, clientData)
	for name, err := range map[string]error{
		"ES256 with an RSA key":  verifyWebAuthnSignature(&rsaKey.PublicKey, COSEAlgES256, data, clientData, sig),
		"RS256 with an EC key":   verifyWebAuthnSignature(&priv.PublicKey, COSEAlgRS256, data, clientData, sig),
		"unknown algorithm":      verifyWebAuthnSignature(&priv.PublicKey, -8, data, clientData, sig),
		"ES256 on another curve": verifyWebAuthnSignature(&rejECKey(t, elliptic.P384()).PublicKey, COSEAlgES256, data, clientData, sig),
	} {
		if !errors.Is(err, ErrPasskeyUnsupportedAlg) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}
