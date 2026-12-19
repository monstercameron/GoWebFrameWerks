package rx_test

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestUnitPersistBagEdgesAndCopies(t *testing.T) {
	t.Parallel()

	t.Run("empty non-nil bag", func(t *testing.T) {
		b := rx.NewPersistBag()
		if got := b.Entries(); got != nil {
			t.Fatalf("got %v, want nil", got)
		}
		if got := b.EncodeWire(); got != "{}" {
			t.Fatalf("got %q, want %q", got, "{}")
		}
		if got := b.Len(); got != 0 {
			t.Fatalf("got %d, want 0", got)
		}
	})

	t.Run("Entries returns independent copy", func(t *testing.T) {
		b := rx.NewPersistBag()
		b.SetRaw("k1", "v1")
		cp := b.Entries()
		cp["k1"] = "mutated"
		cp["k2"] = "added"

		if got, ok := b.GetRaw("k1"); !ok || got != "v1" {
			t.Fatalf("got (%q, %v), want (\"v1\", true)", got, ok)
		}
		if _, ok := b.GetRaw("k2"); ok {
			t.Fatal("got k2 present in original bag, want absent")
		}
	})

	t.Run("context helpers handle nil", func(t *testing.T) {
		if b, ok := rx.PersistBagFromContext(nil); ok || b != nil {
			t.Fatalf("got (%v, %v), want (nil, false)", b, ok)
		}
		b := rx.NewPersistBag()
		b.SetRaw("a", "1")
		ctx := rx.WithPersistBag(nil, b)
		got, ok := rx.PersistBagFromContext(ctx)
		if !ok || got != b {
			t.Fatalf("got (%v, %v), want (%v, true)", got, ok, b)
		}
	})

	t.Run("DecodeWire merges atomically and duplicate wire keys use last value", func(t *testing.T) {
		b := rx.NewPersistBag()
		b.SetRaw("keep", "orig")
		b.SetRaw("collide", "old")

		if err := b.DecodeWire(`{"collide":"new","dup":"1","dup":"2","added":"yes"}`); err != nil {
			t.Fatalf("DecodeWire failed: %v", err)
		}
		want := map[string]string{
			"keep":    "orig",
			"collide": "new",
			"dup":     "2",
			"added":   "yes",
		}
		for k, w := range want {
			if got, ok := b.GetRaw(k); !ok || got != w {
				t.Fatalf("key %q: got (%q, %v), want (%q, true)", k, got, ok, w)
			}
		}
	})
}

func TestUnitPersistCodecsAndErrors(t *testing.T) {
	t.Parallel()

	t.Run("nil codec Decode on hit returns error without calling load", func(t *testing.T) {
		b := rx.NewPersistBag()
		b.SetRaw("k", "v")
		ctx := rx.WithPersistBag(context.Background(), b)

		_, hit, err := rx.Persist(ctx, "k", rx.PersistCodec[string]{Encode: rx.StringPersistCodec.Encode}, func() (string, error) {
			t.Fatal("load must not be called when key is present and Decode is nil")
			return "", nil
		})
		if err == nil || hit {
			t.Fatalf("got (hit=%v, err=%v), want (false, non-nil error)", hit, err)
		}
	})

	t.Run("nil codec Encode on miss with bag returns error without storing", func(t *testing.T) {
		b := rx.NewPersistBag()
		ctx := rx.WithPersistBag(context.Background(), b)

		val, hit, err := rx.Persist(ctx, "k", rx.PersistCodec[string]{Decode: rx.StringPersistCodec.Decode}, func() (string, error) {
			return "loaded", nil
		})
		if err == nil || hit || val != "loaded" {
			t.Fatalf("got (val=%q, hit=%v, err=%v), want (\"loaded\", false, non-nil)", val, hit, err)
		}
		if _, ok := b.GetRaw("k"); ok {
			t.Fatal("key must not be stored when Encode is nil")
		}
	})

	t.Run("nil codec Encode without bag succeeds", func(t *testing.T) {
		val, hit, err := rx.Persist(context.Background(), "k", rx.PersistCodec[string]{}, func() (string, error) {
			return "ok", nil
		})
		if err != nil || hit || val != "ok" {
			t.Fatalf("got (val=%q, hit=%v, err=%v), want (\"ok\", false, nil)", val, hit, err)
		}
	})

	t.Run("codec Encode error returns error without storing", func(t *testing.T) {
		encBoom := errors.New("encode boom")
		b := rx.NewPersistBag()
		ctx := rx.WithPersistBag(context.Background(), b)

		codec := rx.PersistCodec[string]{
			Encode: func(string) (string, error) { return "", encBoom },
			Decode: rx.StringPersistCodec.Decode,
		}
		val, hit, err := rx.Persist(ctx, "k", codec, func() (string, error) {
			return "val", nil
		})
		if !errors.Is(err, encBoom) || hit || val != "val" {
			t.Fatalf("got (val=%q, hit=%v, err=%v), want (\"val\", false, encBoom)", val, hit, err)
		}
		if _, ok := b.GetRaw("k"); ok {
			t.Fatal("failed Encode must not store entry")
		}
	})

	t.Run("IntPersistCodec boundaries and invalid inputs", func(t *testing.T) {
		for _, n := range []int{0, -1, 1, math.MaxInt, math.MinInt} {
			enc, err := rx.IntPersistCodec.Encode(n)
			if err != nil {
				t.Fatalf("Encode(%d) failed: %v", n, err)
			}
			dec, err := rx.IntPersistCodec.Decode(enc)
			if err != nil || dec != n {
				t.Fatalf("Decode(%q) got (%d, %v), want (%d, nil)", enc, dec, err, n)
			}
		}
		for _, bad := range []string{"", " 1 ", "1.0", "99999999999999999999999999", "0x10"} {
			if _, err := rx.IntPersistCodec.Decode(bad); err == nil {
				t.Fatalf("Decode(%q) got nil error, want error", bad)
			}
		}
	})

	t.Run("BoolPersistCodec edge cases", func(t *testing.T) {
		for _, b := range []bool{true, false} {
			enc, err := rx.BoolPersistCodec.Encode(b)
			if err != nil {
				t.Fatalf("Encode(%v) failed: %v", b, err)
			}
			dec, err := rx.BoolPersistCodec.Decode(enc)
			if err != nil || dec != b {
				t.Fatalf("Decode(%q) got (%v, %v), want (%v, nil)", enc, dec, err, b)
			}
		}
		for _, bad := range []string{"", "yes", "no", "2", " tru"} {
			if _, err := rx.BoolPersistCodec.Decode(bad); err == nil {
				t.Fatalf("Decode(%q) got nil error, want error", bad)
			}
		}
	})
}

func TestUnitPersistHostileWirePayloads(t *testing.T) {
	t.Parallel()

	t.Run("EncodeWire escapes hostile keys and values", func(t *testing.T) {
		var ctrl strings.Builder
		for c := 0; c < 0x20; c++ {
			ctrl.WriteByte(byte(c))
		}
		cases := []struct {
			name string
			k    string
			v    string
		}{
			{"empty key and value", "", ""},
			{"javascript URL", "href", "javascript:alert(1)"},
			{"on-event attr", "attr", `<img src=x onerror="alert(1)">`},
			{"script breakout", "</script>", `</script><script>alert(1)</script>`},
			{"style breakout", "</style>", `</style><script>alert(1)</script>`},
			{"line separators", "\u2028key\u2029", "a\u2028b\u2029c"},
			{"all control bytes", "ctrl", ctrl.String()},
			{"quotes and backslashes", `"k\x"`, `"v\y\"`},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				b := rx.NewPersistBag()
				b.SetRaw(tc.k, tc.v)
				wire := b.EncodeWire()

				for _, forbidden := range []string{"<", ">", "&", "</script", "</style", "\u2028", "\u2029"} {
					if strings.Contains(wire, forbidden) {
						t.Fatalf("wire leaked %q: %s", forbidden, wire)
					}
				}
				for i := range len(wire) {
					if wire[i] < 0x20 {
						t.Fatalf("wire leaked raw control byte 0x%02x at %d", wire[i], i)
					}
				}

				dst := rx.NewPersistBag()
				if err := dst.DecodeWire(wire); err != nil {
					t.Fatalf("DecodeWire failed: %v (wire=%s)", err, wire)
				}
				got, ok := dst.GetRaw(tc.k)
				if !ok || got != tc.v {
					t.Fatalf("round-trip got (%q, %v), want (%q, true)", got, ok, tc.v)
				}
			})
		}
	})

	t.Run("EncodeWire replaces invalid and overlong UTF-8 with replacement char", func(t *testing.T) {
		b := rx.NewPersistBag()
		b.SetRaw("bad", "a\xc0\xaf\xff\xfe\xe2\x82\xf0\x9f\x9ab")
		wire := b.EncodeWire()
		if !strings.Contains(wire, `\ufffd`) {
			t.Fatalf("got wire=%s, want \\ufffd escapes", wire)
		}
		dst := rx.NewPersistBag()
		if err := dst.DecodeWire(wire); err != nil {
			t.Fatalf("DecodeWire failed: %v", err)
		}
		got, _ := dst.GetRaw("bad")
		if !strings.ContainsRune(got, '\ufffd') {
			t.Fatalf("got %q, want replacement rune", got)
		}
	})

	t.Run("DecodeWire handles surrogate edge cases and uppercase hex", func(t *testing.T) {
		cases := []struct {
			name string
			wire string
			key  string
			want string
		}{
			{"lone high surrogate", `{"k":"\ud800"}`, "k", "\ufffd"},
			{"lone low surrogate", `{"k":"\udc00"}`, "k", "\ufffd"},
			{"high then non-surrogate", `{"k":"\ud800\u0041"}`, "k", "\ufffdA"},
			{"high then high", `{"k":"\ud800\ud800"}`, "k", "\ufffd\ufffd"},
			{"uppercase surrogate pair", `{"k":"\uD83D\uDE80"}`, "k", "🚀"},
			{"uppercase escape", `{"k":"\u003C\u003E\u0026"}`, "k", "<>&"},
			{"escaped slash and control", `{"k":"a\/b\b\f\n\r\t\"\\"}`, "k", "a/b\b\f\n\r\t\"\\"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				b := rx.NewPersistBag()
				if err := b.DecodeWire(tc.wire); err != nil {
					t.Fatalf("DecodeWire(%s) failed: %v", tc.wire, err)
				}
				got, ok := b.GetRaw(tc.key)
				if !ok || got != tc.want {
					t.Fatalf("got (%q, %v), want (%q, true)", got, ok, tc.want)
				}
			})
		}
	})

	t.Run("DecodeWire rejects malformed payloads without mutating bag", func(t *testing.T) {
		bad := []struct {
			name string
			wire string
		}{
			{"empty", ""},
			{"whitespace", "   \t\r\n  "},
			{"leading comma", `{,"a":"b"}`},
			{"double comma", `{"a":"b",,"c":"d"}`},
			{"trailing comma", `{"a":"b",}`},
			{"nested object", `{"a":{"b":"c"}}`},
			{"deep nesting", strings.Repeat(`{"a":`, 64) + `"x"` + strings.Repeat(`}`, 64)},
			{"high surrogate bad tail", `{"k":"\ud800\uZZZZ"}`},
			{"invalid hex g", `{"k":"\u000g"}`},
			{"invalid hex G", `{"k":"\u000G"}`},
			{"invalid hex slash", `{"k":"\u000/"}`},
			{"invalid hex colon", `{"k":"\u000:"}`},
			{"invalid hex at", `{"k":"\u000@"}`},
			{"invalid hex backtick", `{"k":"\u000` + "`" + `"}`},
			{"raw NUL in string", "{\"k\":\"\x00\"}"},
			{"raw tab in string", "{\"k\":\"\t\"}"},
			{"raw CR in string", "{\"k\":\"\r\"}"},
			{"unterminated escape", `{"k":"\"}`},
			{"unterminated unicode", `{"k":"\u00"}`},
			{"unterminated key", `{"k`},
			{"missing colon", `{"k"}`},
			{"missing value", `{"k":}`},
			{"trailing garbage after empty", `{ } x`},
			{"bad escape x", `{"k":"\x41"}`},
			{"bad escape single quote", `{"k":"\'"}`},
		}
		for _, tc := range bad {
			t.Run(tc.name, func(t *testing.T) {
				b := rx.NewPersistBag()
				b.SetRaw("sentinel", "keep")
				if err := b.DecodeWire(tc.wire); err == nil {
					t.Fatalf("DecodeWire(%q) got nil error, want error", tc.wire)
				}
				if got, ok := b.GetRaw("sentinel"); !ok || got != "keep" || b.Len() != 1 {
					t.Fatalf("bag mutated on error: len=%d sentinel=(%q, %v)", b.Len(), got, ok)
				}
			})
		}
	})

	t.Run("DecodeWire rejects every truncation prefix of valid wire", func(t *testing.T) {
		valid := `{"a":"hello\nworld","b":"\ud83d\ude80","c":"\u003cscript\u003e"}`
		for i := range len(valid) {
			b := rx.NewPersistBag()
			if err := b.DecodeWire(valid[:i]); err == nil {
				t.Fatalf("prefix len %d (%q) got nil error, want error", i, valid[:i])
			}
		}
	})

	t.Run("huge payload round-trips cleanly", func(t *testing.T) {
		src := rx.NewPersistBag()
		big := strings.Repeat("abcdefghij<>&", 20000) // ~260KB
		src.SetRaw("big", big)
		for i := range 200 {
			src.SetRaw("k"+strconv.Itoa(i), "v"+strconv.Itoa(i))
		}
		wire := src.EncodeWire()
		dst := rx.NewPersistBag()
		if err := dst.DecodeWire(wire); err != nil {
			t.Fatalf("DecodeWire huge failed: %v", err)
		}
		if got, ok := dst.GetRaw("big"); !ok || got != big {
			t.Fatalf("big mismatch: ok=%v len=%d want=%d", ok, len(got), len(big))
		}
		if got := dst.Len(); got != 201 {
			t.Fatalf("got Len=%d, want 201", got)
		}
	})
}
