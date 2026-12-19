package sanitize

import (
	"strings"
	"testing"
)

// bugfixIssue20Candidates returns the candidate URLs of a srcset value. The
// sanitiser never emits a comma inside a candidate URL, so splitting on commas
// and taking the first ASCII-whitespace-delimited field recovers each URL.
func bugfixIssue20Candidates(ss string) []string {
	var out []string
	for _, part := range strings.Split(ss, ",") {
		part = strings.TrimLeft(part, " \t\n\r\f")
		if part == "" {
			continue
		}
		if i := strings.IndexAny(part, " \t\n\r\f"); i >= 0 {
			part = part[:i]
		}
		out = append(out, part)
	}
	return out
}

// bugfixIssue20WHATWGScheme returns the lowercased scheme that the WHATWG URL
// parser extracts from u, or "" when u has no scheme (a relative reference).
// Parsing follows the basic URL parser: strip leading and trailing C0 controls
// and spaces, remove every ASCII tab or newline, then a scheme exists only when
// the first character is an ASCII letter, every character up to the first ':'
// is a letter, digit, '+', '-' or '.', and no '/', '?' or '#' comes first.
func bugfixIssue20WHATWGScheme(u string) string {
	u = strings.TrimFunc(u, func(r rune) bool { return r <= 0x20 })
	u = strings.NewReplacer("\t", "", "\n", "", "\r", "").Replace(u)
	if u == "" || !isASCIILetter(u[0]) {
		return ""
	}
	for i := 0; i < len(u); i++ {
		c := u[i]
		switch {
		case c == ':':
			return strings.ToLower(u[:i])
		case isASCIILetter(c), c >= '0' && c <= '9', c == '+', c == '-', c == '.':
			continue
		default:
			return ""
		}
	}
	return ""
}

// bugfixIssue20SafeScheme reports whether scheme is on the framework URL
// allowlist (http, https, mailto, tel).
func bugfixIssue20SafeScheme(scheme string) bool {
	switch scheme {
	case "http", "https", "mailto", "tel":
		return true
	}
	return false
}

// TestBugfixIssue20SrcsetFragmentAndNeighbours covers issue #20: the fuzz
// target flagged "#jAvAsCript:" because a substring check found "javascript:".
// That string is a fragment-only reference, so it is safe and must survive
// sanitising unchanged. The neighbouring inputs pin the behaviour around it.
func TestBugfixIssue20SrcsetFragmentAndNeighbours(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "fragment with mixed-case scheme text", raw: "#jAvAsCript:", want: "#jAvAsCript:"},
		{name: "fragment inside multi-candidate srcset", raw: "a.png 1x, #jAvAsCript: 2x", want: "a.png 1x, #jAvAsCript: 2x"},
		{name: "query-only reference", raw: "?javascript:x", want: "?javascript:x"},
		{name: "absolute path", raw: "/javascript:x", want: "/javascript:x"},
		{name: "dot-relative path", raw: "./javascript:x", want: "./javascript:x"},
		{name: "leading space dropped", raw: " javascript:x", want: ""},
		{name: "leading control dropped", raw: "\x01javascript:x", want: ""},
		{name: "mixed case scheme", raw: "JaVaScRiPt:x", want: ""},
		{name: "tab inside scheme", raw: "java\tscript:x", want: ""},
		{name: "newline inside scheme", raw: "java\nscript:x", want: ""},
		{name: "blocked scheme as second candidate", raw: "a.png 1x, java\tscript: 2x", want: "a.png 1x"},
		{name: "hyphenated scheme", raw: "ms-settings:x", want: ""},
		{name: "hyphenated scheme as second candidate", raw: "a.png 1x, ms-settings:x 2x", want: "a.png 1x"},
		{name: "hyphenated javascript-like scheme", raw: "x-javascript:x", want: ""},
		{name: "hyphenated javascript-like scheme as second candidate", raw: "a.png 1x, x-javascript:x 2x", want: "a.png 1x"},
		{name: "view-source scheme", raw: "view-source:http://a", want: ""},
		{name: "view-source scheme as second candidate", raw: "a.png 1x, view-source:http://a 2x", want: "a.png 1x"},
		{name: "scheme ending in hyphen", raw: "a-:x", want: ""},
		{name: "scheme ending in hyphen as second candidate", raw: "a.png 1x, a-:x 2x", want: "a.png 1x"},
		{name: "scheme starting with hyphen is not a scheme", raw: "-a:x", want: ""},
		{name: "scheme starting with hyphen as second candidate", raw: "a.png 1x, -a:x 2x", want: "a.png 1x"},
		{name: "space inside scheme", raw: "a b:x", want: ""},
		{name: "space inside scheme as second candidate", raw: "a.png 1x, a b:x 2x", want: "a.png 1x"},
		{name: "tab in fragment is dropped", raw: "#java\tscript:x", want: ""},
		{name: "NUL in fragment is kept", raw: "#x\x00javascript:", want: "#x\x00javascript:"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Srcset(tc.raw)
			if got != tc.want {
				t.Fatalf("Srcset(%q) = %q, want %q", tc.raw, got, tc.want)
			}
			if again := Srcset(got); again != got {
				t.Fatalf("Srcset not idempotent: once=%q twice=%q", got, again)
			}
			for _, cand := range bugfixIssue20Candidates(got) {
				if s := bugfixIssue20WHATWGScheme(cand); s != "" && !bugfixIssue20SafeScheme(s) {
					t.Fatalf("candidate %q has blocked scheme %q", cand, s)
				}
			}
		})
	}
}

// TestBugfixIssue20URLNeighbours checks URL on the same neighbour inputs:
// fragments and relative references stay, scheme-bearing blocked values are
// replaced, and a second pass is a fixed point.
func TestBugfixIssue20URLNeighbours(t *testing.T) {
	tests := []struct {
		name   string
		raw    string
		want   string
		wantOK bool
	}{
		{name: "fragment", raw: "#jAvAsCript:", want: "#jAvAsCript:", wantOK: true},
		{name: "query", raw: "?javascript:x", want: "?javascript:x", wantOK: true},
		{name: "absolute path", raw: "/javascript:x", want: "/javascript:x", wantOK: true},
		{name: "dot path", raw: "./javascript:x", want: "./javascript:x", wantOK: true},
		{name: "leading space", raw: " javascript:x", want: "about:blank", wantOK: false},
		{name: "tab in scheme", raw: "java\tscript:x", want: "about:blank", wantOK: false},
		{name: "mixed case", raw: "JAVASCRIPT:x", want: "about:blank", wantOK: false},
		{name: "hyphenated scheme", raw: "ms-settings:x", want: "about:blank", wantOK: false},
		{name: "hyphenated javascript-like scheme", raw: "x-javascript:x", want: "about:blank", wantOK: false},
		{name: "view-source scheme", raw: "view-source:http://a", want: "about:blank", wantOK: false},
		{name: "scheme ending in hyphen", raw: "a-:x", want: "about:blank", wantOK: false},
		{name: "scheme starting with hyphen", raw: "-a:x", want: "about:blank", wantOK: false},
		{name: "space inside scheme", raw: "a b:x", want: "about:blank", wantOK: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := URL(tc.raw)
			if got != tc.want || ok != tc.wantOK {
				t.Fatalf("URL(%q) = (%q, %v), want (%q, %v)", tc.raw, got, ok, tc.want, tc.wantOK)
			}
			again, okAgain := URL(got)
			if again != got || okAgain != ok {
				t.Fatalf("URL not idempotent: once=(%q, %v) twice=(%q, %v)", got, ok, again, okAgain)
			}
		})
	}
}

// TestBugfixIssue20WHATWGScheme pins the scheme extraction used by the fuzz
// safety property so the property cannot silently become weaker or stricter.
func TestBugfixIssue20WHATWGScheme(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "fragment has no scheme", in: "#javascript:x", want: ""},
		{name: "query has no scheme", in: "?javascript:x", want: ""},
		{name: "path has no scheme", in: "/javascript:x", want: ""},
		{name: "relative with slash before colon", in: "a/b:c", want: ""},
		{name: "javascript scheme", in: "JavaScript:x", want: "javascript"},
		{name: "tab stripped before scheme", in: "java\tscript:x", want: "javascript"},
		{name: "leading space trimmed", in: "  vbscript:x", want: "vbscript"},
		{name: "control inside scheme is not a scheme", in: "java\x01script:x", want: ""},
		{name: "digit first is not a scheme", in: "1javascript:x", want: ""},
		{name: "hyphenated scheme", in: "ms-settings:x", want: "ms-settings"},
		{name: "hyphenated javascript-like scheme", in: "x-javascript:x", want: "x-javascript"},
		{name: "view-source scheme", in: "view-source:http://a", want: "view-source"},
		{name: "scheme ending in hyphen", in: "a-:x", want: "a-"},
		{name: "scheme starting with hyphen", in: "-a:x", want: ""},
		{name: "space inside scheme", in: "a b:x", want: ""},
		{name: "empty", in: "", want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := bugfixIssue20WHATWGScheme(tc.in); got != tc.want {
				t.Fatalf("scheme(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
