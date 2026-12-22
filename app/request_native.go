//go:build !js || !wasm

package app

import (
	"context"
	"net/http"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/reqdep"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
)

type requestCtxKey struct{}

// withRequest attaches the request to an SSR render context. Cookie and Header
// read its headers from there. web/storage gets a new store seeded with its
// cookies, so storage.Cookie sees the visitor's cookies and no other state.
// The store is reachable only through the render context, so it is discarded
// with that context.
func withRequest(ctx context.Context, r *http.Request) context.Context {
	if r == nil {
		return ctx
	}
	ctx = context.WithValue(ctx, requestCtxKey{}, r.Header.Clone())
	st := storage.NewMemoryStorage()
	seed := storage.WithStorage(context.Background(), st)
	for _, c := range r.Cookies() {
		// SetCookie fails only for an empty name, which Cookies never yields
		// for a parsed request, so a failure here means there is nothing to seed.
		if err := storage.SetCookie(seed, c.Name, c.Value, storage.CookieOptions{}); err != nil {
			continue
		}
	}
	return storage.WithStorage(ctx, st)
}

// Cookie returns the value of the named cookie of the request being rendered.
// It reports false outside an SSR render or when the request has no such
// cookie. The render output then depends on the cookie, so the SSR route cache
// does not store it.
func Cookie(ctx context.Context, name string) (string, bool) {
	reqdep.NoteRead(ctx)
	if name == "" {
		return "", false
	}
	h, _ := ctx.Value(requestCtxKey{}).(http.Header)
	if h == nil {
		return "", false
	}
	c, err := (&http.Request{Header: h}).Cookie(name)
	if err != nil {
		return "", false
	}
	return c.Value, true
}

// Header returns the value of the named header of the request being rendered,
// with multiple values joined by ", ". It reports false outside an SSR render
// or when the request lacks the header. Like Cookie, a read marks the render
// as request-dependent for the SSR route cache. The Host header is not
// readable here; it is part of the cache key already.
func Header(ctx context.Context, name string) (string, bool) {
	reqdep.NoteRead(ctx)
	if name == "" {
		return "", false
	}
	h, _ := ctx.Value(requestCtxKey{}).(http.Header)
	vals := h.Values(name)
	if len(vals) == 0 {
		return "", false
	}
	return strings.Join(vals, ", "), true
}
