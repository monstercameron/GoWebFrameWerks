//go:build !js || !wasm

package rx_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func FuzzPersistBagWireRoundTrip(f *testing.F) {
	seeds := []struct{ k, v string }{
		{"", ""},
		{"a", "hello"},
		{"href", "javascript:alert(1)"},
		{"attr", `<img src=x onerror="alert(1)">`},
		{"</script>", `</script><script>alert(1)</script>`},
		{"</style>", `</style><script>alert(1)</script>`},
		{"sep", "a\u2028b\u2029c"},
		{"ctrl", "\x00\x01\b\f\n\r\t\x1f"},
		{"unicode", "café 🚀 日本語"},
		{"bad_utf8", "\xc0\xaf\xff\xfe\xe2\x82\xf0\x9f\x9a"},
		{"quotes", `"k"\"\\`},
		{"huge", strings.Repeat("x<&>\u2028", 512)},
	}
	for _, s := range seeds {
		f.Add(s.k, s.v)
	}

	f.Fuzz(func(t *testing.T, k, v string) {
		src := rx.NewPersistBag()
		src.SetRaw(k, v)

		wire := src.EncodeWire()
		for _, forbidden := range []string{"<", ">", "&", "</script", "</style", "\u2028", "\u2029"} {
			if strings.Contains(wire, forbidden) {
				t.Fatalf("EncodeWire leaked %q for (%q,%q): %s", forbidden, k, v, wire)
			}
		}
		for i := range len(wire) {
			if wire[i] < 0x20 {
				t.Fatalf("EncodeWire leaked control byte 0x%02x", wire[i])
			}
		}

		dst := rx.NewPersistBag()
		if err := dst.DecodeWire(wire); err != nil {
			t.Fatalf("DecodeWire failed on EncodeWire output: %v (wire=%q)", err, wire)
		}

		// Idempotence and exact round-trip for valid UTF-8 inputs.
		// For invalid UTF-8 inputs, EncodeWire replaces invalid bytes with \ufffd,
		// which decodes to valid U+FFFD and re-encodes canonically on the next pass.
		wire2 := dst.EncodeWire()
		if utf8.ValidString(k) && utf8.ValidString(v) {
			if wire2 != wire {
				t.Fatalf("EncodeWire not idempotent for valid UTF-8: got %q, want %q", wire2, wire)
			}
			got, ok := dst.GetRaw(k)
			if !ok || got != v {
				t.Fatalf("valid UTF-8 round-trip mismatch: got (%q, %v), want (%q, true)", got, ok, v)
			}
			return
		}
		dst2 := rx.NewPersistBag()
		if err := dst2.DecodeWire(wire2); err != nil {
			t.Fatalf("DecodeWire failed on canonicalized wire: %v (wire2=%q)", err, wire2)
		}
		if wire3 := dst2.EncodeWire(); wire3 != wire2 {
			t.Fatalf("EncodeWire not idempotent after UTF-8 replacement: got %q, want %q", wire3, wire2)
		}
	})
}

func FuzzPersistBagDecodeWire(f *testing.F) {
	seeds := []string{
		"",
		"{}",
		"  { }  ",
		`{"a":"b"}`,
		`{"a":"1","a":"2"}`,
		`{"a":"\u003c\u003e\u0026\u2028\u2029"}`,
		`{"rocket":"\ud83d\ude80"}`,
		`{"rocket":"\uD83D\uDE80"}`,
		`{"lone_hi":"\ud800"}`,
		`{"lone_lo":"\udc00"}`,
		`{"bad_tail":"\ud800\uZZZZ"}`,
		`{"hi_hi":"\ud800\ud800"}`,
		`{"slash":"a\/b"}`,
		`{"a":123}`,
		`{"a":"b",}`,
		`{"a":"b"} trailing`,
		`{"a":"unterminated`,
		"{\"a\":\"\x00\"}",
		"{\"a\":\"\xc0\xaf\xff\"}",
		`{"a":{"b":"c"}}`,
		`{"k":"\x41"}`,
		`{"k":"\u000g"}`,
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, raw string) {
		bag := rx.NewPersistBag()
		bag.SetRaw("sentinel", "keep")

		err := bag.DecodeWire(raw)
		if err != nil {
			// Atomicity: failed decode must never mutate existing entries.
			if got, ok := bag.GetRaw("sentinel"); !ok || got != "keep" || bag.Len() != 1 {
				t.Fatalf("failed DecodeWire mutated bag: len=%d sentinel=(%q,%v)", bag.Len(), got, ok)
			}
			return
		}

		// Re-encoding any accepted payload must never emit unsafe HTML script tokens or control bytes.
		wire := bag.EncodeWire()
		for _, forbidden := range []string{"<", ">", "&", "</script", "</style", "\u2028", "\u2029"} {
			if strings.Contains(wire, forbidden) {
				t.Fatalf("re-encoded wire leaked %q: %s", forbidden, wire)
			}
		}
		for i := range len(wire) {
			if wire[i] < 0x20 {
				t.Fatalf("re-encoded wire leaked control byte 0x%02x", wire[i])
			}
		}
	})
}
