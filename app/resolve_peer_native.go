//go:build !js || !wasm

package app

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/peerctx"
)

type peerContextKey struct{}

// Peer is the request endpoint resolved once by ResolvePeer. It records what
// the request looked like from outside the trusted proxies, next to the socket
// peer that actually connected. It grants no authority by itself: callers
// decide what, if anything, a value is allowed to authorize.
type Peer struct {
	// Host is the lowercase external host, with its port when one was given.
	// It is host[:port] where host is a DNS name, an IPv4 address or a bracketed
	// IPv6 literal.
	Host string
	// Scheme is "http" or "https".
	Scheme string
	// Client is the canonical client address with IPv4-mapped IPv6 unmapped.
	// It is the zero Addr when RemoteAddr is not an IP:port pair.
	Client netip.Addr
	// Raw is the unmodified RemoteAddr supplied by the server.
	Raw string
}

// PeerFrom returns the Peer stored in ctx by ResolvePeer.
func PeerFrom(ctx context.Context) (Peer, bool) {
	p, ok := ctx.Value(peerContextKey{}).(Peer)
	return p, ok
}

// ResolvePeer returns outer middleware that resolves the client address, host
// and scheme once per request and stores them for PeerFrom.
//
// X-Forwarded-For, X-Forwarded-Proto and X-Forwarded-Host are honoured only
// when the immediate socket peer lies inside trustedCIDRs; from any other peer
// they are ignored and the socket address, r.Host and the TLS state are used.
// For a trusted peer, the X-Forwarded-For chain is read right to left and the
// first address outside trustedCIDRs is the client. A trusted peer that sends
// a duplicated forwarding header, a malformed value, or the Forwarded header
// (which this middleware does not interpret) is answered with 400, because the
// fields would be ambiguous. Host values, forwarded or not, must be valid
// host[:port].
//
// ResolvePeer panics with errcode.AppInvalidConfig when a trusted CIDR does not
// parse, so a misconfigured trust list fails at construction. With no CIDRs no
// peer is trusted. The middleware grants no authority by itself; wiring the
// result into origin, CSRF, CORS, authentication or quota decisions is the
// caller's choice.
func ResolvePeer(trustedCIDRs ...string) func(http.Handler) http.Handler {
	trusted := make([]netip.Prefix, 0, len(trustedCIDRs))
	for _, raw := range trustedCIDRs {
		p, err := netip.ParsePrefix(raw)
		if err != nil {
			panic(errcode.New(errcode.AppInvalidConfig, "app: invalid trusted proxy CIDR "+raw, err))
		}
		trusted = append(trusted, p.Masked())
	}
	return func(next http.Handler) http.Handler {
		if next == nil {
			next = http.NotFoundHandler()
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			peer, msg := resolvePeer(r, trusted)
			if msg != "" {
				http.Error(w, msg, http.StatusBadRequest)
				return
			}
			ctx := context.WithValue(r.Context(), peerContextKey{}, peer)
			ctx = peerctx.With(ctx, peerctx.Peer{Host: peer.Host, Scheme: peer.Scheme, Client: peer.Client})
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// resolvePeer returns the resolved Peer, or a non-empty message when the
// request must be rejected.
func resolvePeer(r *http.Request, trusted []netip.Prefix) (Peer, string) {
	peer := Peer{Host: r.Host, Scheme: "http", Raw: r.RemoteAddr}
	if r.TLS != nil {
		peer.Scheme = "https"
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		if a, err := netip.ParseAddr(host); err == nil {
			peer.Client = a.Unmap()
		}
	}
	if peer.Client.IsValid() && prefixesContain(trusted, peer.Client) {
		if len(r.Header.Values("Forwarded")) > 0 {
			return Peer{}, "unsupported Forwarded header"
		}
		for _, name := range [...]string{"X-Forwarded-For", "X-Forwarded-Proto", "X-Forwarded-Host"} {
			if len(r.Header.Values(name)) > 1 {
				return Peer{}, "ambiguous forwarding headers"
			}
		}
		if v := r.Header.Values("X-Forwarded-For"); len(v) == 1 {
			// Right to left: the first address outside the trusted set is the
			// client; a fully trusted chain resolves to its leftmost entry.
			parts := strings.Split(v[0], ",")
			resolved := false
			for i := len(parts) - 1; i >= 0; i-- {
				a, err := netip.ParseAddr(strings.TrimSpace(parts[i]))
				if err != nil {
					return Peer{}, "invalid forwarding chain"
				}
				a = a.Unmap()
				if !resolved {
					peer.Client = a
					resolved = !prefixesContain(trusted, a)
				}
			}
		}
		if v := r.Header.Values("X-Forwarded-Proto"); len(v) == 1 {
			if v[0] != "http" && v[0] != "https" {
				return Peer{}, "invalid forwarded scheme"
			}
			peer.Scheme = v[0]
		}
		if v := r.Header.Values("X-Forwarded-Host"); len(v) == 1 {
			peer.Host = v[0]
		}
	}
	peer.Host = strings.ToLower(peer.Host)
	if !validHostPort(peer.Host) {
		return Peer{}, "invalid host"
	}
	return peer, ""
}

func prefixesContain(prefixes []netip.Prefix, a netip.Addr) bool {
	for _, p := range prefixes {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// validHostPort reports whether s is host[:port] with a DNS-style name, an
// IPv4 address or a bracketed IPv6 literal. It is deliberately strict: any
// byte that could change how a URL is parsed is rejected.
func validHostPort(s string) bool {
	if s == "" {
		return false
	}
	host, port := s, ""
	if s[0] == '[' {
		end := strings.IndexByte(s, ']')
		if end < 0 {
			return false
		}
		a, err := netip.ParseAddr(s[1:end])
		if err != nil || !a.Is6() || a.Zone() != "" {
			return false
		}
		host, port = "", s[end+1:]
		if port != "" {
			if port[0] != ':' {
				return false
			}
			port = port[1:]
			if port == "" {
				return false
			}
		}
		return validPort(port)
	}
	if i := strings.IndexByte(s, ':'); i >= 0 {
		host, port = s[:i], s[i+1:]
		if !validPort(port) || port == "" {
			return false
		}
	}
	if host == "" {
		return false
	}
	for i := 0; i < len(host); i++ {
		c := host[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '.', c == '_':
		default:
			return false
		}
	}
	return true
}

// validPort accepts an empty string (no port) or 1-5 digits up to 65535.
func validPort(p string) bool {
	if p == "" {
		return true
	}
	if len(p) > 5 {
		return false
	}
	n := 0
	for i := 0; i < len(p); i++ {
		if p[i] < '0' || p[i] > '9' {
			return false
		}
		n = n*10 + int(p[i]-'0')
	}
	return n <= 65535
}
