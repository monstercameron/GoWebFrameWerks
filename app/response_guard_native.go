//go:build !js || !wasm

package app

import (
	"net/http"
	"strings"
)

// applyAssetIsolationHeaders marks /_fw/assets/* responses for cross-origin
// isolated pages. A dedicated worker script must itself carry a
// Cross-Origin-Embedder-Policy header or Chromium blocks it with
// coep-frame-resource-needs-coep-header; CORP lets every asset type load
// under require-corp. Nothing is added when isolation is off.
func applyAssetIsolationHeaders(h http.Header, coi bool, coep COEPMode) {
	if !coi {
		return
	}
	if coep == COEPRequireCorp {
		h.Set("Cross-Origin-Embedder-Policy", "require-corp")
	} else {
		h.Set("Cross-Origin-Embedder-Policy", "credentialless")
	}
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
}

// cacheControlWriter collapses multiple Cache-Control header lines into one
// when the response header is committed. Handler seeds no-cache and SSR loaders
// may append stricter directives (private, no-store) via rpc.ResponseHeader;
// the most restrictive directive set must win so shared caches never store
// authenticated responses. It also records whether the header was written.
type cacheControlWriter struct {
	http.ResponseWriter
	wroteHeader bool
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (c *cacheControlWriter) Unwrap() http.ResponseWriter { return c.ResponseWriter }

// WriteHeader normalizes Cache-Control, then commits the status.
func (c *cacheControlWriter) WriteHeader(code int) {
	if isInformational(code) {
		c.ResponseWriter.WriteHeader(code)
		return
	}
	if !c.wroteHeader {
		c.wroteHeader = true
		h := c.ResponseWriter.Header()
		if vals := h.Values("Cache-Control"); len(vals) > 1 {
			h.Set("Cache-Control", mergeCacheControl(vals))
		}
	}
	c.ResponseWriter.WriteHeader(code)
}

// Write commits an implicit 200 through WriteHeader first.
func (c *cacheControlWriter) Write(p []byte) (int, error) {
	if !c.wroteHeader {
		c.WriteHeader(http.StatusOK)
	}
	return c.ResponseWriter.Write(p)
}

// Flush implements http.Flusher, committing headers first.
func (c *cacheControlWriter) Flush() {
	if !c.wroteHeader {
		c.WriteHeader(http.StatusOK)
	}
	if f, ok := c.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// mergeCacheControl unions the directives of several Cache-Control values,
// dropping those that the restrictive directives override.
func mergeCacheControl(vals []string) string {
	seen := make(map[string]bool, 8)
	order := make([]string, 0, 8)
	for _, v := range vals {
		for _, d := range strings.Split(v, ",") {
			d = strings.TrimSpace(d)
			if d == "" {
				continue
			}
			key := strings.ToLower(d)
			if seen[key] {
				continue
			}
			seen[key] = true
			order = append(order, d)
		}
	}
	noStore := seen["no-store"]
	private := seen["private"]
	out := make([]string, 0, len(order))
	for _, d := range order {
		name := strings.ToLower(d)
		if i := strings.IndexByte(name, '='); i >= 0 {
			name = name[:i]
		}
		switch {
		case name == "public" && (private || noStore):
			continue
		case (name == "max-age" || name == "s-maxage" || name == "immutable" || name == "stale-while-revalidate") && noStore:
			continue
		}
		out = append(out, d)
	}
	return strings.Join(out, ", ")
}
