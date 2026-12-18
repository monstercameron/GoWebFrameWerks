//go:build !js || !wasm

package router_test

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

func FuzzParsePatternAndMatch(f *testing.F) {
	f.Add("/{$}", "/")
	f.Add("/users/{id}", "/users/42")
	f.Add("/files/{path...}", "/files/a/b/c")
	f.Add("/dashboard/", "/dashboard")
	f.Add("GET /bad", "/bad")
	f.Add("/{a}/bar", "/foo/bar")

	f.Fuzz(func(t *testing.T, pattern, reqPath string) {
		m := router.New()
		func() {
			defer func() {
				if r := recover(); r != nil {
					err, ok := r.(error)
					if !ok {
						t.Fatalf("unexpected non-error panic: %T", r)
					}
					if code, ok := errcode.CodeOf(err); !ok || code != errcode.RouterConflict {
						t.Fatalf("unexpected panic code %q: %v", code, err)
					}
				}
			}()
			m.Handle(pattern, func(context.Context, *router.Context) h.Node { return h.Text("ok") })
		}()
		_, _ = m.Resolve(context.Background(), reqPath)
	})
}

func FuzzSafeLocalRedirect(f *testing.F) {
	f.Add("/dashboard", "/")
	f.Add("//evil.com", "/login")
	f.Add(`\evil.com`, "/login")
	f.Add(`/\evil.com`, "/login")
	f.Add("https://evil.com", "/")
	f.Add("javascript:alert(1)", "/")

	f.Fuzz(func(t *testing.T, target, fallback string) {
		res := router.SafeLocalRedirect(target, fallback, 302)
		if res.Action != router.GuardRedirectLocal {
			t.Fatalf("unexpected action: %v", res.Action)
		}
		if res.Target == "" || res.Target[0] != '/' {
			t.Fatalf("unsafe target %q", res.Target)
		}
		if strings.HasPrefix(res.Target, "//") || strings.ContainsRune(res.Target, '\\') {
			t.Fatalf("open redirect target %q", res.Target)
		}
	})
}
