//go:build !js || !wasm

package grpcws

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/buildskew"
)

type infoRecorder struct {
	mu    sync.Mutex
	infos []buildskew.Info
}

func (r *infoRecorder) add(i buildskew.Info) {
	r.mu.Lock()
	r.infos = append(r.infos, i)
	r.mu.Unlock()
}

func (r *infoRecorder) all() []buildskew.Info {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]buildskew.Info(nil), r.infos...)
}

func hubContext(t *testing.T) (context.Context, *infoRecorder) {
	t.Helper()
	hub := buildskew.NewHub()
	rec := &infoRecorder{}
	t.Cleanup(hub.Subscribe(rec.add))
	ctx, cancel := context.WithTimeout(buildskew.WithHub(context.Background(), hub), 5*time.Second)
	t.Cleanup(cancel)
	return ctx, rec
}

func TestBuildPolicyDecisions(t *testing.T) {
	p := NewBuildPolicy("b2", "b1", " ")
	tests := []struct {
		name, client string
		retired      bool
	}{
		{"current", "b2", false},
		{"tolerated", "b1", false},
		{"retired", "b0", true},
		{"legacy missing build", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cur, retired := p(context.Background(), tc.client)
			if retired != tc.retired || cur != "b2" {
				t.Fatalf("got (%q, %v), want (%q, %v)", cur, retired, "b2", tc.retired)
			}
		})
	}
	if _, retired := NewBuildPolicy("")(context.Background(), "anything"); retired {
		t.Fatal("empty current build must not retire clients")
	}
}

func TestWithServerBuildVersionAndExplicitPolicyPrecedence(t *testing.T) {
	tests := []struct {
		name       string
		options    []ServerOption
		client     string
		wantRetire bool
	}{
		{"current", []ServerOption{WithServerBuildVersion("b2", "b1")}, "b2", false},
		{"tolerated", []ServerOption{WithServerBuildVersion("b2", "b1")}, "b1", false},
		{"retired", []ServerOption{WithServerBuildVersion("b2", "b1")}, "b0", true},
		{"explicit policy wins", []ServerOption{WithBuildPolicy(NewBuildPolicy("b3")), WithServerBuildVersion("b2")}, "b2", true},
		{"explicit policy wins when last", []ServerOption{WithServerBuildVersion("b2"), WithBuildPolicy(NewBuildPolicy("b3"))}, "b2", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := serverConfig{}
			for _, opt := range tc.options {
				opt(&cfg)
			}
			_, retired := cfg.buildPolicy(context.Background(), tc.client)
			if retired != tc.wantRetire {
				t.Fatalf("retired = %v, want %v", retired, tc.wantRetire)
			}
		})
	}
}

func TestRetiredBuildEndsCallOverOpenSocket(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	tests := []struct {
		name    string
		client  string
		retired bool
	}{
		{"current", "b2", false},
		{"tolerated", "b1", false},
		{"retired", "b0", true},
		{"legacy missing build", "", false},
	}
	options := []struct {
		name string
		opt  ServerOption
	}{
		{"policy", WithBuildPolicy(NewBuildPolicy("b2", "b1"))},
		{"server build version", WithServerBuildVersion("b2", "b1")},
	}
	for _, o := range options {
		for _, tc := range tests {
			t.Run(o.name+"/"+tc.name, func(t *testing.T) {
				var ran atomic.Int32
				srv := NewServer(o.opt)
				RegisterUnary(srv, "/t.S/Write", StringCodec{}, StringCodec{}, func(_ context.Context, req string) (string, error) {
					ran.Add(1)
					return "ok:" + req, nil
				})
				_, wsURL := startTestServer(t, srv)
				ctx, rec := hubContext(t)

				var opts []ClientOption
				if tc.client != "" {
					opts = append(opts, WithBuildVersion(tc.client))
				}
				c, err := Dial(ctx, wsURL, opts...)
				if err != nil {
					t.Fatalf("Dial err = %v", err)
				}
				defer func() { _ = c.Close() }()

				got, err := Unary(ctx, c, "/t.S/Write", "x", StringCodec{}, StringCodec{})
				if !tc.retired {
					if err != nil || got != "ok:x" {
						t.Fatalf("got (%q, %v), want (ok:x, nil)", got, err)
					}
					if n := len(rec.all()); n != 0 {
						t.Fatalf("got %d update notices, want 0", n)
					}
					return
				}
				var rr *ReloadRequiredError
				if !errors.As(err, &rr) {
					t.Fatalf("err = %v, want *ReloadRequiredError", err)
				}
				if rr.ServerBuild != "b2" || rr.ClientBuild != "b0" {
					t.Fatalf("got builds (%q, %q), want (b2, b0)", rr.ClientBuild, rr.ServerBuild)
				}
				st, _ := FromError(err)
				if st.Code != FailedPrecondition || firstValue(st.Trailers, MetadataFWReloadRequired) == "" || firstValue(st.Trailers, MetadataFWBuild) != "b2" {
					t.Fatalf("status = %+v, want FailedPrecondition with reload trailers", st)
				}
				if ran.Load() != 0 {
					t.Fatalf("handler ran %d times for a retired call, want 0", ran.Load())
				}
				infos := rec.all()
				if len(infos) != 1 || !infos[0].Required || infos[0].ServerBuild != "b2" {
					t.Fatalf("notices = %+v, want one Required notice for b2", infos)
				}
			})
		}
	}
}

func TestOrdinaryFailedPreconditionDoesNotReload(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	srv := NewServer(WithBuildPolicy(NewBuildPolicy("b2")))
	RegisterUnary(srv, "/t.S/Fail", StringCodec{}, StringCodec{}, func(context.Context, string) (string, error) {
		return "", NewStatusWithTrailers(FailedPrecondition, "not ready", Pairs(MetadataFWBuild, "b9"))
	})
	_, wsURL := startTestServer(t, srv)
	ctx, rec := hubContext(t)
	c, err := Dial(ctx, wsURL, WithBuildVersion("b2"))
	if err != nil {
		t.Fatalf("Dial err = %v", err)
	}
	defer func() { _ = c.Close() }()

	_, err = Unary(ctx, c, "/t.S/Fail", "x", StringCodec{}, StringCodec{})
	var rr *ReloadRequiredError
	if errors.As(err, &rr) {
		t.Fatalf("err = %v, want an ordinary status", err)
	}
	if st, _ := FromError(err); st.Code != FailedPrecondition {
		t.Fatalf("got code %v, want FailedPrecondition", st.Code)
	}
	if n := len(rec.all()); n != 0 {
		t.Fatalf("got %d update notices, want 0", n)
	}
	if c.retiredErr() != nil {
		t.Fatal("client must stay usable after an ordinary FailedPrecondition")
	}
}

func TestReloadPromptOncePerTargetBuild(t *testing.T) {
	ctx, rec := hubContext(t)
	c := &Client{cfg: clientConfig{buildVersion: "b0"}}
	cs := &clientStream{client: c, ctx: ctx}
	for _, target := range []string{"b2", "b2", "b3", "b2", "b3"} {
		c.noteReloadRequired(cs, &ReloadRequiredError{ClientBuild: "b0", ServerBuild: target})
	}
	var got []string
	for _, i := range rec.all() {
		got = append(got, i.ServerBuild)
	}
	if strings.Join(got, ",") != "b2,b3" {
		t.Fatalf("got notices for %v, want [b2 b3]", got)
	}
}

func TestExpiredSubscriptionStopsAndDoesNotReconnect(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	var ran atomic.Int32
	srv := NewServer(WithBuildPolicy(NewBuildPolicy("b2")))
	RegisterServerStream(srv, "/t.S/Watch", StringCodec{}, StringCodec{}, func(context.Context, string, *ServerStreamWriter[string]) error {
		ran.Add(1)
		return nil
	})
	var attempts atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/_fw/grpc-ws", func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		srv.ServeHTTP(w, r)
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/_fw/grpc-ws"
	ctx, _ := hubContext(t)
	c, err := Dial(ctx, wsURL, WithBuildVersion("b0"), WithReconnect(time.Millisecond, time.Millisecond, 5))
	if err != nil {
		t.Fatalf("Dial err = %v", err)
	}
	defer func() { _ = c.Close() }()

	s, err := OpenServerStream(ctx, c, "/t.S/Watch", "x", StringCodec{}, StringCodec{})
	if err == nil {
		_, err = s.Recv()
	}
	var rr *ReloadRequiredError
	if !errors.As(err, &rr) {
		t.Fatalf("err = %v, want *ReloadRequiredError", err)
	}

	// A retry on the same client fails locally and never reaches the server.
	if _, err := OpenServerStream(ctx, c, "/t.S/Watch", "x", StringCodec{}, StringCodec{}); !errors.As(err, &rr) {
		t.Fatalf("second open err = %v, want *ReloadRequiredError", err)
	}

	// Dropping the socket must not trigger a reconnect.
	if err := srv.Drain(ctx); err != nil {
		t.Fatalf("Drain err = %v", err)
	}
	select {
	case <-c.closeCh:
	case <-time.After(5 * time.Second):
		t.Fatal("client kept reconnecting after reload-required")
	}
	if ran.Load() != 0 {
		t.Fatalf("handler ran %d times, want 0", ran.Load())
	}
	if n := attempts.Load(); n != 1 {
		t.Fatalf("got %d connection attempts, want 1", n)
	}
}

func TestRetiredBuildThroughUpstreamProxy(t *testing.T) {
	defer assertNoGoroutineLeaks(t)

	var upstream atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { upstream.Add(1) }))
	t.Cleanup(target.Close)
	proxy := NewUpstreamProxy(target.URL, target.Client(), WithBuildPolicy(NewBuildPolicy("b2", "b1")))
	mux := http.NewServeMux()
	mux.Handle("/_fw/grpc-ws", proxy)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/_fw/grpc-ws"

	ctx, rec := hubContext(t)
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
	if n := len(rec.all()); n != 1 {
		t.Fatalf("got %d notices, want 1", n)
	}
}
