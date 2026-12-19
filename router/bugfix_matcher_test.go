//go:build !js || !wasm

package router

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func TestNormalizePathIdempotent(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty", in: "", want: "/"},
		{name: "root", in: "/", want: "/"},
		{name: "single index", in: "/index.html", want: "/"},
		{name: "double index", in: "/index.html/index.html", want: "/"},
		{name: "sub double index", in: "/sub/index.html/index.html", want: "/sub"},
		{name: "sub triple index mixed case", in: "/sub/INDEX.HTML/Index.Html/index.html", want: "/sub"},
		{name: "sub double index with dots", in: "/sub/index.html/./foo/../index.html", want: "/sub"},
		{name: "sub index with double slash", in: "/sub/index.html//index.html", want: "/sub"},
		{name: "middle index preserved", in: "/index.html/foo", want: "/index.html/foo"},
		{name: "parent before index", in: "/../index.html", want: "/"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			once := normalizePath(tc.in)
			if once != tc.want {
				t.Errorf("got normalizePath(%q) = %q, want %q", tc.in, once, tc.want)
			}
			twice := normalizePath(once)
			if twice != once {
				t.Errorf("got normalizePath(normalizePath(%q)) = %q, want %q (idempotent)", tc.in, twice, once)
			}
		})
	}
}

func TestParsePatternRejectsDotSegments(t *testing.T) {
	rejected := []string{
		"/.",
		"/..",
		"/./",
		"/../",
		"/a/./b",
		"/a/../b",
		"/a/.",
		"/a/..",
	}
	for _, pat := range rejected {
		t.Run("reject/"+pat, func(t *testing.T) {
			var recovered any
			func() {
				defer func() { recovered = recover() }()
				m := New()
				m.Handle(pat, func(context.Context, *Context) h.Node { return h.T("dot") })
			}()
			if recovered == nil {
				t.Fatalf("got no panic for pattern %q, want panic with %q", pat, errcode.RouterConflict)
			}
			err, ok := recovered.(error)
			if !ok {
				t.Fatalf("got non-error panic %T (%v) for pattern %q, want %q", recovered, recovered, pat, errcode.RouterConflict)
			}
			if code, ok := errcode.CodeOf(err); !ok || code != errcode.RouterConflict {
				t.Fatalf("got panic code (%q, ok=%v) for %v, want %q", code, ok, err, errcode.RouterConflict)
			}
		})
	}

	accepted := []string{
		"/...",
		"/.well-known/security.txt",
		"/a.b",
		"/file..txt",
		"/a/.hidden/b",
	}
	for _, pat := range accepted {
		t.Run("accept/"+pat, func(t *testing.T) {
			m := New()
			m.Handle(pat, func(context.Context, *Context) h.Node { return h.T("ok") })
			res, err := m.Resolve(context.Background(), pat)
			if err != nil {
				t.Fatalf("Resolve(%q) error: %v", pat, err)
			}
			if res.NotFound {
				t.Errorf("got NotFound=true for %q, want match", pat)
			}
		})
	}
}

func BenchmarkNormalizePathClean(b *testing.B) {
	const p = "/users/42/settings"
	for b.Loop() {
		_ = normalizePath(p)
	}
}

func BenchmarkNormalizePathMixed(b *testing.B) {
	paths := []string{
		"/",
		"/users/42/settings",
		"/dashboard/",
		"/sub/index.html",
		"/sub/index.html/index.html",
		"/a/./b/../c//d",
	}
	i := 0
	for b.Loop() {
		_ = normalizePath(paths[i%len(paths)])
		i++
	}
}

func BenchmarkParsePattern(b *testing.B) {
	patterns := []string{
		"/",
		"/{$}",
		"/users/{id}",
		"/users/{id}/posts/{postID}",
		"/files/{rest...}",
		"/api/v1/health",
	}
	i := 0
	for b.Loop() {
		_ = parsePattern(patterns[i%len(patterns)])
		i++
	}
}
