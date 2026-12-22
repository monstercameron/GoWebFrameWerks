package auth

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestPasskeyPRFJSONIsTheWebAuthnForm(t *testing.T) {
	// 0xfb 0xff encodes differently in base64 and base64url.
	in := PasskeyRequestOptions{
		Challenge:       make([]byte, 32),
		PRF:             &PasskeyPRF{First: []byte{0xfb, 0xff}, Second: []byte("two")},
		PRFByCredential: map[string]PasskeyPRF{"Y3JlZA": {First: []byte("one")}},
	}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"prf":{"first":"-_8","second":"dHdv"}`, `"prfByCredential":{"Y3JlZA":{"first":"b25l"}}`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("options JSON: got %s, want it to contain %s", raw, want)
		}
	}
	var out PasskeyRequestOptions
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if out.PRF == nil || !bytes.Equal(out.PRF.First, in.PRF.First) || !bytes.Equal(out.PRF.Second, in.PRF.Second) ||
		!bytes.Equal(out.PRFByCredential["Y3JlZA"].First, []byte("one")) {
		t.Error("PRF inputs did not survive a JSON round trip")
	}

	// Options without PRF keep the JSON they had.
	if raw, _ = json.Marshal(PasskeyCreateOptions{}); strings.Contains(string(raw), "prf") {
		t.Errorf("options without PRF: got %s, want no prf member", raw)
	}
	// An empty value asks only for support and stays present.
	if raw, _ = json.Marshal(PasskeyCreateOptions{PRF: &PasskeyPRF{}}); !strings.Contains(string(raw), `"prf":{}`) {
		t.Errorf("options with empty PRF: got %s, want prf {}", raw)
	}
}

func TestPasskeyPRFUnmarshal(t *testing.T) {
	var got PasskeyPRF
	if err := json.Unmarshal([]byte(" { \"second\" : \"dHdv\" ,\n\t\"first\": \"b25l\" } "), &got); err != nil {
		t.Fatal(err)
	}
	if string(got.First) != "one" || string(got.Second) != "two" {
		t.Errorf("got first %q second %q, want one and two", got.First, got.Second)
	}
	for _, bad := range []string{
		`[]`, `"b25l"`, `7`, `{"first":7}`, `{"first":null}`, `{"first":["b25l"]}`, `{"third":"b25l"}`,
		`{"first":"b25"}{`, `{"first":"+/8"}`, `{"first":"dHdvMg=="}`, `{"first":"a,b"}`,
	} {
		p := PasskeyPRF{First: []byte("kept")}
		if err := p.UnmarshalJSON([]byte(bad)); !errors.Is(err, ErrPasskeyInvalid) {
			t.Errorf("%s: got %v, want ErrPasskeyInvalid", bad, err)
		}
		if string(p.First) != "kept" {
			t.Errorf("%s: the value changed on error", bad)
		}
	}
	for _, short := range []string{``, `{`, `}`, `"`, `{"first":"}`} {
		if err := new(PasskeyPRF).UnmarshalJSON([]byte(short)); !errors.Is(err, ErrPasskeyInvalid) {
			t.Errorf("%q: got %v, want ErrPasskeyInvalid", short, err)
		}
	}
}

func TestPasskeyPRFResultsStayOutOfTextAndJSON(t *testing.T) {
	key := bytes.Repeat([]byte{0xa7, 0x3e}, 16)
	prf := &PasskeyPRF{First: key, Second: key, result: true}
	created := PasskeyAttestation{ID: "a", PRFEnabled: true, PRF: prf}
	signedIn := PasskeyAssertion{ID: "b", PRFEnabled: true, PRF: prf}

	var text strings.Builder
	for _, v := range []any{created, &created, signedIn, &signedIn} {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("marshal %T: %v", v, err)
		}
		if !strings.Contains(string(raw), `"prfEnabled":true`) || strings.Contains(string(raw), `"prf"`) || strings.Contains(string(raw), `"PRF"`) {
			t.Errorf("%T JSON: got %s, want prfEnabled and no results", v, raw)
		}
		text.Write(raw)
	}
	raw, err := json.Marshal(prf)
	if !errors.Is(err, errPasskeyPRFSecret) || len(raw) != 0 {
		t.Errorf("marshal results: got %v, want errPasskeyPRFSecret", err)
	}
	text.WriteString(fmt.Sprint(err))
	for _, v := range []any{prf, *prf, created, &created, signedIn, &signedIn} {
		text.WriteString(fmt.Sprintf("%v %+v %#v %s %q %x %X\n", v, v, v, v, v, v, v))
	}
	got := strings.ToLower(text.String())
	for _, form := range []string{
		string(key[:2]), fmt.Sprintf("%x", key[:4]), "167 62", "0xa7, 0x3e",
		strings.ToLower(base64.RawStdEncoding.EncodeToString(key[:6])),
	} {
		if strings.Contains(got, form) {
			t.Errorf("a PRF result is in the output as %q", form)
		}
	}
	if !strings.Contains(got, "redacted") {
		t.Error("printed results do not say that they are redacted")
	}
}

func TestPasskeyPRFValidation(t *testing.T) {
	salt := PasskeyPRF{First: []byte("s")}
	noFirst := PasskeyPRF{Second: []byte("s")}
	id := []byte("cred-1")
	allow := []PasskeyDescriptor{{ID: id}}
	key := EncodeBase64URL(id)

	for _, tc := range []struct {
		name string
		prf  *PasskeyPRF
		ok   bool
	}{
		{"none", nil, true}, {"support only", &PasskeyPRF{}, true}, {"first", &salt, true}, {"second alone", &noFirst, false},
	} {
		err := ValidatePasskeyCreateOptions(PasskeyCreateOptions{
			RP: PasskeyRP{Name: "x"}, User: PasskeyUser{ID: []byte("1"), Name: "a"}, Challenge: make([]byte, 32), PRF: tc.prf,
		})
		if (err == nil) != tc.ok || (err != nil && !errors.Is(err, ErrPasskeyInvalid)) {
			t.Errorf("create, %s: got %v, want ok %v", tc.name, err, tc.ok)
		}
	}
	for _, tc := range []struct {
		name  string
		prf   *PasskeyPRF
		by    map[string]PasskeyPRF
		allow []PasskeyDescriptor
		ok    bool
	}{
		{"none", nil, nil, nil, true},
		{"first", &salt, nil, nil, true},
		{"no inputs", &PasskeyPRF{}, nil, nil, false},
		{"second alone", &noFirst, nil, nil, false},
		{"by credential", nil, map[string]PasskeyPRF{key: salt}, allow, true},
		{"by credential without a list", nil, map[string]PasskeyPRF{key: salt}, nil, false},
		{"by unknown credential", nil, map[string]PasskeyPRF{"b3RoZXI": salt}, allow, false},
		{"by empty key", nil, map[string]PasskeyPRF{"": salt}, allow, false},
		{"by raw key", nil, map[string]PasskeyPRF{string(id): salt}, allow, false},
		{"by credential without inputs", nil, map[string]PasskeyPRF{key: {}}, allow, false},
	} {
		err := ValidatePasskeyRequestOptions(PasskeyRequestOptions{
			Challenge: make([]byte, 32), PRF: tc.prf, PRFByCredential: tc.by, AllowCredentials: tc.allow,
		})
		if (err == nil) != tc.ok || (err != nil && !errors.Is(err, ErrPasskeyInvalid)) {
			t.Errorf("request, %s: got %v, want ok %v", tc.name, err, tc.ok)
		}
	}
}
