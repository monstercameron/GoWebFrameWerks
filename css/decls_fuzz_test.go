//go:build !js || !wasm

package css_test

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
)

func FuzzDecls(f *testing.F) {
	for _, s := range []string{
		"display: grid; gap: var(--s3)",
		"color: red;",
		"color: red; } body { display: none",
		"color: </style><script>alert(1)</script>",
		"background: url(javascript:alert(1))",
		"width: expression(alert(1))",
		"--x: 1px; --y: calc(1px + 2px)",
		`content: ";"`,
		"",
		";;;",
		"a:b:c",
		"color:\x00red",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, in string) {
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(error); !ok {
					t.Fatalf("Decls(%q) panicked with non-error %v", in, r)
				}
			}
		}()
		sh := css.Style(css.Decls(in))
		// Anything accepted must be inert in a stylesheet: no way to close
		// the rule or the <style> element, and no external fetch.
		for _, e := range sh.StyleEntries() {
			body := e.CSS[strings.IndexByte(e.CSS, '{')+1:]
			body = strings.TrimSuffix(body, "}")
			low := strings.ToLower(body)
			if strings.ContainsAny(body, "{}") || strings.Contains(low, "</style") ||
				strings.Contains(low, "url(") || strings.Contains(low, "expression(") {
				t.Fatalf("Decls(%q) produced unsafe rule %q", in, e.CSS)
			}
		}
	})
}
