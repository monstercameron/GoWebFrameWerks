package replay

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// The expected HTML of a step comes from a replay file, so no input may make the
// parser panic or misread where a raw-text block ends.
func TestDiffHTMLRawTextWithNonASCII(t *testing.T) {
	// Lower-casing these changes their length: U+023A grows, U+212A and invalid
	// bytes differ, so offsets found in a lower-cased copy would be wrong.
	for name, body := range map[string]string{
		"growing runes":   strings.Repeat("\u023a", 40),
		"shrinking runes": strings.Repeat("\u212a", 40),
		"invalid UTF-8":   strings.Repeat("\xff", 40),
	} {
		t.Run(name, func(t *testing.T) {
			html := "<div><script>" + body + "</SCRIPT ><p>after</p></div>"
			d := DiffHTML(html, strings.Replace(html, "after", "changed", 1), 0)
			if d.Error != "" || d.Changed != 1 || d.Added != 0 || d.Removed != 0 {
				t.Fatalf("got %+v, want only the paragraph text changed", d)
			}
			if got := d.Changes[0]; got.Node != "p" || got.Want != "after" || got.Got != "changed" {
				t.Fatalf("got change %+v", got)
			}
		})
	}
}

func TestDiffHTMLClipsValuesOnARuneBoundary(t *testing.T) {
	long := strings.Repeat("é", maxDiffValueBytes) // two bytes each
	d := DiffHTML("<p>a"+long+"</p>", "<p>b"+long+"</p>", 0)
	if len(d.Changes) != 1 {
		t.Fatalf("got %+v", d)
	}
	for _, v := range []string{d.Changes[0].Want, d.Changes[0].Got} {
		if len(v) > maxDiffValueBytes || len(v) < maxDiffValueBytes-utf8.UTFMax || !utf8.ValidString(v) {
			t.Fatalf("got %d bytes, valid UTF-8 %v", len(v), utf8.ValidString(v))
		}
	}
}

func TestDiffHTMLReportsUnparsableInput(t *testing.T) {
	cases := []struct {
		name, html, want string
	}{
		{"comment", "<!-- x", "unterminated comment"},
		{"declaration", "<!doctype", "unterminated declaration"},
		{"end tag", "<p></p", "unterminated end tag"},
		{"start tag", "<p ", "unterminated start tag"},
		{"attribute", `<p a="x`, "unterminated attribute value"},
		{"script", "<script>x", "unterminated script block"},
		{"style end tag", "<style>x</style", "unterminated end tag"},
		{"too deep", strings.Repeat("<div>", MaxDiffDepth), "nesting exceeds"},
		{"too many nodes", strings.Repeat("<br>", MaxDiffNodes+1), "node count exceeds"},
		{"too large", strings.Repeat("x", MaxDiffHTMLBytes+1), "exceeds MaxDiffHTMLBytes"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for side, d := range map[string]DOMDiff{"expected": DiffHTML(tc.html, "<p></p>", 0), "actual": DiffHTML("<p></p>", tc.html, 0)} {
				if d.Equal || !strings.Contains(d.Error, tc.want) || !strings.HasPrefix(d.Error, side+" HTML: ") {
					t.Errorf("%s side: got %+v, want error %q", side, d, tc.want)
				}
			}
		})
	}
}

func TestDiffHTMLParsesTheSameTreeFromEquivalentMarkup(t *testing.T) {
	cases := []struct{ name, a, b string }{
		{"self closing and void", `<div><br/><img src="a"><i / ></i></div>`, `<div><br><img src="a" /><i></i></div>`},
		{"spaced and bare attributes", `<p a = "1" b= '2' c =3 hidden>x</p>`, `<p a="1" b="2" c="3" hidden="">x</p>`},
		{"unknown end tag is ignored", `<p>x</em></p>`, `<p>x</p>`},
		{"a lone < is text", `<p>a < b</p>`, `<p>a   <
b</p>`},
		{"trailing text", `<p></p>tail`, `<p></p>  tail  `},
		{"tag and attribute case", `<DIV CLASS="x"></DIV>`, `<div class="x"></div>`},
		{"comments and declarations", `<?xml?><!-- c --><p></p>`, `<p></p>`},
	}
	for _, tc := range cases {
		if d := DiffHTML(tc.a, tc.b, 0); d.Error != "" || !d.Equal {
			t.Errorf("%s: got %+v, want equal", tc.name, d)
		}
	}
}

func TestDiffHTMLCountsWholeSubtrees(t *testing.T) {
	d := DiffHTML(`<div></div>`, `<div><ul><li>a</li><li>b</li></ul></div>`, 0)
	if d.Added != 3 || len(d.Changes) != 3 || d.Changes[2].Path != "div:nth-child(1) > ul:nth-child(1) > li:nth-child(2)" {
		t.Fatalf("got %+v", d)
	}
	d = DiffHTML(`<p a="1"></p>`, `<p b="2"></p>`, 0)
	if d.Changed != 2 || d.Changes[0].Attr != "a" || d.Changes[0].Want != "1" || d.Changes[1].Attr != "b" || d.Changes[1].Got != "2" {
		t.Fatalf("got %+v", d)
	}
}
