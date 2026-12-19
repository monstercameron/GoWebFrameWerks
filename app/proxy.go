//go:build !js || !wasm

package app

import (
	"net/http"
	"strings"
)

// ProxyAction specifies what the explicit request proxy boundary does with an
// incoming HTTP request before SSR caches, ISR handlers, or routes execute.
type ProxyAction uint8

const (
	// ProxyActionNext forwards the request to the downstream handler.
	ProxyActionNext ProxyAction = iota
	// ProxyActionRedirect responds immediately with a 3xx redirect without calling next.
	ProxyActionRedirect
	// ProxyActionRewrite rewrites r.URL.Path on a cloned request and forwards to next.
	ProxyActionRewrite
	// ProxyActionDeny responds immediately with a 4xx/5xx error without calling next.
	ProxyActionDeny
)

// ProxyDecision describes the action and header mutations produced by a proxy
// boundary callback.
type ProxyDecision struct {
	Action          ProxyAction
	Location        string
	Status          int
	RewritePath     string
	Message         string
	ResponseHeaders http.Header
	RequestHeaders  http.Header
}

// ProxyNext forwards the request to the downstream handler unchanged.
func ProxyNext() ProxyDecision {
	return ProxyDecision{Action: ProxyActionNext}
}

// ProxyRedirect returns a redirect decision (defaulting to 307 Temporary Redirect
// when status is outside 300-399). CRLF and NUL bytes are stripped from location.
func ProxyRedirect(location string, status int) ProxyDecision {
	if status < 300 || status >= 400 {
		status = http.StatusTemporaryRedirect
	}
	return ProxyDecision{
		Action:   ProxyActionRedirect,
		Location: sanitizeHeaderValue(location),
		Status:   status,
	}
}

// ProxyRewrite rewrites r.URL.Path cleanly on a cloned *http.Request before
// forwarding to the downstream handler.
func ProxyRewrite(path string) ProxyDecision {
	clean := sanitizeHeaderValue(path)
	if clean != "" && !strings.HasPrefix(clean, "/") {
		clean = "/" + clean
	}
	return ProxyDecision{
		Action:      ProxyActionRewrite,
		RewritePath: clean,
	}
}

// ProxyDeny terminates the request at the proxy boundary without calling next,
// defaulting to 403 Forbidden when status is outside 400-599.
func ProxyDeny(status int, message string) ProxyDecision {
	if status < 400 || status >= 600 {
		status = http.StatusForbidden
	}
	if message == "" {
		message = http.StatusText(status)
	}
	return ProxyDecision{
		Action:  ProxyActionDeny,
		Status:  status,
		Message: message,
	}
}

// WithHeader returns a copy of d with response header k set to v.
func (d ProxyDecision) WithHeader(k, v string) ProxyDecision {
	k = strings.TrimSpace(k)
	if k == "" || containsCRLFOrNul(k) {
		return d
	}
	cloned := d.ResponseHeaders.Clone()
	if cloned == nil {
		cloned = make(http.Header, 1)
	}
	cloned.Set(k, sanitizeHeaderValue(v))
	d.ResponseHeaders = cloned
	return d
}

// WithRequestHeader returns a copy of d with downstream request header k set to v
// (useful for injecting A/B bucket headers or verified user IDs).
func (d ProxyDecision) WithRequestHeader(k, v string) ProxyDecision {
	k = strings.TrimSpace(k)
	if k == "" || containsCRLFOrNul(k) {
		return d
	}
	cloned := d.RequestHeaders.Clone()
	if cloned == nil {
		cloned = make(http.Header, 1)
	}
	cloned.Set(k, sanitizeHeaderValue(v))
	d.RequestHeaders = cloned
	return d
}

// WithProxy returns middleware that executes fn BEFORE downstream SSR caches,
// ISR registries, or route handlers.
func WithProxy(fn func(*http.Request) ProxyDecision) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return NewProxyMiddleware(next, fn)
	}
}

// NewProxyMiddleware wraps next with an explicit, auditable request proxy
// boundary running before any cache or route handler.
func NewProxyMiddleware(next http.Handler, fn func(*http.Request) ProxyDecision) http.Handler {
	if next == nil {
		next = http.NotFoundHandler()
	}
	if fn == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		decision := fn(r)

		for k, vals := range decision.ResponseHeaders {
			cp := make([]string, len(vals))
			copy(cp, vals)
			w.Header()[k] = cp
		}

		switch decision.Action {
		case ProxyActionDeny:
			status := decision.Status
			if status < 400 || status >= 600 {
				status = http.StatusForbidden
			}
			msg := decision.Message
			if msg == "" {
				msg = http.StatusText(status)
			}
			if w.Header().Get("Cache-Control") == "" {
				w.Header().Set("Cache-Control", "private, no-store")
			}
			http.Error(w, msg, status)
			return

		case ProxyActionRedirect:
			status := decision.Status
			if status < 300 || status >= 400 {
				status = http.StatusTemporaryRedirect
			}
			loc := sanitizeHeaderValue(decision.Location)
			if loc == "" {
				loc = "/"
			}
			http.Redirect(w, r, loc, status)
			return

		case ProxyActionRewrite:
			cloned := r.Clone(r.Context())
			if decision.RewritePath != "" {
				cloned.URL.Path = decision.RewritePath
				cloned.URL.RawPath = ""
			}
			applyRequestHeaders(cloned.Header, decision.RequestHeaders)
			next.ServeHTTP(w, cloned)
			return

		default:
			req := r
			if len(decision.RequestHeaders) > 0 {
				req = r.Clone(r.Context())
				applyRequestHeaders(req.Header, decision.RequestHeaders)
			}
			next.ServeHTTP(w, req)
		}
	})
}

func applyRequestHeaders(dst, src http.Header) {
	if len(src) == 0 {
		return
	}
	for k, vals := range src {
		cp := make([]string, len(vals))
		copy(cp, vals)
		dst[k] = cp
	}
}

func containsCRLFOrNul(s string) bool {
	return strings.ContainsAny(s, "\r\n\x00")
}

func sanitizeHeaderValue(s string) string {
	if !containsCRLFOrNul(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\r' || c == '\n' || c == 0 {
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}
