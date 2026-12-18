//go:build !js || !wasm

package app

import (
	"context"
	"net/http"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// BoostHandler returns an HTTP handler that serves BoostScript as an external
// JavaScript asset (e.g. /_fw/boost.js) compatible with Strict CSP policies,
// using a deterministic ETag and conditional revalidation.
func BoostHandler() http.Handler {
	payload := []byte(BoostScript)
	etag := bootReplayETag(payload)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=0, must-revalidate")
		w.Header().Set("ETag", etag)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if bootReplayETagMatches(r.Header.Get("If-None-Match"), etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = w.Write(payload)
		}
	})
}

// IsBoostRequest reports whether r is a boosted navigation or partial swap
// request sent with X-FW-Boost: 1.
func IsBoostRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	return strings.TrimSpace(r.Header.Get(HeaderBoost)) == "1"
}

// BoostTarget returns the requested frame target ID from X-FW-Target, or ""
// when absent.
func BoostTarget(r *http.Request) string {
	if r == nil {
		return ""
	}
	return strings.TrimSpace(r.Header.Get(HeaderBoostTarget))
}

func appendVaryTokens(hdr http.Header, tokens ...string) {
	existing := hdr.Values("Vary")
	seen := make(map[string]struct{}, len(existing)+len(tokens))
	merged := make([]string, 0, len(existing)+len(tokens))
	for _, line := range existing {
		for _, tok := range strings.Split(line, ",") {
			trimmed := strings.TrimSpace(tok)
			if trimmed == "" {
				continue
			}
			norm := strings.ToLower(trimmed)
			if _, ok := seen[norm]; ok {
				continue
			}
			seen[norm] = struct{}{}
			merged = append(merged, trimmed)
		}
	}
	for _, tok := range tokens {
		trimmed := strings.TrimSpace(tok)
		if trimmed == "" {
			continue
		}
		norm := strings.ToLower(trimmed)
		if _, ok := seen[norm]; ok {
			continue
		}
		seen[norm] = struct{}{}
		merged = append(merged, trimmed)
	}
	if len(merged) > 0 {
		hdr.Set("Vary", strings.Join(merged, ", "))
	}
}

// WriteBoostFrame writes a partial HTML frame fragment wrapped in
// <div data-fw-frame="..."> for boosted navigation swaps, setting
// Vary: X-FW-Boost, X-FW-Target and Content-Type: text/html; charset=utf-8.
func WriteBoostFrame(w http.ResponseWriter, frameID, title string, node h.Node) error {
	if w == nil {
		return errcode.New(errcode.AppInvalidConfig, "app: nil ResponseWriter", nil)
	}
	appendVaryTokens(w.Header(), HeaderBoost, HeaderBoostTarget)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")

	items := make([]h.Item, 0, 3)
	items = append(items, h.Attr(BoostFrameAttr, frameID))
	if title != "" {
		items = append(items, h.Attr("data-fw-title", title))
	}
	if node != nil {
		items = append(items, node)
	}
	frag := RenderNodeSSR(context.Background(), h.Div(items...), nil, nil, nil)
	_, err := w.Write([]byte(frag))
	return err
}
