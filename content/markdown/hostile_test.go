//go:build !js || !wasm

package markdown

import (
	"html"
	"net/url"
	"strings"
	"testing"
)

// hostileInputs are sources built to smuggle script into the output: javascript
// URLs in several encodings, raw HTML, event attributes and unclosed constructs.
var hostileInputs = []string{
	"[x](javascript:alert(1))",
	"[x](JaVaScRiPt:alert(1))",
	"[x](&#106;avascript:alert(1))",
	"[x](&#x6A;avascript:alert(1))",
	"[x](&#0000106avascript:alert(1))",
	"[x](java&#x09;script:alert(1))",
	"[x](java&Tab;script:alert(1))",
	"[x](%6Aavascript:alert(1))",
	"[x](vbscript:msgbox(1))",
	"[x](data:text/html;base64,PHNjcmlwdD4=)",
	"<javascript:alert(1)>",
	"<JAVASCRIPT:alert(1)>",
	"![x](javascript:alert(1))",
	"[x](<javascript:alert(1)>)",
	"[x](javascript:alert(1) \"t\")",
	"[x](/ok \"a\\\"onmouseover=alert(1)\")",
	"[x](/ok \"\"><script>alert(1)</script>\")",
	"![x](/a.png \"\" onerror=alert(1))",
	"<img src=x onerror=alert(1)>",
	"<script>alert(1)</script>",
	"<a href=\"javascript:alert(1)\" onclick=\"alert(1)\">x</a>",
	"<iframe src=javascript:alert(1)></iframe>",
	"<div onmouseover=alert(1)>\n\nx\n</div>",
	"[x](http://a\"onclick=alert(1))",
	"[x](javascript:alert(1)",
	"```\n<script>alert(1)</script>",
	"<!-- comment <script>",
	"`<script>`",
	"[<script>](/x)",
	"![<img onerror=alert(1)>](/x.png)",
	"# <img src=x onerror=alert(1)>",
	"| <script> | b |\n|---|---|\n| <img onerror=x> | y |",
	"[a](/x \"<b onmouseover=1>\")",
	"* [x](javascript:void(0))\n* ![y](vbscript:x)",
}

// safetyViolations lists what the output must never contain. It returns the first
// problem it finds, or "".
func safetyViolations(out string) string {
	lower := strings.ToLower(out)
	for _, bad := range []string{"<script", "<iframe", "<style", "<object", "<embed", "<svg", "<math", "<form", "<input", "<meta", "<base", "<link"} {
		if strings.Contains(lower, bad) {
			return "forbidden tag " + bad
		}
	}
	for i := 0; i < len(out); i++ {
		if out[i] != '<' {
			continue
		}
		if i+1 < len(out) && out[i+1] == '/' {
			continue
		}
		name, attrs, end := parseTag(out, i)
		if end < 0 {
			return "unterminated tag at " + out[i:]
		}
		if !allowedTags[name] {
			return "tag not in the allowlist: " + name
		}
		for _, a := range attrs {
			if strings.HasPrefix(strings.ToLower(a.name), "on") {
				return "event attribute " + a.name
			}
			if a.name == "href" || a.name == "src" {
				v := strings.ToLower(strings.TrimSpace(html.UnescapeString(a.value)))
				v = strings.Map(func(r rune) rune {
					if r < ' ' || r == 0x7f {
						return -1
					}
					return r
				}, v)
				if dec, err := url.PathUnescape(v); err == nil {
					v = dec
				}
				for _, scheme := range []string{"javascript:", "vbscript:", "data:"} {
					if strings.HasPrefix(v, scheme) {
						return a.name + " uses " + scheme
					}
				}
			}
		}
		i = end
	}
	return ""
}

var allowedTags = map[string]bool{
	"p": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"a": true, "img": true, "em": true, "strong": true, "del": true, "code": true,
	"pre": true, "blockquote": true, "ul": true, "ol": true, "li": true, "hr": true,
	"br": true, "table": true, "thead": true, "tbody": true, "tr": true, "th": true, "td": true,
}

type attr struct{ name, value string }

// parseTag reads the start tag at s[i]: its name, its attributes (values still
// escaped) and the index of its closing '>', or -1. Quoted values may contain
// '>' and spaces.
func parseTag(s string, i int) (string, []attr, int) {
	j := i + 1
	for j < len(s) && s[j] != ' ' && s[j] != '>' {
		j++
	}
	name := strings.ToLower(s[i+1 : j])
	var attrs []attr
	for {
		for j < len(s) && s[j] == ' ' {
			j++
		}
		if j >= len(s) {
			return name, attrs, -1
		}
		if s[j] == '>' {
			return name, attrs, j
		}
		start := j
		for j < len(s) && s[j] != '=' && s[j] != ' ' && s[j] != '>' {
			j++
		}
		a := attr{name: s[start:j]}
		if j < len(s) && s[j] == '=' {
			j++
			if j < len(s) && s[j] == '"' {
				end := strings.IndexByte(s[j+1:], '"')
				if end < 0 {
					return name, attrs, -1
				}
				a.value = s[j+1 : j+1+end]
				j = j + 1 + end + 1
			} else {
				vs := j
				for j < len(s) && s[j] != ' ' && s[j] != '>' {
					j++
				}
				a.value = s[vs:j]
			}
		}
		attrs = append(attrs, a)
	}
}

func TestHostileInputsStaySafe(t *testing.T) {
	for _, src := range hostileInputs {
		h, _, err := Render([]byte(src))
		if err != nil {
			t.Fatalf("Render(%q): %v", src, err)
		}
		if v := safetyViolations(h.String()); v != "" {
			t.Fatalf("input %q: %s\noutput: %s", src, v, h.String())
		}
	}
}

func TestHostileExactOutput(t *testing.T) {
	tests := []struct {
		name, src, want string
	}{
		{"javascript link is dropped to its text", "[x](javascript:alert(1))", "<p>x</p>\n"},
		{"mixed case javascript", "[x](JaVaScRiPt:alert(1))", "<p>x</p>\n"},
		{"entity-encoded javascript", "[x](&#106;avascript:alert(1))", "<p>x</p>\n"},
		{"tab inside scheme", "[x](java&#x09;script:alert(1))", "<p>x</p>\n"},
		{"javascript autolink is text", "<javascript:alert(1)>", "<p>javascript:alert(1)</p>\n"},
		{"unsafe image keeps its alt text", "![x](javascript:alert(1))", "<p>x</p>\n"},
		{"raw script is escaped", "<script>alert(1)</script>",
			"<p>&lt;script&gt;alert(1)&lt;/script&gt;</p>\n"},
		{"raw img handler is escaped", "<img src=x onerror=alert(1)>",
			"<p>&lt;img src=x onerror=alert(1)&gt;</p>\n"},
		{"unclosed fence runs to the end", "```\ncode", "<pre><code>code\n</code></pre>\n"},
		{"unclosed link is text", "[a](b", "<p>[a](b</p>\n"},
		{"unclosed strong is text", "**bold", "<p>**bold</p>\n"},
		{"unclosed autolink is text", "<http://x", "<p>&lt;http://x</p>\n"},
		{"unclosed image is text", "![x](", "<p>![x](</p>\n"},
		{"unclosed code span is text", "`code", "<p>`code</p>\n"},
		{"single tilde run is text", "~~x", "<p>~~x</p>\n"},
		{"empty block quote", "> ", "<blockquote>\n</blockquote>\n"},
		{"empty heading", "# ", `<h1 id="section"><a href="#section"></a></h1>` + "\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := render(t, tc.src)
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestUnsafeLinkStillShowsText(t *testing.T) {
	got, _ := render(t, "[click me](javascript:alert(1))")
	if !strings.Contains(got, "click me") || strings.Contains(got, "<a ") {
		t.Fatalf("got %q", got)
	}
}

func TestEventAttributeTextInTitleIsEscaped(t *testing.T) {
	got, _ := render(t, "[a](/ok \"x\\\" onmouseover=alert(1)\")")
	if strings.Contains(got, " onmouseover=") && !strings.Contains(got, "&#34;") {
		t.Fatalf("title not escaped: %q", got)
	}
	if v := safetyViolations(got); v != "" {
		t.Fatalf("%s: %s", v, got)
	}
}

// TestSafetyCheckerDetectsViolations keeps the checker honest: each bad output
// must be reported.
func TestSafetyCheckerDetectsViolations(t *testing.T) {
	bad := []string{
		`<script>x</script>`,
		`<p onclick="x">y</p>`,
		`<a href="javascript:x">y</a>`,
		`<a href=" JavaScript:x">y</a>`,
		`<a href="&#106;avascript:x">y</a>`,
		`<img src="vbscript:x">`,
		`<span>x</span>`,
	}
	for _, out := range bad {
		if safetyViolations(out) == "" {
			t.Fatalf("violation not detected in %q", out)
		}
	}
	if v := safetyViolations(`<img src="/a.png" alt="&lt;img onerror=x&gt;">`); v != "" {
		t.Fatalf("escaped alt text reported as a violation: %s", v)
	}
}
