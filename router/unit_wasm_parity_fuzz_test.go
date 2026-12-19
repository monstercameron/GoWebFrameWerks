//go:build !js || !wasm

package router

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func FuzzValidateLazyBinaryURLAndHandoffCodec(f *testing.F) {
	seeds := []string{
		"",
		"/",
		"/admin/",
		"./scale/scale.wasm",
		"../app/?tab=1#top",
		"//evil.com",
		"https://evil.com/app",
		"javascript:alert(1)",
		"data:text/html,<script>alert(1)</script>",
		"/bad\\path",
		"/bad\npath",
		" /leading",
		"trailing ",
		"1:a=1:b;",
		"5:hello=0:;",
		"999999999999:a=1:b;",
		"\xc0\xaf\u2028\u2029",
	}
	for _, s := range seeds {
		f.Add(s, s)
	}

	f.Fuzz(func(t *testing.T, urlOrKey, val string) {
		safe, err := ValidateLazyBinaryURL(urlOrKey)
		if err != nil {
			code, ok := errcode.CodeOf(err)
			if !ok || code != errcode.SecUnsafeURL {
				t.Fatalf("ValidateLazyBinaryURL(%q) error code = (%q, %v), want %q", urlOrKey, code, ok, errcode.SecUnsafeURL)
			}
		} else {
			if safe != urlOrKey {
				t.Fatalf("ValidateLazyBinaryURL(%q) returned %q, want unchanged input", urlOrKey, safe)
			}
			if strings.HasPrefix(safe, "//") || strings.ContainsAny(safe, "\\\x00\r\n") {
				t.Fatalf("ValidateLazyBinaryURL(%q) allowed unsafe characters", urlOrKey)
			}
		}

		// Round-trip invariant for handoff wire codec.
		in := map[string]string{urlOrKey: val}
		wire := encodeHandoff(in)
		out, ok := decodeHandoff(wire)
		if !ok {
			t.Fatalf("decodeHandoff(encodeHandoff(%q=%q)) returned ok=false (wire=%q)", urlOrKey, val, wire)
		}
		if len(out) != 1 || out[urlOrKey] != val {
			t.Fatalf("handoff round-trip got %v, want %v", out, in)
		}

		// Corrupt/arbitrary input must never panic decodeHandoff.
		_, _ = decodeHandoff(val)
	})
}
