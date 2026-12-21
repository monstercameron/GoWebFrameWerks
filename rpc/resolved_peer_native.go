//go:build !js || !wasm

package rpc

import (
	"log/slog"
	"net"
	"net/http"

	"github.com/monstercameron/GoWebFrameWerks/internal/peerctx"
)

// WithResolvedPeer makes the handler use the endpoint validated by
// app.ResolvePeer in place of the socket peer and the Host header, for the
// cross-origin (CSRF) check, Call.ClientAddr and the client field of its
// security log records. It is off by default.
//
// Only a Peer that app.ResolvePeer stored in the request context is used, and
// ResolvePeer stores forwarded values only for a configured trusted proxy. A
// request with no Peer, including every request from an untrusted client that
// sends forged X-Forwarded-* headers, is judged on r.Host and Origin exactly as
// without this option. Place app.ResolvePeer outside the handler.
func WithResolvedPeer() HTTPHandlerOption {
	return func(c *httpHandlerConfig) { c.resolvedPeer = true }
}

// WithFormResolvedPeer is WithResolvedPeer for a form handler: the CSRF check
// and the same-origin Referer redirect use the validated external host. It is
// off by default.
func WithFormResolvedPeer() FormHandlerOption {
	return func(c *formHandlerConfig) { c.resolvedPeer = true }
}

// requestHost returns the validated external host when enabled and present,
// else r.Host.
func requestHost(enabled bool, r *http.Request) string {
	if enabled {
		if p, ok := peerctx.From(r.Context()); ok {
			return p.Host
		}
	}
	return r.Host
}

// resolvedClientAddr returns the validated client address, or "" when disabled
// or the request has no resolved Peer.
func resolvedClientAddr(enabled bool, r *http.Request) string {
	if !enabled {
		return ""
	}
	if p, ok := peerctx.From(r.Context()); ok && p.Client.IsValid() {
		return p.Client.String()
	}
	return ""
}

// resolvedPeerCSRF is http.CrossOriginProtection.Handler with the request's
// Host replaced by the validated external host for the check only. Every other
// rule of the protection (methods, Sec-Fetch-Site, trusted origins) is the
// standard library's.
func resolvedPeerCSRF(cop *http.CrossOriginProtection, next, deny http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chk := r
		if p, ok := peerctx.From(r.Context()); ok && p.Host != r.Host {
			chk = r.WithContext(r.Context())
			chk.Host = p.Host
		}
		if err := cop.Check(chk); err != nil {
			deny.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// rateLimitAddr returns the RemoteAddr a rate-limit key function should see
// for call: the validated client address (as host:0) when useResolved is set
// and the call carries one, else call.RemoteAddr.
func rateLimitAddr(useResolved bool, call *Call) string {
	if useResolved && call.ClientAddr != "" {
		return net.JoinHostPort(call.ClientAddr, "0")
	}
	return call.RemoteAddr
}

// securityLogger returns l with a client attribute when the validated client
// address is available, and l unchanged otherwise, so the default log record
// does not change.
func securityLogger(l *slog.Logger, enabled bool, r *http.Request) *slog.Logger {
	if addr := resolvedClientAddr(enabled, r); addr != "" {
		return l.With("client", addr)
	}
	return l
}
