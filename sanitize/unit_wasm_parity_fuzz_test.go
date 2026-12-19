//go:build !js || !wasm

package sanitize

import (
	"strings"
	"testing"
)

func FuzzSrcsetAndSanitizeIdempotence(f *testing.F) {
	seeds := []string{
		"",
		"/a.png 1x, /b.png 2x",
		"javascript:alert(1) 1x, /safe.png 2x",
		"data:image/svg+xml,<svg onload=1> 1x, /ok.png 100w",
		"data:text/html,hi,",
		"https://example.com/a.png 1.5x, vbscript:x 2x",
		"/a.png (bad), /b.png 2x",
		"<p>hello</p>",
		"<script>alert(1)</script><p>ok</p>",
		`</script><img src=x onerror=alert(1)>`,
		"java\tscript:alert(1)",
		"\xc0\xaf\u2028\u2029",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, raw string) {
		// URL idempotence (note: "about:blank" intentionally returns ok=false).
		u1, ok1 := URL(raw)
		u2, ok2 := URL(u1)
		if u2 != u1 || ok2 != ok1 {
			t.Fatalf("URL not idempotent: raw=%q u1=(%q,%v) u2=(%q,%v)", raw, u1, ok1, u2, ok2)
		}

		// Srcset safety property.
		ss := Srcset(raw)
		lowSS := strings.ToLower(stripASCIIControls(ss))
		if strings.Contains(lowSS, "javascript:") || strings.Contains(lowSS, "vbscript:") || strings.Contains(lowSS, "data:") {
			t.Fatalf("Srcset(%q) leaked dangerous scheme in %q", raw, ss)
		}

		// HTML idempotence property.
		p := DefaultPolicy()
		h1 := HTML(raw, p).String()
		h2 := HTML(h1, p).String()
		if h2 != h1 {
			t.Fatalf("HTML not idempotent: raw=%q h1=%q h2=%q", raw, h1, h2)
		}
	})
}
