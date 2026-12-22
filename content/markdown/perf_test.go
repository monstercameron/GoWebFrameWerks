//go:build !js || !wasm

package markdown

import (
	"strings"
	"testing"
	"time"
)

// adversarial builds inputs that break naive Markdown parsers: long delimiter
// runs, unmatched brackets, deep nesting and long unclosed constructs. Each is
// about 200 KB.
func adversarial() map[string]string {
	const n = 50000
	return map[string]string{
		"emphasis run":        strings.Repeat("*", n) + "a" + strings.Repeat("*", n),
		"underscore pairs":    strings.Repeat("_a ", n),
		"mixed delimiters":    strings.Repeat("*_a", n),
		"unmatched openers":   strings.Repeat("[", n) + "a" + strings.Repeat("]", n),
		"image openers":       strings.Repeat("![", n),
		"unclosed link dests": strings.Repeat("[a](", n),
		"backtick openers":    strings.Repeat("`a", n),
		"backtick run":        strings.Repeat("`", n) + "a",
		"strike pairs":        strings.Repeat("~~a", n),
		"entity openers":      strings.Repeat("&amp", n),
		"autolink openers":    strings.Repeat("<a", n),
		"backslashes":         strings.Repeat("\\", n),
		"deep quotes":         strings.Repeat("> ", n) + "x",
		"deep list nesting":   strings.Repeat("- ", n) + "x",
		"deep indentation":    strings.Repeat("  ", n) + "- x",
		"table columns":       "|" + strings.Repeat("a|", n) + "\n|" + strings.Repeat("-|", n) + "\n|" + strings.Repeat("1|", n),
		"many short lines":    strings.Repeat("a\n", n),
		"ordered markers":     strings.Repeat("1. ", n),
		"many headings":       strings.Repeat("# h\n", n/2),
		"long unclosed fence": "```\n" + strings.Repeat("x\n", n),
		"long link title":     "[a](/x \"" + strings.Repeat("t", 200000) + "\")",
		"long line of spaces": "a" + strings.Repeat(" ", 200000) + "b",
		"blank line flood":    strings.Repeat("\n", 200000),
	}
}

// TestAdversarialInputsStayNearLinear renders each adversarial input and fails
// when one takes more than a few seconds. Quadratic behaviour would take far
// longer than that at this size, so the bound catches it without timing
// precision.
func TestAdversarialInputsStayNearLinear(t *testing.T) {
	const budget = 5 * time.Second
	for name, src := range adversarial() {
		t.Run(name, func(t *testing.T) {
			start := time.Now()
			h, _, err := Render([]byte(src))
			elapsed := time.Since(start)
			if err != nil {
				t.Fatal(err)
			}
			if v := safetyViolations(h.String()); v != "" {
				t.Fatalf("unsafe output: %s", v)
			}
			if elapsed > budget {
				t.Fatalf("took %v for %d bytes, want under %v", elapsed, len(src), budget)
			}
			t.Logf("%d bytes in %v", len(src), elapsed)
		})
	}
}

// TestNestingDepthIsBounded checks that the deepest containers stop at
// maxNesting, so the output's nesting stays bounded too.
func TestNestingDepthIsBounded(t *testing.T) {
	h, _, err := Render([]byte(strings.Repeat("> ", 1000) + "x"))
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(h.String(), "<blockquote>"); n > maxNesting {
		t.Fatalf("%d nested block quotes, want at most %d", n, maxNesting)
	}
}

func BenchmarkRenderArticle(b *testing.B) {
	src := []byte(strings.Repeat("# Heading\n\nSome *emphasis*, **strong** text with a [link](https://example.com) and `code`.\n\n- item one\n- item two\n\n```go\nfmt.Println(1)\n```\n\n", 200))
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	for b.Loop() {
		if _, _, err := Render(src); err != nil {
			b.Fatal(err)
		}
	}
}
