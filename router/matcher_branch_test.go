package router

import "testing"

// panicked reports whether fn panics, returning the recovered value.
func panicked(fn func()) (recovered any) {
	defer func() { recovered = recover() }()
	fn()
	return nil
}

// Each invalid pattern hits one rejection branch of parsePattern. A panic is
// the documented registration failure (coded RouterConflict), so the table
// only checks that the branch fires.
func TestParsePatternRejectsInvalidForms(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
	}{
		{"empty", ""},
		{"no leading slash", "a"},
		{"space", "/a b"},
		{"empty middle segment", "/a//b"},
		{"partial wildcard", "/a/x{y}"},
		{"wildcard suffix", "/a/{y}z"},
		{"multi wildcard not final", "/{x...}/z"},
		{"empty multi wildcard name", "/{...}"},
		{"duplicate wildcard", "/{a}/{a}"},
		{"nested braces", "/{a{b}}"},
		{"exact end not final", "/{$}/b"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if r := panicked(func() { parsePattern(tc.pattern) }); r == nil {
				t.Fatalf("parsePattern(%q) did not panic, want a rejection", tc.pattern)
			}
		})
	}
}

// Valid forms parse without panicking; these cover the canonical-form branches.
func TestParsePatternAcceptsCanonicalForms(t *testing.T) {
	for _, raw := range []string{"/", "/{$}", "/a/", "/a/{$}", "/a/{x...}", "/a/{x}/b"} {
		t.Run(raw, func(t *testing.T) {
			if r := panicked(func() { parsePattern(raw) }); r != nil {
				t.Fatalf("parsePattern(%q) panicked with %v, want no panic", raw, r)
			}
		})
	}
}

func TestJoinPrefixNormalizesSlashes(t *testing.T) {
	tests := []struct {
		name, base, sub, want string
	}{
		{"empty sub keeps base", "/a", "", "/a"},
		{"root sub keeps base", "/a", "/", "/a"},
		{"empty base takes sub", "", "/b", "/b"},
		{"root base takes sub", "/", "/b", "/b"},
		{"trailing slashes trimmed", "/a/", "/b/", "/a/b"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := joinPrefix(tc.base, tc.sub); got != tc.want {
				t.Fatalf("joinPrefix(%q, %q) = %q, want %q", tc.base, tc.sub, got, tc.want)
			}
		})
	}
}

func TestJoinPatternRejectsBadPatterns(t *testing.T) {
	tests := []struct {
		name, prefix, pattern string
		wantPanic             bool
	}{
		{"space in pattern", "/a", "/b c", true},
		{"empty pattern", "/a", "", true},
		{"method prefix not allowed", "/a", "GET /b", true},
		{"joined", "/a", "/b", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := panicked(func() { joinPattern(tc.prefix, tc.pattern) })
			if (r != nil) != tc.wantPanic {
				t.Fatalf("joinPattern(%q, %q) panicked = %v, want %v", tc.prefix, tc.pattern, r != nil, tc.wantPanic)
			}
		})
	}
}

// joinPattern returns the joined pattern for the normal, root and exact-end
// forms; the exact-end form collapses to the prefix.
func TestJoinPatternJoinsForms(t *testing.T) {
	tests := []struct {
		name, prefix, pattern, want string
	}{
		{"joins prefix and pattern", "/a", "/b", "/a/b"},
		{"root pattern keeps prefix", "/a", "/", "/a"},
		{"empty prefix keeps pattern", "", "/b", "/b"},
		{"exact end collapses to prefix", "/a", "/{$}", "/a"},
		{"trailing slash trimmed before join", "/a/", "/b", "/a/b"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := joinPattern(tc.prefix, tc.pattern); got != tc.want {
				t.Fatalf("joinPattern(%q, %q) = %q, want %q", tc.prefix, tc.pattern, got, tc.want)
			}
		})
	}
}

// cleanAbsPath normalizes dot segments, repeated slashes and trailing slashes,
// and clamps ".." at the root.
func TestCleanAbsPathNormalizes(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"already clean", "/a/b", "/a/b"},
		{"single trailing slash trimmed", "/a/b/", "/a/b"},
		{"dot segment removed", "/a/./b", "/a/b"},
		{"dot-dot removes previous segment", "/a/b/../c", "/a/c"},
		{"dot-dot at root is clamped", "/../x", "/x"},
		{"repeated slashes collapse", "/a//b", "/a/b"},
		{"trailing dot-dot leaves parent", "/a/b/..", "/a"},
		{"root stays root", "/", "/"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := cleanAbsPath(tc.in); got != tc.want {
				t.Fatalf("cleanAbsPath(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// A plain wildcard and a multi-segment wildcard may not share a name.
func TestParsePatternRejectsDuplicateWildcardAcrossKinds(t *testing.T) {
	if r := panicked(func() { parsePattern("/{a}/{a...}") }); r == nil {
		t.Fatal("parsePattern(\"/{a}/{a...}\") did not panic, want duplicate-name rejection")
	}
}

// "/{$}/" canonicalizes to the exact-end pattern.
func TestParsePatternTrailingSlashExactEnd(t *testing.T) {
	if r := panicked(func() { parsePattern("/{$}/") }); r != nil {
		t.Fatalf("parsePattern(\"/{$}/\") panicked with %v, want canonical exact-end", r)
	}
}
