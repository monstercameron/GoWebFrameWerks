//go:build !js || !wasm

package rpc

import (
	"context"
	"net"
	"net/http"
	"strings"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/peerctx"
)

// SSRHeaderBuffer buffers cookies and response headers written by RPC handlers
// during SSR before the initial HTML shell flushes.
type SSRHeaderBuffer struct {
	mu      sync.Mutex
	flushed bool
	headers http.Header
	cookies []*http.Cookie
}

// NewSSRHeaderBuffer creates an empty SSRHeaderBuffer.
func NewSSRHeaderBuffer() *SSRHeaderBuffer {
	return &SSRHeaderBuffer{
		headers: make(http.Header),
	}
}

// Flushed reports whether the buffer has already been flushed to the HTTP response.
func (b *SSRHeaderBuffer) Flushed() bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	f := b.flushed
	b.mu.Unlock()
	return f
}

// FlushTo applies all buffered headers and cookies to dst and marks the buffer
// flushed so subsequent SetCookie/ResponseHeader calls return FW-SSR-HEADERS-FLUSHED.
func (b *SSRHeaderBuffer) FlushTo(dst http.Header) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.flushed {
		return
	}
	b.flushed = true
	if dst == nil {
		return
	}
	for k, vals := range b.headers {
		// Cache-Control is a single policy: the buffered value replaces any
		// default already on dst instead of being appended next to it.
		if http.CanonicalHeaderKey(k) == "Cache-Control" {
			if len(vals) > 0 {
				dst.Set(k, vals[len(vals)-1])
			}
			continue
		}
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
	for _, c := range b.cookies {
		if v := c.String(); v != "" {
			dst.Add("Set-Cookie", v)
		}
	}
}

type ssrHeaderBufKey struct{}
type ssrHostKey struct{}

// WithSSRHeaders binds an *SSRHeaderBuffer (and optional request host) to ctx.
func WithSSRHeaders(ctx context.Context, buf *SSRHeaderBuffer, host string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx = context.WithValue(ctx, ssrHeaderBufKey{}, buf)
	if host != "" {
		ctx = context.WithValue(ctx, ssrHostKey{}, host)
	}
	return ctx
}

func isLocalhostHost(host string) bool {
	if host == "" {
		return false
	}
	h := host
	if parsed, _, err := net.SplitHostPort(host); err == nil {
		h = parsed
	}
	h = strings.ToLower(strings.Trim(h, "[]"))
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

// SetCookie buffers an HTTP cookie during SSR (forcing HttpOnly: true and
// defaulting SameSite: Lax, Path: "/", and Secure: true off localhost), or
// returns errcode.SSRHeadersFlushed if called after the SSR shell has flushed.
func SetCookie(ctx context.Context, c *http.Cookie) error {
	return setSSRCookie(ctx, c, true)
}

// SetClientCookie buffers a client-readable HTTP cookie during SSR (preserving
// c.HttpOnly as false and defaulting SameSite: Lax, Path: "/", and Secure: true
// off localhost), for non-sensitive UI hint cookies. Use SetCookie for session
// or authentication cookies.
func SetClientCookie(ctx context.Context, c *http.Cookie) error {
	return setSSRCookie(ctx, c, false)
}

func setSSRCookie(ctx context.Context, c *http.Cookie, forceHttpOnly bool) error {
	if c == nil {
		return nil
	}
	buf, _ := ctx.Value(ssrHeaderBufKey{}).(*SSRHeaderBuffer)
	if buf == nil {
		return nil
	}
	cp := *c
	if forceHttpOnly {
		cp.HttpOnly = true
	}
	if cp.SameSite == 0 {
		cp.SameSite = http.SameSiteLaxMode
	}
	if cp.Path == "" {
		cp.Path = "/"
	}
	host, _ := ctx.Value(ssrHostKey{}).(string)
	if !cp.Secure && !isLocalhostHost(host) {
		cp.Secure = true
	}

	buf.mu.Lock()
	defer buf.mu.Unlock()
	if buf.flushed {
		return errcode.New(errcode.SSRHeadersFlushed, "cannot set cookie after SSR headers flushed", nil)
	}
	buf.cookies = append(buf.cookies, &cp)
	return nil
}

// ResponseHeader buffers a response header during SSR, or returns
// errcode.SSRHeadersFlushed if called after the SSR shell has flushed.
func ResponseHeader(ctx context.Context, key, val string) error {
	buf, _ := ctx.Value(ssrHeaderBufKey{}).(*SSRHeaderBuffer)
	if buf == nil {
		return nil
	}
	buf.mu.Lock()
	defer buf.mu.Unlock()
	if buf.flushed {
		return errcode.New(errcode.SSRHeadersFlushed, "cannot set response header after SSR headers flushed", nil)
	}
	buf.headers.Set(key, val)
	return nil
}

// WithSSRDispatch configures ctx for in-process SSR RPC execution against reg,
// running the exact same Use middleware chain as HTTP requests while forbidding
// Action.Call during SSR GET.
func WithSSRDispatch(ctx context.Context, reg Registrar, req *http.Request) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	isGet := req == nil || req.Method == "" || req.Method == http.MethodGet
	ctx = context.WithValue(ctx, ssrModeKey{}, isGet)

	var headers http.Header
	var remoteAddr, clientAddr string
	if req != nil {
		headers = req.Header.Clone()
		remoteAddr = req.RemoteAddr
		clientAddr = resolvedClientAddr(peerctx.SSRLookup(ctx), req)
	} else {
		headers = make(http.Header)
	}
	reqID := requestIDFromRequest(req)

	dispatch := ssrDispatchFunc(func(dctx context.Context, m *procMeta, in any) (any, error) {
		registry := reg.RPCRegistry()
		if b, ok := reg.(*Binding); ok {
			if m = b.resolve(m); m == nil {
				return nil, errcode.New(errcode.RPCUnregistered, "rpc procedure is not active in binding", nil)
			}
		}
		if registry == nil || m.handler == nil {
			return nil, errcode.New(errcode.RPCUnregistered, "missing server handler for rpc procedure: "+m.name, nil)
		}
		registry.mu.RLock()
		mws := make([]Middleware, 0, len(registry.middlewares))
		for _, raw := range registry.middlewares {
			if mw, ok := raw.(Middleware); ok {
				mws = append(mws, mw)
			}
		}
		registry.mu.RUnlock()

		call := &Call{
			Name:       m.name,
			Kind:       m.kind,
			IsSSR:      true,
			RequestID:  reqID,
			Headers:    headers,
			RemoteAddr: remoteAddr,
			ClientAddr: clientAddr,
		}
		return invokeWithMiddleware(dctx, call, in, m.handler.(HandlerFunc), mws)
	})
	return context.WithValue(ctx, ssrDispatchKey{}, dispatch)
}
