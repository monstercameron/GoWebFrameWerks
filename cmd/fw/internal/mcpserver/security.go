package mcpserver

import (
	"crypto/subtle"
	"encoding/json"
	"net"
	"net/http"
	"strings"
)

// isAllowedLoopbackHost enforces the strict Host allowlist:
// 127.0.0.1[:port], localhost[:port], [::1][:port].
func isAllowedLoopbackHost(host string) bool {
	if host == "" {
		return false
	}
	h := host
	if strings.Contains(h, ":") {
		parsedHost, _, err := net.SplitHostPort(h)
		if err != nil {
			// Might be bare "[::1]" without port.
			if strings.EqualFold(h, "[::1]") {
				return true
			}
			return false
		}
		h = parsedHost
	}
	switch strings.ToLower(h) {
	case "127.0.0.1", "localhost", "::1":
		return true
	default:
		return false
	}
}

func (s *Server) securityMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 1. Reject ANY request with a non-empty Origin header (403 Forbidden, zero CORS headers).
		if r.Header.Get("Origin") != "" {
			writeHTTPError(w, http.StatusForbidden, CodeUnauthorized, "browser Origin header is forbidden on /_fw/mcp")
			return
		}

		// 2. Enforce strict loopback Host allowlist (DNS rebinding protection).
		if !isAllowedLoopbackHost(r.Host) {
			writeHTTPError(w, http.StatusForbidden, CodeUnauthorized, "forbidden Host header on /_fw/mcp")
			return
		}

		// 3. Reject query-string tokens explicitly.
		q := r.URL.Query()
		if q.Get("token") != "" || q.Get("access_token") != "" || q.Get("mcpToken") != "" {
			writeHTTPError(w, http.StatusUnauthorized, CodeUnauthorized, "query-string tokens are forbidden; use Authorization: Bearer")
			return
		}

		// 4. Require Authorization: Bearer <mcpToken> with ConstantTimeCompare.
		if s.opts.MCPToken != "" {
			auth := r.Header.Get("Authorization")
			const prefix = "Bearer "
			if !strings.HasPrefix(auth, prefix) {
				writeHTTPError(w, http.StatusUnauthorized, CodeUnauthorized, "missing Bearer token")
				return
			}
			tok := strings.TrimPrefix(auth, prefix)
			if len(tok) != len(s.opts.MCPToken) || subtle.ConstantTimeCompare([]byte(tok), []byte(s.opts.MCPToken)) != 1 {
				writeHTTPError(w, http.StatusUnauthorized, CodeUnauthorized, "invalid Bearer token")
				return
			}
		}

		next.ServeHTTP(w, r)
	})
}

func writeHTTPError(w http.ResponseWriter, status, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(rpcResponse{
		JSONRPC: "2.0",
		ID:      json.RawMessage("null"),
		Error: &rpcError{
			Code:    code,
			Message: msg,
		},
	})
}
