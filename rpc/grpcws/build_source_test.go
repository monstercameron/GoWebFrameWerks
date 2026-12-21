//go:build !js || !wasm

package grpcws

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
)

// configuredApp returns an app whose Handler has been built with the given
// rolling-deploy options, as an application does at startup.
func configuredApp(t *testing.T, opts ...app.HandlerOption) *app.App {
	t.Helper()
	a := app.New(nil)
	_ = a.Handler(opts...)
	return a
}

type fixedSource struct {
	current   string
	tolerated []string
}

func (f fixedSource) BuildVersions() (string, []string) { return f.current, f.tolerated }

func TestWithBuildVersionSourceDecisionsAndPrecedence(t *testing.T) {
	b2 := configuredApp(t, app.WithBuildVersion("b2"), app.WithToleratedBuildVersions("b1"))
	none := configuredApp(t)
	tests := []struct {
		name       string
		options    []ServerOption
		client     string
		wantRetire bool
	}{
		{"current", []ServerOption{WithBuildVersionSource(b2)}, "b2", false},
		{"tolerated", []ServerOption{WithBuildVersionSource(b2)}, "b1", false},
		{"retired", []ServerOption{WithBuildVersionSource(b2)}, "b0", true},
		{"legacy client", []ServerOption{WithBuildVersionSource(b2)}, "", false},
		{"no version configured", []ServerOption{WithBuildVersionSource(none)}, "b0", false},
		{"nil source", []ServerOption{WithBuildVersionSource(nil)}, "b0", false},
		{"explicit policy wins when last", []ServerOption{WithBuildVersionSource(b2), WithBuildPolicy(NewBuildPolicy("b3"))}, "b2", true},
		{"explicit policy wins when first", []ServerOption{WithBuildPolicy(NewBuildPolicy("b3")), WithBuildVersionSource(b2)}, "b2", true},
		{"first build option applies", []ServerOption{WithBuildVersionSource(fixedSource{current: "b5"}), WithBuildVersionSource(b2)}, "b2", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := serverConfig{}
			for _, opt := range tc.options {
				opt(&cfg)
			}
			if cfg.buildPolicy == nil {
				if tc.wantRetire {
					t.Fatal("no policy installed, want retirement")
				}
				return
			}
			_, retired := cfg.buildPolicy(context.Background(), tc.client)
			if retired != tc.wantRetire {
				t.Fatalf("got retired = %v, want %v", retired, tc.wantRetire)
			}
		})
	}
}

// TestWithBuildVersionSourceReadsLateConfiguration proves the source is read
// per OPEN: versions set by Handler after the server was built still apply.
func TestWithBuildVersionSourceReadsLateConfiguration(t *testing.T) {
	a := app.New(nil)
	cfg := serverConfig{}
	WithBuildVersionSource(a)(&cfg)
	if _, retired := cfg.buildPolicy(context.Background(), "b0"); retired {
		t.Fatal("retired before any build version was configured")
	}
	_ = a.Handler(app.WithBuildVersion("b2"))
	if _, retired := cfg.buildPolicy(context.Background(), "b0"); !retired {
		t.Fatal("not retired after Handler configured build b2")
	}
}

func TestBuildVersionSourceOverOpenSocket(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	tests := []struct {
		name    string
		client  string
		retired bool
	}{
		{"current", "b2", false},
		{"tolerated", "b1", false},
		{"retired", "b0", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a := configuredApp(t, app.WithBuildVersion("b2"), app.WithToleratedBuildVersions("b1"))
			var ran atomic.Int32
			srv := NewServer(WithBuildVersionSource(a))
			RegisterUnary(srv, "/t.S/Write", StringCodec{}, StringCodec{}, func(_ context.Context, req string) (string, error) {
				ran.Add(1)
				return "ok:" + req, nil
			})
			_, wsURL := startTestServer(t, srv)
			ctx, _ := hubContext(t)
			c, err := Dial(ctx, wsURL, WithBuildVersion(tc.client))
			if err != nil {
				t.Fatalf("Dial err = %v", err)
			}
			defer func() { _ = c.Close() }()

			got, err := Unary(ctx, c, "/t.S/Write", "x", StringCodec{}, StringCodec{})
			if !tc.retired {
				if err != nil || got != "ok:x" {
					t.Fatalf("got (%q, %v), want (ok:x, nil)", got, err)
				}
				return
			}
			var rr *ReloadRequiredError
			if !errors.As(err, &rr) || rr.ServerBuild != "b2" {
				t.Fatalf("err = %v, want reload required for b2", err)
			}
			if ran.Load() != 0 {
				t.Fatalf("handler ran %d times for a retired call, want 0", ran.Load())
			}
		})
	}
}

func TestBuildVersionSourceNoVersionRetiresNothing(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	srv := NewServer(WithBuildVersionSource(configuredApp(t)))
	RegisterUnary(srv, "/t.S/Write", StringCodec{}, StringCodec{}, func(_ context.Context, req string) (string, error) {
		return "ok:" + req, nil
	})
	_, wsURL := startTestServer(t, srv)
	ctx, _ := hubContext(t)
	c, err := Dial(ctx, wsURL, WithBuildVersion("b0"))
	if err != nil {
		t.Fatalf("Dial err = %v", err)
	}
	defer func() { _ = c.Close() }()
	if got, err := Unary(ctx, c, "/t.S/Write", "x", StringCodec{}, StringCodec{}); err != nil || got != "ok:x" {
		t.Fatalf("got (%q, %v), want (ok:x, nil)", got, err)
	}
}

func TestBuildVersionSourceThroughProxies(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	for _, kind := range []string{"upstream", "routed"} {
		t.Run(kind, func(t *testing.T) {
			a := configuredApp(t, app.WithBuildVersion("b2"), app.WithToleratedBuildVersions("b1"))
			var upstream atomic.Int32
			target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { upstream.Add(1) }))
			t.Cleanup(target.Close)
			var proxy http.Handler
			if kind == "upstream" {
				proxy = NewUpstreamProxy(target.URL, target.Client(), WithBuildVersionSource(a))
			} else {
				proxy = NewRoutedUpstreamProxy("", target.Client(),
					WithProxyRoutes(map[string]string{"/t.S/Write": target.URL}, true),
					WithProxyServerOptions(WithBuildVersionSource(a)))
			}
			mux := http.NewServeMux()
			mux.Handle("/_fw/grpc-ws", proxy)
			ts := httptest.NewServer(mux)
			t.Cleanup(ts.Close)
			wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/_fw/grpc-ws"

			ctx, _ := hubContext(t)
			c, err := Dial(ctx, wsURL, WithBuildVersion("b0"))
			if err != nil {
				t.Fatalf("Dial err = %v", err)
			}
			defer func() { _ = c.Close() }()
			_, err = Unary(ctx, c, "/t.S/Write", "x", StringCodec{}, StringCodec{})
			var rr *ReloadRequiredError
			if !errors.As(err, &rr) || rr.ServerBuild != "b2" {
				t.Fatalf("err = %v, want reload required for b2", err)
			}
			if upstream.Load() != 0 {
				t.Fatalf("upstream saw %d requests, want 0", upstream.Load())
			}
		})
	}
}
