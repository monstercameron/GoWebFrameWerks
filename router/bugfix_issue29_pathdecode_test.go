package router

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/racedetect"
)

// bugfixIssue29Resolve registers pattern with a no-op page and resolves rawURL
// through a fresh Mux, returning the match result.
func bugfixIssue29Resolve(t *testing.T, pattern, rawURL string) *MatchResult {
	t.Helper()
	m := New()
	m.Handle(pattern, func(context.Context, *Context) h.Node { return h.T("ok") })
	res, err := m.Resolve(context.Background(), rawURL)
	if err != nil {
		t.Fatalf("got error %v resolving %q, want nil", err, rawURL)
	}
	return res
}

// TestBugfixIssue29PathDecode covers UI-07: route literals and params match the
// percent-decoded path segment, with segment boundaries decided on the raw path.
func TestBugfixIssue29PathDecode(t *testing.T) {
	tests := []struct {
		name        string
		pattern     string
		rawURL      string
		wantMatch   bool
		wantParam   string
		paramName   string
		wantPattern string
	}{
		{name: "space_param_decoded", pattern: "/u/{id}", rawURL: "/u/a%20b", wantMatch: true, paramName: "id", wantParam: "a b"},
		{name: "non_ascii_literal_matches_encoded_request", pattern: "/café", rawURL: "/caf%C3%A9", wantMatch: true},
		{name: "non_ascii_literal_matches_raw_request", pattern: "/café", rawURL: "/café", wantMatch: true},
		{name: "encoded_literal_pattern_matches_decoded_request", pattern: "/caf%C3%A9", rawURL: "/café", wantMatch: true},
		{name: "encoded_slash_is_not_separator", pattern: "/f/{name}", rawURL: "/f/a%2Fb", wantMatch: true, paramName: "name", wantParam: "a/b"},
		{name: "encoded_slash_does_not_add_segment", pattern: "/f/{name}", rawURL: "/f/a%2Fb/c", wantMatch: false},
		{name: "wildcard_decodes_each_segment", pattern: "/files/{rest...}", rawURL: "/files/a%20b/c%2Fd", wantMatch: true, paramName: "rest", wantParam: "a b/c/d"},
		{name: "encoded_literal_segment_matches", pattern: "/admin", rawURL: "/%61dmin", wantMatch: true},
		{name: "encoded_dot_dot_is_not_cleaned", pattern: "/a/{x}", rawURL: "/a/%2e%2e", wantMatch: true, paramName: "x", wantParam: ".."},
		{name: "encoded_dot_dot_does_not_escape_prefix", pattern: "/b", rawURL: "/a/%2e%2e/b", wantMatch: false},
		{name: "lowercase_hex_decodes", pattern: "/u/{id}", rawURL: "/u/%c3%a9", wantMatch: true, paramName: "id", wantParam: "é"},
		{name: "double_encoding_decodes_once", pattern: "/u/{id}", rawURL: "/u/%2520", wantMatch: true, paramName: "id", wantParam: "%20"},
		{name: "invalid_lone_percent_left_as_is", pattern: "/u/{id}", rawURL: "/u/100%", wantMatch: true, paramName: "id", wantParam: "100%"},
		{name: "invalid_hex_left_as_is", pattern: "/u/{id}", rawURL: "/u/%ZZ", wantMatch: true, paramName: "id", wantParam: "%ZZ"},
		{name: "truncated_escape_left_as_is", pattern: "/u/{id}", rawURL: "/u/%4", wantMatch: true, paramName: "id", wantParam: "%4"},
		{name: "invalid_then_valid_escape", pattern: "/u/{id}", rawURL: "/u/%4%20", wantMatch: true, paramName: "id", wantParam: "%4 "},
		{name: "invalid_escape_literal_still_compares_raw", pattern: "/%ZZ", rawURL: "/%ZZ", wantMatch: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res := bugfixIssue29Resolve(t, tc.pattern, tc.rawURL)
			matched := !res.NotFound
			if matched != tc.wantMatch {
				t.Fatalf("got matched=%v, want matched=%v for %q against %q", matched, tc.wantMatch, tc.rawURL, tc.pattern)
			}
			if tc.paramName == "" {
				return
			}
			if got := res.Location.Params[tc.paramName]; got != tc.wantParam {
				t.Fatalf("got param %s=%q, want %q", tc.paramName, got, tc.wantParam)
			}
		})
	}
}

// TestBugfixIssue29ReservedRoundTrip checks that a value encoded on build by
// url.PathEscape decodes on match to the original value, for reserved
// characters and non-ASCII input.
func TestBugfixIssue29ReservedRoundTrip(t *testing.T) {
	values := []string{
		"plain",
		"a b",
		"a/b",
		"a%b",
		"a?b",
		"a#b",
		"a+b",
		"a&b=c",
		"a;b:c@d",
		"[v6]",
		"café",
		"%2F",
		"..",
		".",
	}
	for _, v := range values {
		t.Run(v, func(t *testing.T) {
			// Why: a raw "." or ".." segment is cleaned as traversal before matching,
			// so callers must send dots as %2E; url.PathEscape leaves them as-is.
			raw := "/u/" + strings.ReplaceAll(url.PathEscape(v), ".", "%2E")
			res := bugfixIssue29Resolve(t, "/u/{id}", raw)
			if res.NotFound {
				t.Fatalf("got NotFound for %q, want match", raw)
			}
			if got := res.Location.Params["id"]; got != v {
				t.Fatalf("got id %q, want %q (from %q)", got, v, raw)
			}
		})
	}
}

// TestBugfixIssue29UnescapeNoPercentNoAlloc checks that a segment without '%'
// is returned unchanged and costs no allocation on the matching path.
func TestBugfixIssue29UnescapeNoPercentNoAlloc(t *testing.T) {
	const seg = "plain-segment_value.1"
	var got string
	if out := unescapePathSegment(seg); out != seg {
		t.Fatalf("got %q, want %q", out, seg)
	}
	allocs := testing.AllocsPerRun(100, func() { got = unescapePathSegment(seg) })
	if got != seg {
		t.Fatalf("got %q, want %q", got, seg)
	}
	if racedetect.Enabled {
		t.Skip("allocation counts are not comparable under -race")
	}
	if allocs != 0 {
		t.Fatalf("got %v allocs/op, want 0", allocs)
	}
}

// TestBugfixIssue29WildcardDecodedValue checks, through the public Resolve API,
// that a multi-segment wildcard binds each raw segment decoded, joined with '/',
// including encoded slashes, bare and truncated '%', invalid hex, and %2E%2E.
func TestBugfixIssue29WildcardDecodedValue(t *testing.T) {
	tests := []struct {
		name string
		segs []string
		want string
	}{
		{name: "encoded_slash", segs: []string{"a%2Fb"}, want: "a/b"},
		{name: "encoded_percent", segs: []string{"a%25b"}, want: "a%b"},
		{name: "trailing_percent", segs: []string{"100%"}, want: "100%"},
		{name: "truncated_escape", segs: []string{"x%4"}, want: "x%4"},
		{name: "invalid_hex", segs: []string{"%ZZ"}, want: "%ZZ"},
		{name: "lower_and_upper_slash", segs: []string{"%2f%2F"}, want: "//"},
		{name: "percent_then_segment", segs: []string{"a%", "b"}, want: "a%/b"},
		{name: "truncated_then_segment", segs: []string{"%4", "1"}, want: "%4/1"},
		{name: "encoded_slash_between_segments", segs: []string{"x", "%2F", "y"}, want: "x///y"},
		{name: "encoded_dot_dot_is_text", segs: []string{"%2E%2E"}, want: ".."},
		{name: "encoded_dot_dot_then_segment", segs: []string{"%2E%2E", "b"}, want: "../b"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res := bugfixIssue29Resolve(t, "/w/{rest...}", "/w/"+strings.Join(tc.segs, "/"))
			if res.NotFound {
				t.Fatalf("got NotFound, want match")
			}
			if got := res.Location.Params["rest"]; got != tc.want {
				t.Fatalf("got rest=%q, want %q", got, tc.want)
			}
		})
	}
}

// TestBugfixIssue29UnescapedMatchAllocs guards the hot matching path: matching
// an unescaped path allocates no more than the base matcher (3 allocs for the
// one-param route: the param map plus the split segments).
func TestBugfixIssue29UnescapedMatchAllocs(t *testing.T) {
	if racedetect.Enabled {
		t.Skip("allocation counts are not comparable under -race")
	}
	m := New()
	m.Handle("/static/a/b/c/d", func(context.Context, *Context) h.Node { return h.T("s") })
	m.Handle("/users/{id}/posts/{post}", func(context.Context, *Context) h.Node { return h.T("p") })
	const raw = "/users/alice/posts/42"
	var route *compiledRoute
	allocs := testing.AllocsPerRun(200, func() { route, _ = m.root.match(raw) })
	if route == nil {
		t.Fatalf("got no match for %q, want match", raw)
	}
	const wantMax = 3
	if allocs > wantMax {
		t.Fatalf("got %v allocs/op for unescaped match, want <= %d", allocs, wantMax)
	}
}

// TestBugfixIssue29EncodedDotDotNotTraversal checks that %2E%2E is matched as a
// literal segment value and never cleaned into a parent-directory step.
func TestBugfixIssue29EncodedDotDotNotTraversal(t *testing.T) {
	m := New()
	m.Handle("/a", func(context.Context, *Context) h.Node { return h.T("a") })
	m.Handle("/a/{x}", func(context.Context, *Context) h.Node { return h.T("param") })

	res, err := m.Resolve(context.Background(), "/a/%2E%2E")
	if err != nil {
		t.Fatalf("got error %v, want nil", err)
	}
	if res.NotFound {
		t.Fatalf("got NotFound, want match of /a/{x}")
	}
	if got := res.Location.Pattern; got != "/a/{x}" {
		t.Fatalf("got pattern %q, want %q", got, "/a/{x}")
	}
	if got := res.Location.Params["x"]; got != ".." {
		t.Fatalf("got x=%q, want %q", got, "..")
	}
	if got := res.Location.Path; got != "/a/%2E%2E" {
		t.Fatalf("got path %q, want %q (not cleaned)", got, "/a/%2E%2E")
	}
}
