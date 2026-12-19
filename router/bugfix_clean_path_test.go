package router

import (
	"path"
	"testing"
)

func TestBugfixCleanAbsPathMatchesPathClean(t *testing.T) {
	segs := []string{"", ".", "..", "a", "bc", "...", ".a", "a.", "%2e"}
	var gen func(prefix string, depth int)
	cases := []string{"/", "//", "/a/", "/a//b/./c/../d/", "/../..", "/a/b/../../..", "/a/./", "/.", "/..", "/index.html/"}
	gen = func(prefix string, depth int) {
		if depth == 0 {
			cases = append(cases, prefix)
			return
		}
		for _, s := range segs {
			gen(prefix+"/"+s, depth-1)
		}
	}
	for d := 1; d <= 4; d++ {
		gen("", d)
	}
	for _, in := range cases {
		if got, want := cleanAbsPath(in), path.Clean(in); got != want {
			t.Errorf("cleanAbsPath(%q) = %q, want %q", in, got, want)
		}
	}
}
