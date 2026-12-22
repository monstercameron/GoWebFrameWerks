//go:build !js || !wasm

package rpc

import (
	"context"
	"net/http"

	"github.com/monstercameron/GoWebFrameWerks/internal/reqdep"
)

type callCtxKey struct{}

// withCall attaches call to ctx for handlers and middleware. invokeWithMiddleware
// calls it, so every transport (HTTP, SSR dispatch, forms, streams, uploads)
// exposes the request the same way.
func withCall(ctx context.Context, call *Call) context.Context {
	return context.WithValue(ctx, callCtxKey{}, call)
}

// CallFromContext returns a copy of the Call for the RPC being handled under
// ctx, and reports false outside a handler. The copy and its Headers are
// independent of the request and of other middleware, so changing them does
// not affect the response or later handlers. Reading the call marks the render
// as request-dependent for the SSR route cache.
func CallFromContext(ctx context.Context) (*Call, bool) {
	reqdep.NoteRead(ctx)
	c, ok := ctx.Value(callCtxKey{}).(*Call)
	if !ok || c == nil {
		return nil, false
	}
	cp := *c
	cp.Headers = make(http.Header, len(c.Headers))
	for k, vals := range c.Headers {
		cp.Headers[k] = append([]string(nil), vals...)
	}
	return &cp, true
}

// Cookie returns the request cookie named name for the RPC being handled under
// ctx. It reports false when the request has no such cookie or ctx is outside a
// handler. The returned cookie is parsed fresh for each call. Like
// CallFromContext, a read marks the render as request-dependent for the SSR
// route cache.
func Cookie(ctx context.Context, name string) (*http.Cookie, bool) {
	reqdep.NoteRead(ctx)
	c, ok := ctx.Value(callCtxKey{}).(*Call)
	if !ok || c == nil || name == "" {
		return nil, false
	}
	cookie, err := (&http.Request{Header: c.Headers}).Cookie(name)
	if err != nil {
		return nil, false
	}
	return cookie, true
}

// RequestHeader returns the first value of the request header key for the RPC
// being handled under ctx, or "" when the header is absent or ctx is outside a
// handler. Like Cookie, a read marks the render as request-dependent for the
// SSR route cache.
func RequestHeader(ctx context.Context, key string) string {
	reqdep.NoteRead(ctx)
	c, ok := ctx.Value(callCtxKey{}).(*Call)
	if !ok || c == nil {
		return ""
	}
	return c.Headers.Get(key)
}
