package markdown

import (
	"strings"
	"testing"
	"time"
)

// adversarial builds inputs that break naive Markdown parsers: long delimiter
// runs, unmatched brackets, deep nesting and long unclosed constructs. Each is
// about 200 KB.
func adversarial(n int) map[string]string {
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
		"long link title":     "[a](/x \"" + strings.Repeat("t", 4*n) + "\")",
		"long line of spaces": "a" + strings.Repeat(" ", 4*n) + "b",
		"blank line flood":    strings.Repeat("\n", 4*n),
		"bare links":          strings.Repeat("https://a.b/( ", n),
		"bare link openers":   strings.Repeat("(www.a", n),
		"bare link closers":   "https://a.b/" + strings.Repeat(")", 4*n),
	}
}

// TestAdversarialInputsStayNearLinear renders each adversarial input and fails
// when the time grows much faster than the input. An input that renders within
// budget passes at once. A slow one is only suspect, because the race detector,
// coverage and a busy CI runner can slow linear code past any fixed limit, so
// it is compared with an input a quarter of the size: linear work takes about 4
// times as long, quadratic work about 16.
func TestAdversarialInputsStayNearLinear(t *testing.T) {
	const (
		n         = 50000
		budget    = 5 * time.Second
		maxGrowth = 9.0
		attempts  = 3
	)
	render := func(t *testing.T, src string) time.Duration {
		start := time.Now()
		h, _, err := Render([]byte(src))
		// Live does the work of Nodes, and then parses the open blocks again.
		doc := &liveDoc{cfg: newNodesConfig(nil), ids: newIDSet(nil)}
		doc.update(src)
		doc.update(src + "x")
		elapsed := time.Since(start)
		if err != nil {
			t.Fatal(err)
		}
		if v := safetyViolations(h.String()); v != "" {
			t.Fatalf("unsafe output: %s", v)
		}
		return elapsed
	}
	quarter := adversarial(n / 4)
	for name, src := range adversarial(n) {
		t.Run(name, func(t *testing.T) {
			full := render(t, src)
			t.Logf("%d bytes in %v", len(src), full)
			if full <= budget {
				return
			}
			// The fastest run of each size is the one least disturbed by other
			// work on the machine.
			small := render(t, quarter[name])
			for range attempts - 1 {
				small = min(small, render(t, quarter[name]))
				full = min(full, render(t, src))
			}
			if growth := float64(full) / float64(small); growth > maxGrowth {
				t.Fatalf("took %v for %d bytes and %v for %d: %.1f times as long, want under %v",
					full, len(src), small, len(quarter[name]), growth, maxGrowth)
			}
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
