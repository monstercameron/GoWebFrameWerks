//go:build !js || !wasm

package app

import (
	"net/http"
	"strings"
	"testing"
)

func FuzzCleanAssetRelPath(f *testing.F) {
	seeds := []string{
		"",
		"/",
		".",
		"..",
		"app.wasm",
		"chunks/main.js",
		"/sub/./style.css",
		"../secret.txt",
		"a/../../b",
		`sub\app.js`,
		`..\secret.txt`,
		"%2e%2e/secret.txt",
		"a\x00b.js",
		"app..v2.js",
		string([]byte{0xff, 0xfe, 0xfd}),
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, input string) {
		got, ok := cleanAssetRelPath(input)
		if !ok {
			return
		}
		if got == "" {
			t.Fatalf("cleanAssetRelPath(%q) returned ok=true with empty path", input)
		}
		if strings.HasPrefix(got, "/") {
			t.Fatalf("cleanAssetRelPath(%q) returned leading slash: %q", input, got)
		}
		if strings.Contains(got, "..") {
			t.Fatalf("cleanAssetRelPath(%q) leaked '..': %q", input, got)
		}
		if strings.ContainsRune(got, '\\') {
			t.Fatalf("cleanAssetRelPath(%q) leaked backslash: %q", input, got)
		}
		// Idempotence: cleaning a valid cleaned path yields the same path.
		got2, ok2 := cleanAssetRelPath(got)
		if !ok2 || got2 != got {
			t.Fatalf("cleanAssetRelPath not idempotent: clean(%q)=(%q,%v), want (%q,true)", got, got2, ok2, got)
		}
	})
}

func FuzzParseAcceptEncoding(f *testing.F) {
	seeds := []string{
		"",
		"   ",
		"*",
		"*;q=0",
		"gzip, deflate, br, zstd",
		"br;q=1.0, gzip;q=0.5, *;q=0",
		"gzip;q=abc",
		"gzip;q=-1",
		"gzip;q=NaN",
		"gzip;q=Inf",
		" , , ;;; , ",
		"GZIP; Q = 0.8 , identity;q=0",
		string([]byte{0xff, 0xfe, ';', 'q', '='}),
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, header string) {
		qMap, _, _ := parseAcceptEncoding(header)
		for k := range qMap {
			if k != strings.ToLower(k) {
				t.Fatalf("parseAcceptEncoding(%q) produced non-lowercase key %q", header, k)
			}
			if strings.TrimSpace(k) != k {
				t.Fatalf("parseAcceptEncoding(%q) produced untrimmed key %q", header, k)
			}
		}
	})
}

func FuzzParseCSPReportPayload(f *testing.F) {
	seeds := []string{
		"",
		"   ",
		"null",
		"123",
		"{}",
		`{"csp-report":null}`,
		`{"csp-report":{"document-uri":"https://example.com","blocked-uri":"javascript:alert(1)"}}`,
		`{"csp-report":{"blocked-uri":"</script>\u2028\u2029"}}`,
		"[]",
		`[{"type":"other","body":123}]`,
		`[{"type":"csp-violation"}]`,
		`[{"type":"csp-violation","body":null}]`,
		`[{"type":"csp-violation","body":{"documentURL":"https://a.test","blockedURL":"inline","lineNumber":5}}]`,
		`[{"type":"csp-violation","body":"bad"}]`,
		string([]byte{0x7b, 0xff, 0xfe, 0x7d}),
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		reports, err := parseCSPReportPayload([]byte(raw), "req-1", "ua-1")
		if err != nil {
			return
		}
		for i, rep := range reports {
			if rep.RequestID != "req-1" {
				t.Fatalf("report[%d].RequestID got %q, want req-1", i, rep.RequestID)
			}
		}
	})
}

func FuzzSanitizeHeaderValue(f *testing.F) {
	seeds := []string{
		"",
		"/login",
		"/login\r\nX-Injected: evil",
		"foo\x00bar\nbaz\rqux",
		"https://example.com/?a=1&b=2\u2028\u2029",
		string([]byte{0xff, '\r', '\n', 0x00, 0xfe}),
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, input string) {
		got := sanitizeHeaderValue(input)
		if strings.ContainsAny(got, "\r\n\x00") {
			t.Fatalf("sanitizeHeaderValue(%q) left forbidden control byte in %q", input, got)
		}
		// Idempotence.
		if got2 := sanitizeHeaderValue(got); got2 != got {
			t.Fatalf("sanitizeHeaderValue not idempotent: %q != %q", got2, got)
		}
	})
}

func FuzzExtractAndReplaceCSPNonce(f *testing.F) {
	seeds := []string{
		"",
		"default-src 'self'",
		"script-src 'nonce-abc123' 'self'",
		"script-src 'NONCE-a' 'nonce-ab' 'nonce-' 'nonce-unclosed",
		"style-src 'nonce-xyz'; script-src 'nonce-xyz'",
		"script-src 'nonce-</script>'",
		"'nonce-\xff'",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, csp string) {
		hdr := http.Header{}
		hdr.Set("Content-Security-Policy", csp)
		nonces := extractCSPNonces(hdr)
		seen := make(map[string]struct{}, len(nonces))
		for i, n := range nonces {
			if n == "" {
				t.Fatalf("extractCSPNonces(%q) returned empty nonce at %d", csp, i)
			}
			if _, dup := seen[n]; dup {
				t.Fatalf("extractCSPNonces(%q) returned duplicate nonce %q", csp, n)
			}
			seen[n] = struct{}{}
			if i > 0 && len(nonces[i]) > len(nonces[i-1]) {
				t.Fatalf("extractCSPNonces(%q) not sorted longest-first: %v", csp, nonces)
			}
		}
		if len(nonces) > 0 {
			replaced := replaceCSPHeaderNonce(csp, nonces[0], "__PLACEHOLDER__")
			if replaced == csp {
				// Only possible if placeholder equals nonces[0].
				if nonces[0] != "__PLACEHOLDER__" {
					t.Fatalf("replaceCSPHeaderNonce(%q, %q) made no change", csp, nonces[0])
				}
			}
		}
	})
}

func FuzzAcceptsGzip(f *testing.F) {
	seeds := []string{
		"",
		"gzip",
		"gzip;q=0",
		"gzip;q=0.5, br;q=1",
		"GZIP; Q = 0.001",
		"gzip;q=invalid",
		"gzip;q=-1",
		"gzip;q=NaN",
		"br, deflate, zstd",
		"*, gzip;q=0",
		";;=,",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, hdr string) {
		// Property: never panics and whitespace padding preserves result.
		got1 := acceptsGzip([]string{hdr})
		got2 := acceptsGzip([]string{"  " + hdr + "  "})
		if got1 != got2 {
			t.Fatalf("acceptsGzip whitespace sensitivity for %q: %v != %v", hdr, got1, got2)
		}
	})
}
