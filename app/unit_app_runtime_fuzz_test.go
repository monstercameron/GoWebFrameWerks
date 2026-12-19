//go:build !js || !wasm

package app

import (
	"crypto/rand"
	"errors"
	"maps"
	"strings"
	"testing"
)

func FuzzScrubTelemetryText(f *testing.F) {
	seeds := []string{
		"",
		"/dashboard?tab=overview",
		"/auth?token=abc&password=pw&code=oauth&secret=shh&api_key=k1&access_token=at1",
		"Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.payload.sig",
		"keys sk-abc sk_def AKIA123 AIza456 ghp_789",
		"</script></style>\u2028\u2029\x00\xff",
		"token=&bearer &sk-",
		strings.Repeat("token=secret ", 20),
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got := scrubTelemetryText(s)
		if s == "" && got != "" {
			t.Fatalf("scrubTelemetryText(\"\") = %q, want \"\"", got)
		}
		lower := strings.ToLower(s)
		hasMarker := strings.Contains(lower, "=") ||
			strings.Contains(lower, "bearer ") ||
			strings.Contains(s, "sk-") ||
			strings.Contains(s, "sk_") ||
			strings.Contains(s, "AKIA") ||
			strings.Contains(s, "AIza") ||
			strings.Contains(s, "ghp_")
		if !hasMarker && got != s {
			t.Fatalf("clean input modified: got %q, want %q", got, s)
		}
	})
}

func FuzzDecodeReconnectEnvelope(f *testing.F) {
	seeds := []string{
		"",
		"1:1\n10:1700000000\n2:60\n",
		"1:1\n10:1700000000\n2:60\n3:key\n5:value\n",
		"1:1\n10:1700000000\n2:60\n0:\n0:\n",
		"-1:x\n",
		"999999999999999999999:a\n",
		"1:1\n1:2\n1:3\n3:bad\n",
		"1:1\n1:2\n1:3\n1:a\n2:\xff\x00\n",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		env, ok := decodeReconnectEnvelope(raw)
		if !ok {
			return
		}
		if env.TTLSec < 0 {
			t.Fatalf("decoded negative TTLSec: %d", env.TTLSec)
		}
		reencoded := encodeReconnectEnvelope(env)
		roundTrip, ok := decodeReconnectEnvelope(reencoded)
		if !ok {
			t.Fatalf("re-encoded valid envelope failed to decode: %q", reencoded)
		}
		if roundTrip.Version != env.Version || roundTrip.SavedAtUnix != env.SavedAtUnix || roundTrip.TTLSec != env.TTLSec || !maps.Equal(roundTrip.Entries, env.Entries) {
			t.Fatalf("round-trip mismatch:\ngot:  %+v\nwant: %+v", roundTrip, env)
		}
	})
}

func FuzzDiscoverIslands(f *testing.F) {
	seeds := []string{
		"",
		`<div data-fw-island="counter" data-fw-island-trigger="load" data-fw-island-props="n=1"></div>`,
		`<!-- <div data-fw-island="hidden"></div> -->`,
		`<div data-fw-island="bad name"></div>`,
		`<div title="a>b" data-fw-island='ok.1' data-fw-island-trigger='IDLE' data-fw-island-props='a &amp; b' />`,
		`<!DOCTYPE html><?xml version="1.0"?><div data-fw-island="a"`,
		"<div data-fw-island=\"x\" data-fw-island-props=\"\xff\xfe\u2028</script>\"></div>",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		items := DiscoverIslands(raw)
		for _, item := range items {
			if !IsValidIslandName(item.Name) {
				t.Fatalf("DiscoverIslands returned invalid name %q", item.Name)
			}
			switch item.Trigger {
			case IslandLoad, IslandVisible, IslandIdle, IslandInteraction:
			default:
				t.Fatalf("DiscoverIslands returned invalid trigger %q", item.Trigger)
			}
			if len(item.Props) > MaxIslandPropsBytes {
				t.Fatalf("DiscoverIslands Props exceeded cap: %d > %d", len(item.Props), MaxIslandPropsBytes)
			}
		}
	})
}

func FuzzSymbolicateStack(f *testing.F) {
	seeds := []string{
		"",
		"Error: boom",
		"wasm-function[1]:0x10",
		"wasm-function[]:0x0",
		"wasm-function[abc]",
		"wasm-function[-5]",
		"wasm-function[1",
		"wasm-function[9999999999999999999999]",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	sym := map[int]string{1: "app.Main", 2: ""}
	f.Fuzz(func(t *testing.T, stack string) {
		if got := symbolicateStack(stack, nil); got != "" {
			t.Fatalf("symbolicateStack(nil map) = %q, want empty", got)
		}
		got := symbolicateStack(stack, sym)
		if stack != "" && !strings.Contains(stack, "wasm-function[") && got != stack {
			t.Fatalf("stack without wasm-function modified: got %q, want %q", got, stack)
		}
	})
}

func FuzzParseTraceParent(f *testing.F) {
	seeds := []string{
		"",
		"00-0123456789abcdef0123456789abcdef-0123456789abcdef-01",
		"  00-0123456789abcdef0123456789abcdef-0123456789abcdef-00  ",
		"00-0123456789ABCDEF0123456789ABCDEF-0123456789abcdef-01",
		"00-a-b-01",
		strings.Repeat("0-", 40),
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, hdr string) {
		tr, pr := parseTraceParent(hdr)
		if tr == "" && pr == "" {
			return
		}
		if len(tr) != 32 || !isLowerHex(tr) {
			t.Fatalf("invalid traceID %q from %q", tr, hdr)
		}
		if len(pr) != 16 || !isLowerHex(pr) {
			t.Fatalf("invalid parentSpanID %q from %q", pr, hdr)
		}
	})
}

func FuzzOpenIslandProps(f *testing.F) {
	key := make([]byte, ServerIslandKeySize)
	if _, err := rand.Read(key); err != nil {
		f.Fatalf("rand.Read: %v", err)
	}
	validTok, err := EncryptIslandProps(key, map[string]string{"hello": "world"})
	if err != nil {
		f.Fatalf("EncryptIslandProps: %v", err)
	}
	seeds := []string{"", validTok, "not-valid", validTok + "=", "AAAA", strings.Repeat("A", 128)}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, token string) {
		pt, err := openIslandProps(key, token)
		if err != nil {
			if !errors.Is(err, ErrInvalidIslandToken) {
				t.Fatalf("unexpected error for %q: %v", token, err)
			}
			return
		}
		if len(pt) == 0 {
			t.Fatalf("openIslandProps returned empty plaintext without error for %q", token)
		}
	})
}

func FuzzSanitizeRequestID(f *testing.F) {
	seeds := []string{
		"",
		"   ",
		"req_01-ab.CD",
		"<script>alert(1)</script>",
		"abc\r\nX-Test: 1",
		strings.Repeat("a", maxRequestIDLen),
		strings.Repeat("a", maxRequestIDLen+1),
		"\xff\x00\u2028",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		got := sanitizeRequestIDIfValid(raw)
		if got == "" {
			return
		}
		if len(got) > maxRequestIDLen {
			t.Fatalf("sanitized ID too long: %d > %d", len(got), maxRequestIDLen)
		}
		for i := 0; i < len(got); i++ {
			c := got[i]
			if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.') {
				t.Fatalf("sanitized ID %q contains disallowed byte %q", got, c)
			}
		}
	})
}
