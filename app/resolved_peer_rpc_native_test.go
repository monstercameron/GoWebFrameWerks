//go:build !js || !wasm

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestResolvePeerWithRPCCSRF wires the real ResolvePeer middleware in front of
// an RPC handler built with rpc.WithResolvedPeer.
func TestResolvePeerWithRPCCSRF(t *testing.T) {
	tests := []struct {
		name    string
		opt     bool
		remote  string
		headers map[string]string
		origin  string
		want    int
		wantCli string
	}{
		{name: "trusted proxy, option on, external origin", opt: true, remote: "10.0.0.2:1", headers: map[string]string{"X-Forwarded-Host": "app.example.com", "X-Forwarded-For": "198.51.100.7"}, origin: "https://app.example.com", want: 200, wantCli: "198.51.100.7"},
		{name: "trusted proxy, option off", remote: "10.0.0.2:1", headers: map[string]string{"X-Forwarded-Host": "app.example.com"}, origin: "https://app.example.com", want: 403},
		{name: "untrusted client forging host, option on", opt: true, remote: "192.0.2.8:1", headers: map[string]string{"X-Forwarded-Host": "evil.test", "X-Forwarded-For": "10.0.0.9"}, origin: "https://evil.test", want: 403},
		{name: "untrusted client forging host, option on, r.Host origin", opt: true, remote: "192.0.2.8:1", headers: map[string]string{"X-Forwarded-Host": "evil.test"}, origin: "http://internal.local", want: 200, wantCli: "192.0.2.8"},
		{name: "trusted proxy, option on, foreign origin", opt: true, remote: "10.0.0.2:1", headers: map[string]string{"X-Forwarded-Host": "app.example.com"}, origin: "https://evil.test", want: 403},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			reg := rpc.NewRegistry()
			var gotCli string
			rpc.WithMiddleware(reg, func(next rpc.HandlerFunc) rpc.HandlerFunc {
				return func(ctx context.Context, c *rpc.Call, in any) (any, error) {
					gotCli = c.ClientAddr
					return next(ctx, c, in)
				}
			})
			p := rpc.Action[string, string](reg, "peer.echo")
			rpc.Handle(reg, p, func(_ context.Context, in string) (string, error) { return in, nil })
			var opts []rpc.HTTPHandlerOption
			if tc.opt {
				opts = append(opts, rpc.WithResolvedPeer())
			}
			h := ResolvePeer("10.0.0.0/8")(reg.HTTPHandler(opts...))
			req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/peer.echo", strings.NewReader(`"hi"`))
			req.Host = "internal.local"
			req.RemoteAddr = tc.remote
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", tc.origin)
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, tc.want, rec.Body.String())
			}
			if tc.want == 200 && gotCli != tc.wantCli {
				t.Fatalf("ClientAddr = %q, want %q", gotCli, tc.wantCli)
			}
		})
	}
}

// TestResolvedPeerSSRDispatch renders a page through Handler whose loader calls
// an RPC query in-process and records the Call.ClientAddr it saw.
func TestResolvedPeerSSRDispatch(t *testing.T) {
	tests := []struct {
		name    string
		opt     bool
		remote  string
		headers map[string]string
		want    string
	}{
		{name: "off, trusted proxy", remote: "10.0.0.2:1", headers: map[string]string{"X-Forwarded-For": "198.51.100.7"}},
		{name: "on, trusted proxy", opt: true, remote: "10.0.0.2:1", headers: map[string]string{"X-Forwarded-For": "198.51.100.7"}, want: "198.51.100.7"},
		{name: "on, untrusted client forging XFF gets its socket address", opt: true, remote: "192.0.2.8:1", headers: map[string]string{"X-Forwarded-For": "10.0.0.9, 198.51.100.7"}, want: "192.0.2.8"},
		{name: "off, untrusted client forging XFF", remote: "192.0.2.8:1", headers: map[string]string{"X-Forwarded-For": "198.51.100.7"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			reg := rpc.NewRegistry()
			var got string
			rpc.WithMiddleware(reg, func(next rpc.HandlerFunc) rpc.HandlerFunc {
				return func(ctx context.Context, c *rpc.Call, in any) (any, error) {
					got = c.ClientAddr
					return next(ctx, c, in)
				}
			})
			q := rpc.Query[string, string](reg, "greet")
			rpc.Handle(reg, q, func(_ context.Context, s string) (string, error) { return s, nil })
			mux := router.New()
			mux.Handle("/", router.Loaded(
				func(ctx context.Context, _ *router.Context) (string, error) { return q.Call(ctx, "x") },
				func(_ context.Context, _ *router.Context, data rx.Read[string]) h.Node {
					return h.Div(h.T(data.Peek()))
				},
			))
			a := New(mux, WithRPC(reg), WithBuildHash("b1"))
			var opts []HandlerOption
			if tc.opt {
				opts = append(opts, WithResolvedPeer())
			}
			handler := ResolvePeer("10.0.0.0/8")(a.Handler(opts...))
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = tc.remote
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d (%s)", rec.Code, rec.Body.String())
			}
			if got != tc.want {
				t.Fatalf("ClientAddr = %q, want %q", got, tc.want)
			}
		})
	}
}
