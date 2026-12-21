//go:build !js || !wasm

package grpcws

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/peerctx"
)

// TestResolvedPeerOriginCheck drives the origin gate of the upgrade: a request
// that passes it is then refused with 400 for lacking upgrade headers, one that
// fails it gets 403.
func TestResolvedPeerOriginCheck(t *testing.T) {
	ext := &peerctx.Peer{Host: "app.example.com", Scheme: "https"}
	tests := []struct {
		name     string
		resolved bool
		peer     *peerctx.Peer
		origin   string
		forged   bool
		allowed  []string
		want     int
	}{
		{name: "off, external origin blocked", peer: ext, origin: "https://app.example.com", want: 403},
		{name: "off, r.Host origin allowed", peer: ext, origin: "http://internal.local", want: 400},
		{name: "on, external origin allowed", resolved: true, peer: ext, origin: "https://app.example.com", want: 400},
		{name: "on, external host with wrong scheme blocked", resolved: true, peer: ext, origin: "http://app.example.com", want: 403},
		{name: "on, internal origin blocked", resolved: true, peer: ext, origin: "http://internal.local", want: 403},
		{name: "on, no peer, forged headers blocked", resolved: true, origin: "https://app.example.com", forged: true, want: 403},
		{name: "on, no peer, r.Host origin allowed", resolved: true, origin: "http://internal.local", want: 400},
		{name: "on, explicit allow list unchanged", resolved: true, peer: ext, origin: "https://other.test", allowed: []string{"https://other.test"}, want: 400},
		{name: "on, explicit allow list still rejects others", resolved: true, peer: ext, origin: "https://app.example.com", allowed: []string{"https://other.test"}, want: 403},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/ws", nil)
			req.Host = "internal.local"
			req.Header.Set("Origin", tc.origin)
			if tc.forged {
				req.Header.Set("X-Forwarded-Host", "app.example.com")
				req.Header.Set("X-Forwarded-Proto", "https")
			}
			if tc.peer != nil {
				req = req.WithContext(peerctx.With(req.Context(), *tc.peer))
			}
			rec := httptest.NewRecorder()
			if _, err := acceptWebSocketPeer(rec, req, tc.allowed, false, tc.resolved, 1024); err == nil {
				t.Fatal("upgrade succeeded without upgrade headers")
			}
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d", rec.Code, tc.want)
			}
		})
	}
}
