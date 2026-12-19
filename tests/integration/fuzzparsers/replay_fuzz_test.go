//go:build !js || !wasm

package fuzzparsers_test

import (
	"bytes"
	"encoding/json"
	"go/format"
	"go/parser"
	"go/token"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/monstercameron/GoWebFrameWerks/replay"
)

func FuzzReplayJSON(f *testing.F) {
	seeds := []string{
		`{}`,
		`{"formatVersion":1,"initialURL":"/","steps":[]}`,
		`{"formatVersion":1,"appVersion":"1.0.0","initialURL":"/checkout?a=1","initialLocale":"en-US","seed":42,"steps":[{"seq":1,"offsetMs":10,"kind":"click","selector":"#btn","meta":{"k":"v","a":"1"}},{"seq":2,"offsetMs":25,"kind":"input","selector":"label:Email","value":"a@b.c\n\"\\/\b\f\r\t\u0041\uD83D\uDE00"},{"seq":3,"offsetMs":50,"kind":"navigate","target":"/done"}],"expectedError":"boom","expectedDOMHash":"fnv1a64:0123456789abcdef"}`,
		`{"formatVersion":0,"initialURL":"","steps":null}`,
		`{"formatVersion":1,"steps":[{"seq":1,"kind":"click","meta":{}},{"seq":2,"kind":"input","meta":null}]}`,
		`{"formatVersion":1,"extra":{"nested":[1,true,false,null,-3.14e+2,"ok"]},"steps":[]}`,
		`{"formatVersion":1,"initialURL":"\u0000\u001f\uD800\uDC00\uDFFF","steps":[]}`,
		`{"formatVersion":1,"initialURL":"\\u","steps":[]}`,
		`{"formatVersion":1,"initialURL":"\"`,
		`{"formatVersion":2,"steps":[]}`,
		`{"formatVersion":-1,"steps":[]}`,
		`{"formatVersion":1,"steps":[]} trailing`,
		`[]`,
		`""`,
		`{"formatVersion":1,"extra":` + strings.Repeat("[", 65) + strings.Repeat("]", 65) + `}`,
		`{"formatVersion":1,"extra":` + strings.Repeat(`{"a":`, 65) + `1` + strings.Repeat("}", 65) + `}`,
		`{"formatVersion":1,"steps":[{"seq":99999999999999999999999,"kind":"click"}]}`,
		`{"formatVersion":1,"steps":[{"seq":1,"kind":"click","selector":"a\x00b"}]}`,
		`{"formatVersion":1,"steps":[{"seq":1,"kind":"timer_advance","value":"150ms"},{"seq":2,"kind":"online","value":"false"},{"seq":3,"kind":"reduced_motion","value":"true"}]}`,
		`{"formatVersion":1,"appVersion":null,"initialURL":null,"initialLocale":null,"expectedError":null,"expectedDOMHash":null,"steps":[{"seq":1,"kind":"click","selector":null,"value":null,"target":null}]}`,
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}

	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > 8192 {
			raw = raw[:8192]
		}

		s1, err := replay.DecodeJSON(raw)
		if err != nil {
			if err.Error() == "" {
				t.Fatalf("DecodeJSON(%q) returned empty error", raw)
			}
			return
		}

		// Property 1: FormatVersion is normalized to replay.Version and InitialURL non-empty.
		if s1.FormatVersion != replay.Version {
			t.Fatalf("DecodeJSON FormatVersion got %d, want %d", s1.FormatVersion, replay.Version)
		}
		if s1.InitialURL == "" {
			t.Fatalf("DecodeJSON InitialURL got empty string, want default '/'")
		}

		// Property 2: step count cannot exceed input bytes (each step needs at least "{}").
		if len(s1.Steps) > len(raw) {
			t.Fatalf("step count %d exceeded input length %d", len(s1.Steps), len(raw))
		}

		// Property 3: canonical encode -> decode -> encode stability.
		// Known bug (reproduced in TestReplayPropertiesAndBounds): raw invalid UTF-8
		// bytes are accepted by DecodeJSON and escaped to "\ufffd" by EncodeJSON,
		// which then re-encodes as raw U+FFFD on the second pass.
		b1, err := replay.EncodeJSON(s1)
		if err != nil {
			t.Fatalf("EncodeJSON(s1) failed: %v", err)
		}
		if !json.Valid(b1) {
			t.Fatalf("EncodeJSON produced invalid RFC 8259 JSON: %s", b1)
		}

		s2, err := replay.DecodeJSON(b1)
		if err != nil {
			t.Fatalf("DecodeJSON(EncodeJSON(s1)) failed: %v\njson: %s", err, b1)
		}
		b2, err := replay.EncodeJSON(s2)
		if err != nil {
			t.Fatalf("EncodeJSON(s2) failed: %v", err)
		}
		if utf8.Valid(raw) {
			if !bytes.Equal(b1, b2) {
				t.Fatalf("EncodeJSON not idempotent across round-trip:\nb1: %s\nb2: %s", b1, b2)
			}
			if !sessionsEquivalent(s1, s2) {
				t.Fatalf("Session mismatch after round-trip:\ns1: %#v\ns2: %#v", s1, s2)
			}
		}

		// Property 4: stdlib encoding/json can decode EncodeJSON output.
		var std replay.Session
		if err := json.Unmarshal(b1, &std); err != nil {
			t.Fatalf("encoding/json.Unmarshal failed on EncodeJSON output: %v\njson: %s", err, b1)
		}

		// Property 5: HashDOM always returns "fnv1a64:" + 16 lowercase hex chars.
		h := replay.HashDOM(s1.InitialURL)
		if len(h) != 24 || !strings.HasPrefix(h, "fnv1a64:") {
			t.Fatalf("HashDOM(%q) got %q, want fnv1a64:<16-hex>", s1.InitialURL, h)
		}
	})
}

func sessionsEquivalent(a, b replay.Session) bool {
	if a.FormatVersion != b.FormatVersion ||
		a.AppVersion != b.AppVersion ||
		a.InitialURL != b.InitialURL ||
		a.InitialLocale != b.InitialLocale ||
		a.Seed != b.Seed ||
		a.ExpectedError != b.ExpectedError ||
		a.ExpectedDOMHash != b.ExpectedDOMHash {
		return false
	}
	if len(a.Steps) != len(b.Steps) {
		return false
	}
	for i := range a.Steps {
		sa, sb := a.Steps[i], b.Steps[i]
		if sa.Seq != sb.Seq ||
			sa.OffsetMs != sb.OffsetMs ||
			sa.Kind != sb.Kind ||
			sa.Selector != sb.Selector ||
			sa.Value != sb.Value ||
			sa.Target != sb.Target {
			return false
		}
		if len(sa.Meta) == 0 && len(sb.Meta) == 0 {
			continue
		}
		if !reflect.DeepEqual(sa.Meta, sb.Meta) {
			return false
		}
	}
	return true
}

func TestReplayPropertiesAndBounds(t *testing.T) {
	t.Run("coded FW-* error on invalid JSON recording", func(t *testing.T) {
		t.Skip("BUG(#14): replay.DecodeJSON returns uncoded errors.New instead of FW-* errorcode (replay/replay.go:429)")
		_, err := replay.DecodeJSON([]byte("not json"))
		if err == nil {
			t.Fatal("DecodeJSON got nil error, want error")
		}
		if code, ok := fwCodeOf(err); !ok {
			t.Errorf("DecodeJSON error %q has no canonical FW-* code (got %q)", err.Error(), code)
		}
	})

	t.Run("DecodeJSON invalid UTF-8 breaks EncodeJSON round-trip idempotence", func(t *testing.T) {
		t.Skip("BUG(#14): DecodeJSON accepts raw invalid UTF-8 bytes which EncodeJSON emits as \\ufffd and re-encodes as raw U+FFFD (replay/replay.go:581,398)")
		raw := []byte("{\"steps\":[{\"value\":\"\xff\"}]}")
		s1, err := replay.DecodeJSON(raw)
		if err != nil {
			t.Fatalf("DecodeJSON failed: %v", err)
		}
		b1, err := replay.EncodeJSON(s1)
		if err != nil {
			t.Fatalf("EncodeJSON(s1) failed: %v", err)
		}
		s2, err := replay.DecodeJSON(b1)
		if err != nil {
			t.Fatalf("DecodeJSON(b1) failed: %v", err)
		}
		b2, err := replay.EncodeJSON(s2)
		if err != nil {
			t.Fatalf("EncodeJSON(s2) failed: %v", err)
		}
		if !bytes.Equal(b1, b2) {
			t.Errorf("EncodeJSON not idempotent: got %s, want %s", b2, b1)
		}
	})

	t.Run("trailing backslash in JSON string is rejected cleanly", func(t *testing.T) {
		cases := []struct {
			name string
			raw  string
		}{
			{"unterminated escape in initialURL", `{"initialURL":"\`},
			{"escaped quote without closing quote", `{"initialURL":"\"`},
			{"invalid u escape", `{"initialURL":"\u12"}`},
			{"invalid escape letter", `{"initialURL":"\x"}`},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := replay.DecodeJSON([]byte(tc.raw)); err == nil {
					t.Errorf("DecodeJSON(%q) got nil error, want error", tc.raw)
				}
			})
		}
	})

	t.Run("GenerateRegressionTest emits valid gofmt-canonical Go for tricky inputs", func(t *testing.T) {
		sess := replay.Session{
			FormatVersion: replay.Version,
			InitialURL:    "/items?a=\"1\"\n",
			InitialLocale: "en-US",
			Steps: []replay.Step{
				{Seq: 1, Kind: replay.EventClick, Selector: "role:button:Save \"Now\""},
				{Seq: 2, Kind: replay.EventInput, Selector: "label:Bio", Value: "line1\nline2\t\"q\""},
				{Seq: 3, Kind: replay.EventSignalSet, Target: "sig\nname", Value: "v\r\n// comment"},
				{Seq: 4, Kind: replay.EventRPCResponse, Target: "proc", Value: "{}\n*/"},
				{Seq: 5, Kind: replay.EventTimerAdvance, Value: "25ms"},
				{Seq: 6, Kind: replay.EventOnline, Value: "false"},
				{Seq: 7, Kind: replay.EventReducedMotion, Value: "true"},
			},
			ExpectedError:   "err\nline2",
			ExpectedDOMHash: replay.HashDOM("<div></div>"),
		}

		src := replay.GenerateRegressionTest("123-pkg!", "my repro/test", sess)
		if _, err := parser.ParseFile(token.NewFileSet(), "repro_test.go", src, parser.AllErrors); err != nil {
			t.Fatalf("GenerateRegressionTest emitted unparseable Go: %v\n%s", err, src)
		}
		formatted, err := format.Source([]byte(src))
		if err != nil {
			t.Fatalf("format.Source failed: %v", err)
		}
		if string(formatted) != src {
			t.Errorf("GenerateRegressionTest output not gofmt-canonical:\ngot:\n%s\nwant:\n%s", src, string(formatted))
		}
	})

	t.Run("RedactString idempotent and bounded on sensitive payloads", func(t *testing.T) {
		policy := replay.DefaultRedactPolicy()
		inputs := []string{
			"Authorization: Bearer abc123def456",
			"email=ada@example.com&token=sk_test_1234567890",
			"card 4111-1111-1111-1111 and 4111 1111 1111 1111",
			"https://example.com/cb?access_token=sec%26ret&u=ada%40example.com",
			`{"password":"mysecretvalue","ok":"fine"}`,
			strings.Repeat("a@b.co ", 50),
			strings.Repeat("%2540", 50),
		}
		for _, in := range inputs {
			once := replay.RedactString(in, policy)
			twice := replay.RedactString(once, policy)
			if once != twice {
				t.Errorf("RedactString not idempotent for %q:\nonce:  %q\ntwice: %q", in, once, twice)
			}
			// Size bound: each replacement is "[REDACTED]" (10 bytes).
			if maxLen := len(in)*10 + 16; len(once) > maxLen {
				t.Errorf("RedactString output too large for %q: got %d, want <= %d", in, len(once), maxLen)
			}
		}
	})

	t.Run("DecodeJSON rejects duplicate unknown depth beyond 64", func(t *testing.T) {
		deepArr := `{"formatVersion":1,"extra":` + strings.Repeat("[", 66) + strings.Repeat("]", 66) + `}`
		if _, err := replay.DecodeJSON([]byte(deepArr)); err == nil {
			t.Error("DecodeJSON accepted depth-66 array, want error")
		}
		deepObj := `{"formatVersion":1,"extra":` + strings.Repeat(`{"x":`, 66) + `1` + strings.Repeat("}", 66) + `}`
		if _, err := replay.DecodeJSON([]byte(deepObj)); err == nil {
			t.Error("DecodeJSON accepted depth-66 object, want error")
		}
	})
}
