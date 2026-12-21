//go:build !js || !wasm

package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type countingAdmission struct {
	mu       sync.Mutex
	reject   bool
	patterns []string
	acquires int
	releases int
}

func (c *countingAdmission) Acquire(_ context.Context, pattern string) (func(), error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.patterns = append(c.patterns, pattern)
	if c.reject {
		return nil, errors.New("secret limiter detail")
	}
	c.acquires++
	return func() {
		c.mu.Lock()
		c.releases++
		c.mu.Unlock()
	}, nil
}

func TestSSRAdmission(t *testing.T) {
	tests := []struct {
		name         string
		path         string
		reject       bool
		wantStatus   int
		wantPatterns []string
		wantAcquires int
		wantGuards   int
	}{
		{name: "admitted", path: "/ok/7", wantStatus: 200, wantPatterns: []string{"/ok/{id}"}, wantAcquires: 1, wantGuards: 1},
		{name: "rejected", path: "/ok/7", reject: true, wantStatus: 503, wantPatterns: []string{"/ok/{id}"}, wantGuards: 1},
		// Local redirects are followed inside Resolve: only the final route is admitted.
		{name: "local redirect", path: "/redir", wantStatus: 200, wantPatterns: []string{"/ok/{id}"}, wantAcquires: 1, wantGuards: 2},
		{name: "external redirect", path: "/ext", wantStatus: 302, wantGuards: 1},
		{name: "denying guard", path: "/deny", wantStatus: 403, wantGuards: 1},
		{name: "not found", path: "/missing", wantStatus: 404},
		{name: "loader error", path: "/fail", wantStatus: 500, wantPatterns: []string{"/fail"}, wantAcquires: 1, wantGuards: 1},
		{name: "loader panic", path: "/boom", wantPatterns: []string{"/boom"}, wantAcquires: 1, wantGuards: 1},
	}
	for _, mode := range []struct {
		name string
		mode SSRMode
	}{{"buffered", SSRBuffered}, {"stream", SSRStream}} {
		for _, tc := range tests {
			t.Run(mode.name+"/"+tc.name, func(t *testing.T) {
				var mu sync.Mutex
				guards := 0
				count := func(res router.GuardResult) router.GuardFunc {
					return func(context.Context, *router.Context) router.GuardResult {
						mu.Lock()
						guards++
						mu.Unlock()
						return res
					}
				}
				mux := router.New()
				mux.Handle("/ok/{id}", func(context.Context, *router.Context) h.Node { return h.Div(h.T("hello")) },
					router.WithGuard(count(router.Allow())))
				mux.Handle("/redir", func(context.Context, *router.Context) h.Node { return h.Div(h.T("x")) },
					router.WithGuard(count(router.SafeLocalRedirect("/ok/1", "/", 302))))
				mux.Handle("/ext", func(context.Context, *router.Context) h.Node { return h.Div(h.T("x")) },
					router.WithGuard(count(router.ExternalRedirect("https://example.com/", 302))))
				mux.Handle("/deny", func(context.Context, *router.Context) h.Node { return h.Div(h.T("x")) },
					router.WithGuard(count(router.Deny(nil))))
				mux.Handle("/fail", router.Loaded(
					func(context.Context, *router.Context) (string, error) { return "", errors.New("loader failed") },
					func(context.Context, *router.Context, rx.Read[string]) h.Node { return h.Div() }),
					router.WithGuard(count(router.Allow())))
				mux.Handle("/boom", router.Loaded(
					func(context.Context, *router.Context) (string, error) { panic("loader panic") },
					func(context.Context, *router.Context, rx.Read[string]) h.Node { return h.Div() }),
					router.WithGuard(count(router.Allow())))

				adm := &countingAdmission{reject: tc.reject}
				outer := 0
				a := New(mux, WithSSRAdmission(adm))
				inner := a.Handler(WithSSRMode(mode.mode))
				hnd := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					outer++
					w.Header().Set("X-Outer", "1")
					inner.ServeHTTP(w, r)
				})
				rec := httptest.NewRecorder()
				func() {
					defer func() { _ = recover() }()
					hnd.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
				}()

				if outer != 1 {
					t.Errorf("outer middleware ran %d times, want 1", outer)
				}
				if tc.wantStatus != 0 && rec.Code != tc.wantStatus {
					t.Errorf("status = %d, want %d", rec.Code, tc.wantStatus)
				}
				if rec.Header().Get("X-Outer") != "1" && tc.wantStatus != 0 {
					t.Errorf("outer middleware header lost")
				}
				if got := strings.Join(adm.patterns, ","); got != strings.Join(tc.wantPatterns, ",") {
					t.Errorf("hook patterns = %q, want %q", got, tc.wantPatterns)
				}
				if adm.acquires != tc.wantAcquires || adm.releases != tc.wantAcquires {
					t.Errorf("acquires/releases = %d/%d, want %d/%d", adm.acquires, adm.releases, tc.wantAcquires, tc.wantAcquires)
				}
				if guards != tc.wantGuards {
					t.Errorf("guards ran %d times, want %d", guards, tc.wantGuards)
				}
				switch tc.name {
				case "rejected":
					if rec.Header().Get("Retry-After") == "" {
						t.Error("missing Retry-After")
					}
					if strings.Contains(rec.Body.String(), "secret") || strings.Contains(rec.Body.String(), "hello") {
						t.Errorf("body leaks: %q", rec.Body.String())
					}
				case "external redirect":
					if loc := rec.Header().Get("Location"); loc != "https://example.com/" {
						t.Errorf("Location = %q, want https://example.com/", loc)
					}
				case "admitted":
					if !strings.Contains(rec.Body.String(), "hello") {
						t.Error("admitted body missing page")
					}
				}
			})
		}
	}
}

type deadlineAdmission struct{ timeout time.Duration }

func (d deadlineAdmission) Acquire(context.Context, string) (func(), error) {
	return nil, errors.New("legacy admission method called")
}

func (d deadlineAdmission) AcquireContext(ctx context.Context, _ string) (context.Context, func(), error) {
	ctx, cancel := context.WithTimeout(ctx, d.timeout)
	return ctx, cancel, nil
}

func TestSSRContextAdmissionBoundsLoaderInBothModes(t *testing.T) {
	for _, mode := range []struct {
		name string
		mode SSRMode
	}{{name: "buffered", mode: SSRBuffered}, {name: "streamed", mode: SSRStream}} {
		t.Run(mode.name, func(t *testing.T) {
			var loaderCtx context.Context
			mux := router.New()
			mux.Handle("/page", router.Loaded(
				func(ctx context.Context, _ *router.Context) (string, error) {
					loaderCtx = ctx
					if _, ok := ctx.Deadline(); !ok {
						t.Error("loader context has no render deadline")
					}
					return "ready", nil
				},
				func(_ context.Context, _ *router.Context, _ rx.Read[string]) h.Node {
					return h.P(h.T("ready"))
				},
			))
			handler := New(mux, WithSSRAdmission(deadlineAdmission{timeout: time.Second})).Handler(WithSSRMode(mode.mode))
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/page", nil))
			if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "ready") {
				t.Fatalf("got response %d %q, want rendered loader value", response.Code, response.Body.String())
			}
			if loaderCtx == nil || !errors.Is(loaderCtx.Err(), context.Canceled) {
				t.Fatalf("loader context after render = %v, want canceled on release", loaderCtx)
			}
		})
	}
}
