//go:build !js || !wasm

package app

import (
	"net/http"
	"strings"
)

// WithTrustedTypes opts in to W3C Trusted Types enforcement on the
// Content-Security-Policy header emitted by App.Handler by appending:
//
//	require-trusted-types-for 'script'; trusted-types fw
//
// It is opt-in so existing strict-CSP deployments and browsers that do not
// require Trusted Types are unaffected unless enabled explicitly.
func WithTrustedTypes() HandlerOption {
	return handlerOptFn(func(c *handlerConfig) {
		c.middlewares = append(c.middlewares, trustedTypesMiddleware)
	})
}

func trustedTypesMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tw := &trustedTypesResponseWriter{ResponseWriter: w}
		next.ServeHTTP(tw, r)
	})
}

type trustedTypesResponseWriter struct {
	http.ResponseWriter
	wroteHeader bool
}

func (w *trustedTypesResponseWriter) WriteHeader(code int) {
	if isInformational(code) {
		w.ResponseWriter.WriteHeader(code)
		return
	}
	if !w.wroteHeader {
		appendTrustedTypesCSP(w.Header())
		w.wroteHeader = true
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *trustedTypesResponseWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		appendTrustedTypesCSP(w.Header())
		w.wroteHeader = true
	}
	return w.ResponseWriter.Write(p)
}

func (w *trustedTypesResponseWriter) Flush() {
	if !w.wroteHeader {
		appendTrustedTypesCSP(w.Header())
		w.wroteHeader = true
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *trustedTypesResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func hasCSPDirective(csp, directive string) bool {
	for _, part := range strings.Split(csp, ";") {
		fields := strings.Fields(part)
		if len(fields) > 0 && strings.EqualFold(fields[0], directive) {
			return true
		}
	}
	return false
}

func appendTrustedTypesCSP(h http.Header) {
	// Preserve all Content-Security-Policy header lines (browsers enforce their
	// intersection) instead of overwriting multiple policies via Header.Get/Set.
	vals := h.Values("Content-Security-Policy")
	if len(vals) == 0 {
		return
	}
	targetIdx := -1
	hasRequire := false
	hasPolicy := false
	for i, raw := range vals {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if targetIdx < 0 {
			targetIdx = i
		}
		if hasCSPDirective(trimmed, "require-trusted-types-for") {
			hasRequire = true
		}
		if hasCSPDirective(trimmed, "trusted-types") {
			hasPolicy = true
		}
	}
	if targetIdx < 0 || (hasRequire && hasPolicy) {
		return
	}
	updated := make([]string, len(vals))
	copy(updated, vals)
	csp := strings.TrimRight(strings.TrimSpace(updated[targetIdx]), "; \t")
	if !hasRequire {
		csp += "; require-trusted-types-for 'script'"
	}
	if !hasPolicy {
		csp += "; trusted-types " + TrustedTypesPolicyName
	}
	updated[targetIdx] = csp
	h["Content-Security-Policy"] = updated
}
