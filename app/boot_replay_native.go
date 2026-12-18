//go:build !js || !wasm

package app

import (
	"context"
	"net/http"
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

// BootReplayHandler returns an immutable HTTP handler that serves
// BootReplayScript as an external JavaScript asset (e.g. /_fw/boot_replay.js)
// compatible with Strict CSP policies.
func BootReplayHandler() http.Handler {
	payload := []byte(BootReplayScript)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = w.Write(payload)
		}
	})
}
