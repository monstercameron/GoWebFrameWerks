package replay

import (
	"strings"
	"testing"
)

// TestDecodeJSONRejectsMalformedInput drives every syntax error path of the
// hand-written decoder. Each input is invalid JSON or invalid for a session.
func TestDecodeJSONRejectsMalformedInput(t *testing.T) {
	tests := []struct {
		name string
		in   string
	}{
		{"empty input", ``},
		{"array instead of object", `[]`},
		{"missing colon after key", `{"formatVersion" 1}`},
		{"non-string key", `{1:2}`},
		{"unclosed session object", `{"formatVersion":1`},
		{"trailing data after object", `{"formatVersion":1} x`},
		{"trailing comma in session", `{"formatVersion":1,}`},
		{"future format version", `{"formatVersion":99}`},
		{"negative format version", `{"formatVersion":-1}`},
		{"string where integer expected", `{"formatVersion":"1"}`},
		{"fractional integer", `{"formatVersion":1.5}`},
		{"integer overflow", `{"formatVersion":99999999999999999999999}`},
		{"number where string expected", `{"appVersion":5}`},
		{"bad null literal", `{"appVersion":nul}`},
		{"invalid escape", `{"appVersion":"a\qb"}`},
		{"non-hex unicode escape", `{"appVersion":"a\u12G4"}`},
		{"raw newline in string", "{\"appVersion\":\"a\nb\"}"},
		{"unterminated string", `{"appVersion":"abc`},
		{"steps is not an array", `{"steps":{}}`},
		{"step is not an object", `{"steps":[1]}`},
		{"missing colon in step", `{"steps":[{"seq" 1}]}`},
		{"unclosed step", `{"steps":[{"seq":1]}`},
		{"step with bad key", `{"steps":[{1:2}]}`},
		{"meta is not an object", `{"steps":[{"meta":[1]}]}`},
		{"missing colon in meta", `{"steps":[{"meta":{"a" "b"}}]}`},
		{"missing comma in meta", `{"steps":[{"meta":{"a":"b" "c":"d"}}]}`},
		{"unknown key with unterminated array", `{"extra":[1,}`},
		{"unknown key with bad number", `{"extra":-}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if sess, err := DecodeJSON([]byte(tc.in)); err == nil {
				t.Fatalf("DecodeJSON(%q) = %+v, want an error", tc.in, sess)
			}
		})
	}
}

// TestDecodeJSONAcceptsEveryField checks each session and step field, unknown
// keys of every JSON shape, and the string escapes the encoder can produce.
func TestDecodeJSONAcceptsEveryField(t *testing.T) {
	in := `{
	  "formatVersion": 1,
	  "appVersion": "v1.2",
	  "initialURL": "/start",
	  "initialLocale": "ar",
	  "seed": -7,
	  "steps": [
	    {"seq": 1, "offsetMs": 5, "kind": "click", "selector": "#b", "value": null,
	     "target": "x", "meta": {"k": "v", "n": null}, "ignored": {"a": [1, 2.5e3, true, false, null]}}
	  ],
	  "expectedError": "boom",
	  "expectedDOMHash": "abc",
	  "extra": {"nested": [-0.5E+3, "s", {}], "empty": []}
	}`
	sess, err := DecodeJSON([]byte(in))
	if err != nil {
		t.Fatalf("DecodeJSON: %v", err)
	}
	if sess.FormatVersion != 1 || sess.AppVersion != "v1.2" || sess.InitialURL != "/start" || sess.InitialLocale != "ar" || sess.Seed != -7 {
		t.Fatalf("session fields: got %+v", sess)
	}
	if sess.ExpectedError != "boom" || sess.ExpectedDOMHash != "abc" {
		t.Fatalf("expectation fields: got error %q hash %q", sess.ExpectedError, sess.ExpectedDOMHash)
	}
	if len(sess.Steps) != 1 {
		t.Fatalf("got %d steps, want 1", len(sess.Steps))
	}
	st := sess.Steps[0]
	if st.Seq != 1 || st.OffsetMs != 5 || st.Kind != EventClick || st.Selector != "#b" || st.Target != "x" || st.Value != "" {
		t.Fatalf("step fields: got %+v", st)
	}
	if st.Meta["k"] != "v" || st.Meta["n"] != "" {
		t.Fatalf("step meta: got %v", st.Meta)
	}
}

func TestDecodeJSONDefaults(t *testing.T) {
	sess, err := DecodeJSON([]byte(`{}`))
	if err != nil {
		t.Fatalf("DecodeJSON(empty object): %v", err)
	}
	if sess.FormatVersion != Version {
		t.Fatalf("FormatVersion = %d, want the current format %d", sess.FormatVersion, Version)
	}
	for _, in := range []string{`{"steps":null}`, `{"steps":[]}`, `{"steps":[{}]}`, `{"steps":[{},{"meta":{}}]}`} {
		if _, err := DecodeJSON([]byte(in)); err != nil {
			t.Fatalf("DecodeJSON(%s): %v", in, err)
		}
	}
}

// TestDecodeJSONStringEscapes covers each JSON escape, a surrogate pair, and
// lone surrogates.
func TestDecodeJSONStringEscapes(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"simple escapes", `"\" \\ \/ \b \f \n \r \t"`, "\" \\ / \b \f \n \r \t"},
		{"unicode escape", `"\u0041\u00e9"`, "Aé"},
		{"surrogate pair", `"\ud83d\ude00"`, "\U0001F600"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sess, err := DecodeJSON([]byte(`{"appVersion":` + tc.in + `}`))
			if err != nil {
				t.Fatalf("DecodeJSON: %v", err)
			}
			if sess.AppVersion != tc.want {
				t.Fatalf("AppVersion = %q, want %q", sess.AppVersion, tc.want)
			}
		})
	}
	// A lone surrogate is not valid text; the decoder writes U+FFFD for it and
	// keeps the characters after it.
	for in, want := range map[string]string{`"\ud83d"`: "\uFFFD", `"\ud83d\u0041"`: "\uFFFDA"} {
		sess, err := DecodeJSON([]byte(`{"appVersion":` + in + `}`))
		if err != nil {
			t.Fatalf("DecodeJSON(%s): %v", in, err)
		}
		if sess.AppVersion != want {
			t.Fatalf("DecodeJSON(%s) AppVersion = %q, want %q", in, sess.AppVersion, want)
		}
	}
}

// TestEncodeDecodeRoundTripHostileStrings encodes strings with every class of
// character the encoder escapes and checks that decoding returns them unchanged.
func TestEncodeDecodeRoundTripHostileStrings(t *testing.T) {
	hostile := "quote\" back\\ ctl\x01\x1f tab\t nl\n cr\r \u2028\u2029 emoji\U0001F600 " + strings.Repeat("x", 300)
	sess := Session{
		AppVersion:      hostile,
		InitialURL:      "/p?q=<script>",
		InitialLocale:   "en",
		ExpectedError:   hostile,
		ExpectedDOMHash: "00ff",
		Seed:            1 << 40,
		Steps: []Step{{
			Seq:      1,
			OffsetMs: 12,
			Kind:     EventInput,
			Selector: "#name",
			Value:    hostile,
			Target:   "t",
			Meta:     map[string]string{"k\"": "v\\", "u": "\u00fc"},
		}},
	}
	raw, err := EncodeJSON(sess)
	if err != nil {
		t.Fatalf("EncodeJSON: %v", err)
	}
	got, err := DecodeJSON(raw)
	if err != nil {
		t.Fatalf("DecodeJSON(EncodeJSON(...)): %v\n%s", err, raw)
	}
	if got.AppVersion != hostile || got.ExpectedError != hostile || got.Seed != sess.Seed {
		t.Fatalf("session round trip: got app %q error %q seed %d", got.AppVersion, got.ExpectedError, got.Seed)
	}
	if len(got.Steps) != 1 || got.Steps[0].Value != hostile || got.Steps[0].Meta["k\""] != "v\\" || got.Steps[0].Meta["u"] != "\u00fc" {
		t.Fatalf("step round trip: got %+v", got.Steps)
	}
}

func TestEncodeJSONRejectsUnsupportedVersion(t *testing.T) {
	for _, v := range []int{-1, Version + 1} {
		if _, err := EncodeJSON(Session{FormatVersion: v}); err == nil {
			t.Fatalf("EncodeJSON(FormatVersion=%d): got nil error", v)
		}
	}
}
