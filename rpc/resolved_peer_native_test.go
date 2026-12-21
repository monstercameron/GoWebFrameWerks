//go:build !js || !wasm

package rpc

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/peerctx"
)

func withPeer(h http.Handler, p *peerctx.Peer) http.Handler {
	if p == nil {
		return h
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r.WithContext(peerctx.With(r.Context(), *p)))
	})
}

func TestResolvedPeerCSRFAndClientAddr(t *testing.T) {
	ext := &peerctx.Peer{Host: "app.example.com", Scheme: "https", Client: netip.MustParseAddr("198.51.100.7")}
	tests := []struct {
		name    string
		opt     bool
		peer    *peerctx.Peer
		origin  string
		forged  bool
		want    int
		wantCli string
	}{
		{name: "option off, peer ignored, external origin blocked", peer: ext, origin: "https://app.example.com", want: 403},
		{name: "option off, internal origin allowed", peer: ext, origin: "http://internal.local", want: 200},
		{name: "on, resolved peer, external origin allowed", opt: true, peer: ext, origin: "https://app.example.com", want: 200, wantCli: "198.51.100.7"},
		{name: "on, resolved peer, internal origin now blocked", opt: true, peer: ext, origin: "http://internal.local", want: 403},
		{name: "on, resolved peer, foreign origin blocked", opt: true, peer: ext, origin: "https://evil.test", want: 403},
		{name: "on, no peer, forged host header does not help", opt: true, origin: "https://evil.test", forged: true, want: 403},
		{name: "on, no peer, forged host cannot admit external origin", opt: true, origin: "https://app.example.com", forged: true, want: 403},
		{name: "on, no peer, r.Host origin allowed as before", opt: true, origin: "http://internal.local", want: 200},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			reg := NewRegistry()
			var gotCli string
			WithMiddleware(reg, func(next HandlerFunc) HandlerFunc {
				return func(ctx context.Context, call *Call, in any) (any, error) {
					gotCli = call.ClientAddr
					return next(ctx, call, in)
				}
			})
			p := Action[string, string](reg, "peer.echo")
			Handle(reg, p, func(_ context.Context, in string) (string, error) { return in, nil })
			var opts []HTTPHandlerOption
			if tc.opt {
				opts = append(opts, WithResolvedPeer())
			}
			h := withPeer(reg.HTTPHandler(opts...), tc.peer)
			req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/peer.echo", strings.NewReader(`"hi"`))
			req.Host = "internal.local"
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", tc.origin)
			if tc.forged {
				req.Header.Set("X-Forwarded-Host", "app.example.com")
				req.Header.Set("Forwarded", "host=evil.test")
				req.Header.Set("X-Forwarded-For", "203.0.113.9")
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

func TestResolvedPeerFormCSRFAndRedirect(t *testing.T) {
	ext := &peerctx.Peer{Host: "app.example.com", Scheme: "https"}
	tests := []struct {
		name    string
		opt     bool
		peer    *peerctx.Peer
		origin  string
		referer string
		want    int
		wantLoc string
	}{
		{name: "off, external origin blocked", peer: ext, origin: "https://app.example.com", want: 403},
		{name: "on, external origin allowed, referer path on external host", opt: true, peer: ext, origin: "https://app.example.com", referer: "https://app.example.com/back?x=1", want: 303, wantLoc: "/back?x=1"},
		{name: "on, external origin allowed, referer on internal host ignored", opt: true, peer: ext, origin: "https://app.example.com", referer: "http://internal.local/back", want: 303, wantLoc: "/"},
		{name: "on, no peer, external origin blocked", opt: true, origin: "https://app.example.com", want: 403},
		{name: "on, no peer, r.Host referer as before", opt: true, origin: "http://internal.local", referer: "http://internal.local/back", want: 303, wantLoc: "/back"},
		{name: "off, referer uses r.Host", peer: ext, origin: "http://internal.local", referer: "https://app.example.com/back", want: 303, wantLoc: "/"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			reg := NewRegistry()
			proc := DefineForm[string, any]("peer_form", WithFormEndpoint("/forms/peer"))
			var opts []FormHandlerOption
			if tc.opt {
				opts = append(opts, WithFormResolvedPeer())
			}
			h := withPeer(HandleForm(reg, proc,
				func(v map[string][]string) (string, error) { return firstFormValue(v, "a"), nil },
				func(_ context.Context, s string) (any, error) { return s, nil },
				opts...), tc.peer)
			req := httptest.NewRequest(http.MethodPost, "/forms/peer", bytes.NewReader([]byte("a=1")))
			req.Host = "internal.local"
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("Origin", tc.origin)
			if tc.referer != "" {
				req.Header.Set("Referer", tc.referer)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, tc.want, rec.Body.String())
			}
			if tc.wantLoc != "" && rec.Header().Get("Location") != tc.wantLoc {
				t.Fatalf("Location = %q, want %q", rec.Header().Get("Location"), tc.wantLoc)
			}
		})
	}
}

func TestResolvedPeerRateLimitKey(t *testing.T) {
	tests := []struct {
		name string
		use  bool
		call Call
		want string
	}{
		{name: "off ignores ClientAddr", call: Call{RemoteAddr: "10.0.0.2:5", ClientAddr: "198.51.100.7"}, want: "10.0.0.2:5"},
		{name: "on uses ClientAddr", use: true, call: Call{RemoteAddr: "10.0.0.2:5", ClientAddr: "198.51.100.7"}, want: "198.51.100.7:0"},
		{name: "on IPv6 ClientAddr", use: true, call: Call{RemoteAddr: "10.0.0.2:5", ClientAddr: "2001:db8::1"}, want: "[2001:db8::1]:0"},
		{name: "on without ClientAddr keeps RemoteAddr", use: true, call: Call{RemoteAddr: "10.0.0.2:5"}, want: "10.0.0.2:5"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := rateLimitAddr(tc.use, &tc.call); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestResolvedPeerRateLimitMiddlewareKeys(t *testing.T) {
	for _, use := range []bool{false, true} {
		var keys []string
		rl := NewRateLimiter(RateLimitConfig{RatePerSec: 1, Burst: 1, UseResolvedClient: use,
			KeyFunc: func(r *http.Request) string { keys = append(keys, r.RemoteAddr); return r.RemoteAddr }})
		h := rl.Middleware()(func(context.Context, *Call, any) (any, error) { return nil, nil })
		_, _ = h(context.Background(), &Call{RemoteAddr: "10.0.0.2:5", ClientAddr: "198.51.100.7"}, nil)
		want := "10.0.0.2:5"
		if use {
			want = "198.51.100.7:0"
		}
		if len(keys) != 1 || keys[0] != want {
			t.Fatalf("use=%v keys = %v, want [%s]", use, keys, want)
		}
	}
}

func TestResolvedPeerSecurityLogClient(t *testing.T) {
	ext := &peerctx.Peer{Host: "app.example.com", Scheme: "https", Client: netip.MustParseAddr("198.51.100.7")}
	tests := []struct {
		name string
		opt  bool
		peer *peerctx.Peer
		want any
	}{
		{name: "off has no client", peer: ext, want: nil},
		{name: "on without peer has no client", opt: true, want: nil},
		{name: "on with peer logs client", opt: true, peer: ext, want: "198.51.100.7"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			reg := NewRegistry()
			p := Action[string, string](reg, "peer.log")
			Handle(reg, p, func(_ context.Context, in string) (string, error) { return in, nil })
			var buf bytes.Buffer
			opts := []HTTPHandlerOption{WithLogger(slog.New(slog.NewJSONHandler(&buf, nil)))}
			if tc.opt {
				opts = append(opts, WithResolvedPeer())
			}
			h := withPeer(reg.HTTPHandler(opts...), tc.peer)
			req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/peer.log", strings.NewReader(`"x"`))
			req.Header.Set("Origin", "https://evil.test")
			req.Header.Set("Sec-Fetch-Site", "cross-site")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			logs := parseJSONLogRecords(t, &buf)
			if rec.Code != 403 || len(logs) != 1 {
				t.Fatalf("status = %d logs = %d, want 403 and 1", rec.Code, len(logs))
			}
			if got := logs[0]["client"]; got != tc.want {
				t.Fatalf("client = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestResolvedPeerUploadClientAddr(t *testing.T) {
	ext := &peerctx.Peer{Host: "app.example.com", Scheme: "https", Client: netip.MustParseAddr("198.51.100.7")}
	tests := []struct {
		name   string
		opt    bool
		peer   *peerctx.Peer
		forged bool
		want   string
	}{
		{name: "off", peer: ext},
		{name: "on with peer", opt: true, peer: ext, want: "198.51.100.7"},
		{name: "on, untrusted peer with forged headers", opt: true, forged: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			reg := NewRegistry()
			var got string
			WithMiddleware(reg, func(next HandlerFunc) HandlerFunc {
				return func(ctx context.Context, call *Call, in any) (any, error) {
					got = call.ClientAddr
					return next(ctx, call, in)
				}
			})
			up := UploadProc[string](reg, "peer.upload", WithMaxBodyBytes(1024))
			HandleUpload(reg, up, func(_ context.Context, f UploadedFile) (string, error) { return f.Filename, nil })
			var opts []HTTPHandlerOption
			if tc.opt {
				opts = append(opts, WithResolvedPeer())
			}
			h := withPeer(reg.HTTPHandler(opts...), tc.peer)
			var body bytes.Buffer
			mw := multipart.NewWriter(&body)
			fw, _ := mw.CreateFormFile("file", "a.txt")
			_, _ = io.WriteString(fw, "hello")
			_ = mw.Close()
			req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/peer.upload", &body)
			req.Header.Set("Content-Type", mw.FormDataContentType())
			if tc.forged {
				req.Header.Set("X-Forwarded-For", "203.0.113.9")
				req.Header.Set("Forwarded", "for=203.0.113.9")
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != 200 {
				t.Fatalf("status = %d (%s)", rec.Code, rec.Body.String())
			}
			if got != tc.want {
				t.Fatalf("ClientAddr = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestResolvedPeerSSRDispatchClientAddr(t *testing.T) {
	ext := peerctx.Peer{Host: "app.example.com", Scheme: "https", Client: netip.MustParseAddr("198.51.100.7")}
	tests := []struct {
		name   string
		marked bool
		peer   bool
		forged bool
		want   string
	}{
		{name: "off", peer: true},
		{name: "on with peer", marked: true, peer: true, want: "198.51.100.7"},
		{name: "on, untrusted peer with forged headers", marked: true, forged: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			reg := NewRegistry()
			var got string
			WithMiddleware(reg, func(next HandlerFunc) HandlerFunc {
				return func(ctx context.Context, call *Call, in any) (any, error) {
					got = call.ClientAddr
					return next(ctx, call, in)
				}
			})
			q := Query[string, string](reg, "peer.ssr")
			Handle(reg, q, func(_ context.Context, in string) (string, error) { return in, nil })
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if tc.forged {
				req.Header.Set("X-Forwarded-For", "203.0.113.9")
			}
			ctx := req.Context()
			if tc.peer {
				ctx = peerctx.With(ctx, ext)
			}
			req = req.WithContext(ctx)
			if tc.marked {
				ctx = peerctx.WithSSRLookup(ctx)
			}
			if _, err := q.Call(WithSSRDispatch(ctx, reg, req), "x"); err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("ClientAddr = %q, want %q", got, tc.want)
			}
		})
	}
}
