//go:build !js || !wasm

package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
)

// ReplayBootEvents is a no-op on non-Wasm builds and returns zero stats.
// On js/wasm it drains and replays pre-boot user input events captured before
// hydration completed.
func ReplayBootEvents() BootReplayStats {
	return BootReplayStats{}
}

// OnMountReplayBootEvents is a no-op on non-Wasm builds. On js/wasm it matches
// the app.WithOnMount callback signature to drain and replay pre-boot user
// input events right after initial mount/hydration.
func OnMountReplayBootEvents(_ context.Context) {}

func bootReplayETag(payload []byte) string {
	sum := sha256.Sum256(payload)
	return `"` + hex.EncodeToString(sum[:16]) + `"`
}

func bootReplayETagMatches(ifNoneMatch, etag string) bool {
	if ifNoneMatch == "" {
		return false
	}
	for _, part := range strings.Split(ifNoneMatch, ",") {
		cand := strings.TrimSpace(part)
		if cand == "*" {
			return true
		}
		cand = strings.TrimPrefix(cand, "W/")
		if cand == etag {
			return true
		}
	}
	return false
}

// BootReplayHandler returns an HTTP handler that serves BootReplayScript as an
// external JavaScript asset (e.g. /_fw/boot_replay.js) compatible with Strict
// CSP policies, using a deterministic ETag and conditional revalidation.
func BootReplayHandler() http.Handler {
	payload := []byte(BootReplayScript)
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
