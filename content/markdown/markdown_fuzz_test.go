//go:build !js || !wasm

package markdown

import (
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// FuzzRender checks the properties that must hold for any source: no panic, no
// unsafe tag or attribute in the output, unique heading IDs made only of safe
// characters, and an excerpt within its limit.
func FuzzRender(f *testing.F) {
	for _, s := range hostileInputs {
		f.Add(s)
	}
	f.Add("# Title\n\nSome *text* with a [link](https://example.com).\n\n- a\n- b\n")
	f.Add("| a | b |\n|:-|-:|\n| 1 | 2 |\n")
	f.Add("> > > nested\n>\n> quote\n\n    code\n\n1. one\n   2. two\n")
	f.Add("***a** b* ~~c~ __d__ `e``f`\n")
	f.Fuzz(func(t *testing.T, src string) {
		h, meta, err := Render([]byte(src))
		if err != nil {
			t.Fatalf("Render(%q): %v", src, err)
		}
		if v := safetyViolations(h.String()); v != "" {
			t.Fatalf("input %q: %s\noutput: %s", src, v, h.String())
		}
		seen := make(map[string]bool)
		for _, hd := range meta.TOC {
			if seen[hd.ID] {
				t.Fatalf("input %q: duplicate heading id %q", src, hd.ID)
			}
			seen[hd.ID] = true
			if hd.ID == "" || strings.ContainsFunc(hd.ID, func(r rune) bool {
				return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_')
			}) {
				t.Fatalf("input %q: unsafe heading id %q", src, hd.ID)
			}
		}
		if utf8.RuneCountInString(meta.Excerpt) > 160 {
			t.Fatalf("input %q: excerpt has %d runes", src, utf8.RuneCountInString(meta.Excerpt))
		}
	})
}

// FuzzNodes checks what must hold for the elements of any source: they are safe,
// they are the document that Render writes, and a text that arrives in two pieces
// ends as the text that arrives at once.
func FuzzNodes(f *testing.F) {
	for _, src := range slices.Concat(hostileInputs, liveSources) {
		f.Add(src, uint(len(src)/2))
	}
	f.Fuzz(func(t *testing.T, src string, cut uint) {
		got := ssrNodes(t, src)
		if v := safetyViolations(got); v != "" {
			t.Fatalf("input %q: %s\noutput: %s", src, v, got)
		}
		// Render drops invalid UTF-8 and control characters in other places than
		// the DOM, and it has no depth limit, so only plain sources are compared.
		if utf8.ValidString(src) && len(src) < maxTreeDepth && !strings.ContainsFunc(src, isControl) {
			want, _ := render(t, src, WithBareLinks(true))
			assertSameStructure(t, src, got, want)
		}
		checkIncremental(t, src, []int{int(cut % uint(len(src)+1)), len(src)})
	})
}

func isControl(r rune) bool { return r != '\n' && unicode.IsControl(r) }
