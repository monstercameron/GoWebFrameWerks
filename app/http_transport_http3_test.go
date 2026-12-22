//go:build !js || !wasm

package app_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

// fakeH3 is an HTTP3Listener with optional Shutdown and Up, driven by tests.
type fakeH3 struct {
	up        bool
	failFirst int
	calls     int
	shut      bool
	err       error
}

func (f *fakeH3) ListenAndServeHTTP3(_ context.Context, _ string, _ http.Handler) error {
	f.calls++
	if f.calls <= f.failFirst {
		return errors.New("bind: address in use")
	}
	f.up = true
	return nil
}

func (f *fakeH3) Up() bool { return f.up }

func (f *fakeH3) Shutdown(context.Context) error {
	f.shut = true
	return f.err
}

// plainH3 implements only HTTP3Listener.
type plainH3 struct{}

func (plainH3) ListenAndServeHTTP3(context.Context, string, http.Handler) error { return nil }

func TestPriorityHintOnlyForDocumentsAndStreams(t *testing.T) {
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node { return h.Div(h.T("ok")) })
	handler := app.New(mux).Handler(app.WithSSRMode(app.SSRBuffered), app.WithHTTP3AltSvc(8443, time.Hour))

	tests := []struct {
		name   string
		path   string
		header map[string]string
		want   string
	}{
		{name: "document_by_accept", path: "/", header: map[string]string{"Accept": "text/html"}, want: "u=0, i"},
		{name: "document_by_fetch_dest", path: "/", header: map[string]string{"Sec-Fetch-Dest": "document"}, want: "u=0, i"},
		{name: "event_stream", path: "/events", header: map[string]string{"Accept": "text/event-stream"}, want: "u=0, i"},
		{name: "wasm", path: "/_fw/assets/app.wasm", header: map[string]string{"Accept": "*/*"}, want: "u=1"},
		{name: "font_unset", path: "/fonts/inter.woff2", header: map[string]string{"Accept": "*/*"}, want: ""},
		{name: "image_unset", path: "/img/logo.png", header: map[string]string{"Accept": "image/avif,image/*"}, want: ""},
		{name: "no_accept_unset", path: "/", want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			for k, v := range tc.header {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if got := rec.Header().Get("Priority"); got != tc.want {
				t.Errorf("got Priority %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAltSvcStandaloneCoversPublicFiles(t *testing.T) {
	public := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	outer := app.AltSvc(8443, time.Hour)(public)
	rec := httptest.NewRecorder()
	outer.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/robots.txt", nil))
	if got := rec.Header().Get("Alt-Svc"); got != `h3=":8443"; ma=3600` {
		t.Errorf("got Alt-Svc %q, want %q", got, `h3=":8443"; ma=3600`)
	}
	if got := rec.Header().Get("Priority"); got != "" {
		t.Errorf("got Priority %q, want none: AltSvc only sets Alt-Svc", got)
	}
}

func TestWithHTTP3AltSvcFollowsLiveness(t *testing.T) {
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node { return h.Div(h.T("ok")) })
	l := &fakeH3{}
	handler := app.New(mux).Handler(
		app.WithSSRMode(app.SSRBuffered),
		app.WithHTTP3AltSvc(8443, time.Hour),
		app.WithHTTP3Liveness(l),
	)

	get := func() string {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		return rec.Header().Get("Alt-Svc")
	}
	if got := get(); got != "clear" {
		t.Errorf("listener down: got Alt-Svc %q, want clear", got)
	}
	l.up = true
	if got := get(); got != `h3=":8443"; ma=3600` {
		t.Errorf("listener up: got Alt-Svc %q, want h3 advertisement", got)
	}
}

func TestWithHTTP3AltSvcWithoutLivenessAlwaysAdvertises(t *testing.T) {
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node { return h.Div(h.T("ok")) })
	handler := app.New(mux).Handler(
		app.WithSSRMode(app.SSRBuffered),
		app.WithHTTP3AltSvc(8443, time.Hour),
		app.WithHTTP3Liveness(plainH3{}),
	)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if got := rec.Header().Get("Alt-Svc"); got != `h3=":8443"; ma=3600` {
		t.Errorf("got Alt-Svc %q, want advertisement for a listener without Up", got)
	}
}

func TestListenAndServeHTTP3AltSvcFollowsListenerLiveness(t *testing.T) {
	l := &fakeH3{}
	capture := &captureH3{l: l}
	err := app.ListenAndServeHTTP3(context.Background(), ":8443", http.NotFoundHandler(), app.HTTP3Options{
		AltSvcPort:   8443,
		AltSvcMaxAge: time.Hour,
		Listener:     capture,
	})
	if err != nil {
		t.Fatalf("ListenAndServeHTTP3 failed: %v", err)
	}
	get := func() string {
		rec := httptest.NewRecorder()
		capture.handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		return rec.Header().Get("Alt-Svc")
	}
	if got := get(); got != "clear" {
		t.Errorf("listener down: got Alt-Svc %q, want clear", got)
	}
	l.up = true
	if got := get(); got != `h3=":8443"; ma=3600` {
		t.Errorf("listener up: got Alt-Svc %q, want h3 advertisement", got)
	}
}

// captureH3 forwards to l and records the handler it was given.
type captureH3 struct {
	l       *fakeH3
	handler http.Handler
}

func (c *captureH3) ListenAndServeHTTP3(ctx context.Context, addr string, handler http.Handler) error {
	c.handler = handler
	return nil
}

func (c *captureH3) Up() bool { return c.l.Up() }

func TestShutdownHTTP3(t *testing.T) {
	l := &fakeH3{err: errors.New("drain failed")}
	if err := app.ShutdownHTTP3(context.Background(), l); err == nil || !l.shut {
		t.Fatalf("ShutdownHTTP3 got err %v, shut %v; want the listener's error and Shutdown called", err, l.shut)
	}
	if err := app.ShutdownHTTP3(nil, plainH3{}); err != nil {
		t.Errorf("ShutdownHTTP3 on a listener without Shutdown got %v, want nil", err)
	}
}

func TestListenAndServeHTTP3RetryRecovers(t *testing.T) {
	l := &fakeH3{failFirst: 2}
	var attempts []int
	err := app.ListenAndServeHTTP3(context.Background(), ":8443", http.NotFoundHandler(), app.HTTP3Options{
		Listener: l,
		Retry: &app.HTTP3RetryPolicy{
			Initial: time.Nanosecond,
			Max:     time.Nanosecond,
			OnError: func(attempt int, _ error) { attempts = append(attempts, attempt) },
		},
	})
	if err != nil {
		t.Fatalf("ListenAndServeHTTP3 got %v, want nil after recovery", err)
	}
	if l.calls != 3 {
		t.Errorf("got %d attempts, want 3", l.calls)
	}
	if len(attempts) != 2 || attempts[0] != 1 || attempts[1] != 2 {
		t.Errorf("got OnError attempts %v, want [1 2]", attempts)
	}
}

func TestListenAndServeHTTP3RetryMaxAttempts(t *testing.T) {
	l := &fakeH3{failFirst: 10}
	err := app.ListenAndServeHTTP3(context.Background(), ":8443", http.NotFoundHandler(), app.HTTP3Options{
		Listener: l,
		Retry:    &app.HTTP3RetryPolicy{Initial: time.Nanosecond, MaxAttempts: 3},
	})
	if err == nil {
		t.Fatal("got nil, want the last bind error after MaxAttempts")
	}
	if l.calls != 3 {
		t.Errorf("got %d attempts, want 3", l.calls)
	}
}

func TestListenAndServeHTTP3RetryStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	l := &fakeH3{failFirst: 100}
	err := app.ListenAndServeHTTP3(ctx, ":8443", http.NotFoundHandler(), app.HTTP3Options{
		Listener: l,
		Retry: &app.HTTP3RetryPolicy{
			Initial: time.Hour,
			OnError: func(int, error) { cancel() },
		},
	})
	if err != nil {
		t.Fatalf("got %v, want nil when the context is cancelled during backoff", err)
	}
	if l.calls != 1 {
		t.Errorf("got %d attempts, want 1", l.calls)
	}
}

// Max caps every delay, including an Initial larger than it. Without the cap
// the first retry would wait an hour.
func TestListenAndServeHTTP3RetryMaxCapsInitial(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	l := &fakeH3{failFirst: 1}
	err := app.ListenAndServeHTTP3(ctx, ":8443", http.NotFoundHandler(), app.HTTP3Options{
		Listener: l,
		Retry:    &app.HTTP3RetryPolicy{Initial: time.Hour, Max: time.Nanosecond},
	})
	if err != nil || l.calls != 2 {
		t.Fatalf("got err %v after %d attempts, want a retry that succeeds", err, l.calls)
	}
}
