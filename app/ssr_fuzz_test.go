//go:build !js || !wasm

package app

import (
	"strings"
	"testing"
)

func FuzzEscapeBootJSON(f *testing.F) {
	f.Add([]byte(`{"a":"</script><script>alert(1)</script>"}`))
	f.Add([]byte("{\"u\":\"\u2028\u2029&<>\" }"))
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, raw []byte) {
		out := EscapeBootJSON(raw)
		if strings.ContainsAny(out, "<>&") {
			t.Fatalf("EscapeBootJSON output contains unescaped HTML char: %q", out)
		}
		if strings.Contains(out, "\u2028") || strings.Contains(out, "\u2029") {
			t.Fatalf("EscapeBootJSON output contains raw line/paragraph separator: %q", out)
		}
		if strings.Contains(strings.ToLower(out), "</script") {
			t.Fatalf("EscapeBootJSON output contains </script: %q", out)
		}
	})
}
