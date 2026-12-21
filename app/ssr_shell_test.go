//go:build !js || !wasm

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestSSRShellFallback(t *testing.T) {
	tests := []struct {
		name       string
		method     string
		path       string
		option     bool
		skip       []string
		wantStatus int
		wantShell  bool
	}{
		{name: "eligible GET", method: http.MethodGet, path: "/ok/7", option: true, wantStatus: 200, wantShell: true},
		{name: "eligible HEAD", method: http.MethodHead, path: "/ok/7", option: true, wantStatus: 200, wantShell: true},
		{name: "POST stays 503", method: http.MethodPost, path: "/ok/7", option: true, wantStatus: 503},
		{name: "route opted out", method: http.MethodGet, path: "/ok/7", option: true, skip: []string{"/ok/{id}"}, wantStatus: 503},
		{name: "option off", method: http.MethodGet, path: "/ok/7", wantStatus: 503},
		{name: "denied route keeps 403", method: http.MethodGet, path: "/deny", option: true, wantStatus: 403},
	}
	for _, mode := range []struct {
		name string
		mode SSRMode
	}{{"buffered", SSRBuffered}, {"stream", SSRStream}} {
		for _, tc := range tests {
			t.Run(mode.name+"/"+tc.name, func(t *testing.T) {
				var mu sync.Mutex
				loads := 0
				mux := router.New()
				mux.Handle("/ok/{id}", router.Loaded(
					func(context.Context, *router.Context) (string, error) {
						mu.Lock()
						loads++
						mu.Unlock()
						return "loader-secret-data", nil
					},
					func(_ context.Context, _ *router.Context, d rx.Read[string]) h.Node {
						return h.Div(h.T("page"))
					}))
				mux.Handle("/deny", func(context.Context, *router.Context) h.Node { return h.Div() },
					router.WithGuard(func(context.Context, *router.Context) router.GuardResult { return router.Deny(nil) }))

				var events []SSRAdmissionEvent
				opts := []Option{WithSSRAdmission(&countingAdmission{reject: true}),
					WithSSRObserver(func(e SSRAdmissionEvent) { events = append(events, e) })}
				if tc.option {
					opts = append(opts, WithSSRShellFallback(tc.skip...))
				}
				hnd := New(mux, opts...).Handler(WithSSRMode(mode.mode), WithCSPNonce(func(*http.Request) string { return "testnonce" }))
				rec := httptest.NewRecorder()
				hnd.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))

				if rec.Code != tc.wantStatus {
					t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
				}
				if loads != 0 {
					t.Errorf("loader ran %d times, want 0", loads)
				}
				body := rec.Body.String()
				if strings.Contains(body, "loader-secret-data") {
					t.Errorf("body carries loader data: %q", body)
				}
				if !tc.wantShell {
					if tc.wantStatus == 503 && rec.Header().Get("Retry-After") == "" {
						t.Error("503 missing Retry-After")
					}
					return
				}
				if got := rec.Header().Get("Cache-Control"); got != "no-store" {
					t.Errorf("Cache-Control = %q, want no-store", got)
				}
				if tc.method == http.MethodHead {
					return
				}
				for _, want := range []string{`nonce="testnonce"`, "__fw_boot", `id="app"`} {
					if !strings.Contains(body, want) {
						t.Errorf("shell missing %q: %q", want, body)
					}
				}
				if strings.Contains(body, "data-fw-root") {
					t.Error("shell must be a client render start, but carries data-fw-root")
				}
				if !strings.Contains(body, `"pattern":"","path":"","status":200}`) || strings.Contains(body, `"loaders"`) {
					t.Errorf("boot JSON must be a route-less client start with no loader data: %q", body)
				}
				if strings.Contains(body, ">page<") {
					t.Error("shell must not contain the rendered route")
				}
				if len(events) != 1 || events[0].Outcome != SSRShell {
					t.Errorf("observer events = %+v, want one SSRShell", events)
				}
			})
		}
	}
}

type blockingAdmission struct{}

func (blockingAdmission) Acquire(ctx context.Context, _ string) (func(), error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// TestSSRShellFallbackDeadline covers a route deadline that expires while the
// request waits for admission.
func TestSSRShellFallbackDeadline(t *testing.T) {
	for _, mode := range []SSRMode{SSRBuffered, SSRStream} {
		t.Run(string(rune('0'+int(mode))), func(t *testing.T) {
			loads := 0
			mux := router.New()
			mux.Handle("/p", router.Loaded(
				func(context.Context, *router.Context) (string, error) { loads++; return "x", nil },
				func(context.Context, *router.Context, rx.Read[string]) h.Node { return h.Div() }))
			var got []SSRAdmissionEvent
			a := New(mux, WithSSRAdmission(blockingAdmission{}), WithSSRDeadline(1), WithSSRShellFallback(),
				WithSSRObserver(func(e SSRAdmissionEvent) { got = append(got, e) }))
			rec := httptest.NewRecorder()
			a.Handler(WithSSRMode(mode)).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/p", nil))
			if rec.Code != 200 || loads != 0 || rec.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("status=%d loads=%d cache=%q, want 200/0/no-store", rec.Code, loads, rec.Header().Get("Cache-Control"))
			}
			if len(got) != 1 || got[0].Outcome != SSRShell {
				t.Errorf("events = %+v, want one SSRShell", got)
			}
		})
	}
}
