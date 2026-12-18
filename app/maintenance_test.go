//go:build !js || !wasm

package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
)

func newMaintenanceTestApp(t *testing.T) (*App, *rpc.Registry) {
	t.Helper()
	reg := rpc.NewRegistry()
	pingQ := rpc.Query[string, string](reg, "ping")
	rpc.Handle(reg, pingQ, func(_ context.Context, s string) (string, error) {
		return "pong:" + s, nil
	})
	saveAct := rpc.Action[string, string](reg, "save")
	rpc.Handle(reg, saveAct, func(_ context.Context, s string) (string, error) {
		return "saved:" + s, nil
	})

	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node {
		return h.Main(h.H1(h.T("App Home")))
	})
	mux.Handle("/api/items", func(context.Context, *router.Context) h.Node {
		return h.P(h.T("items"))
	})
	mux.Handle("/healthz", func(context.Context, *router.Context) h.Node {
		return h.T("health-ok")
	})
	mux.Handle("/readyz", func(context.Context, *router.Context) h.Node {
		return h.T("ready-ok")
	})

	a := New(mux, WithRPC(reg), WithTelemetry(""))
	return a, reg
}

func TestMaintenanceModeReadOnly(t *testing.T) {
	var maint atomic.Bool
	a, _ := newMaintenanceTestApp(t)
	handler := a.Handler(
		WithSSRMode(SSRBuffered),
		WithHealthChecks("/livez", "/readyz"),
		WithMaintenanceMode(
			maint.Load,
			WithMaintenanceReadOnly(true),
			WithMaintenanceRetryAfter(90*time.Second),
		),
	)

	// Disabled: normal 200 without X-FW-Maintenance header.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept", "text/html")
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("disabled GET / status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get(headerFWMaintenance); got != "" {
		t.Fatalf("disabled GET / header %s = %q, want empty", headerFWMaintenance, got)
	}

	// Enable read-only maintenance mode dynamically.
	maint.Store(true)

	// GET and HEAD pages continue serving with X-FW-Maintenance: read-only.
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		r := httptest.NewRecorder()
		hReq := httptest.NewRequest(method, "/", nil)
		hReq.Header.Set("Accept", "text/html")
		handler.ServeHTTP(r, hReq)
		if r.Code != http.StatusOK {
			t.Fatalf("read-only %s / status = %d, want 200", method, r.Code)
		}
		if got := r.Header().Get(headerFWMaintenance); got != "read-only" {
			t.Fatalf("read-only %s / %s = %q, want read-only", method, headerFWMaintenance, got)
		}
	}

	// GET API query continues serving with header.
	apiGet := httptest.NewRecorder()
	handler.ServeHTTP(apiGet, httptest.NewRequest(http.MethodGet, "/api/items", nil))
	if apiGet.Code != http.StatusOK {
		t.Fatalf("read-only GET /api/items status = %d, want 200", apiGet.Code)
	}
	if got := apiGet.Header().Get(headerFWMaintenance); got != "read-only" {
		t.Fatalf("read-only GET /api/items %s = %q, want read-only", headerFWMaintenance, got)
	}

	// Mutating methods return 503 + Retry-After + exact JSON error payload.
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/_fw/rpc/save", `"data"`},
		{http.MethodPut, "/api/items", `{}`},
		{http.MethodPatch, "/api/items", `{}`},
		{http.MethodDelete, "/api/items", ``},
	} {
		r := httptest.NewRecorder()
		mutReq := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		mutReq.Header.Set("Content-Type", "application/json")
		handler.ServeHTTP(r, mutReq)
		if r.Code != http.StatusServiceUnavailable {
			t.Fatalf("read-only %s %s status = %d, want 503", tc.method, tc.path, r.Code)
		}
		if got := r.Header().Get("Retry-After"); got != "90" {
			t.Fatalf("read-only %s %s Retry-After = %q, want 90", tc.method, tc.path, got)
		}
		if got := r.Header().Get(headerFWMaintenance); got != "read-only" {
			t.Fatalf("read-only %s %s %s = %q, want read-only", tc.method, tc.path, headerFWMaintenance, got)
		}
		wantBody := `{"error":"service in read-only maintenance mode","code":"FW-APP-MAINTENANCE"}`
		if got := strings.TrimSpace(r.Body.String()); got != wantBody {
			t.Fatalf("read-only %s %s body = %q, want %q", tc.method, tc.path, got, wantBody)
		}
	}

	// Toggle back off: mutations work again.
	maint.Store(false)
	rpcRec := httptest.NewRecorder()
	rpcReq := httptest.NewRequest(http.MethodPost, "/_fw/rpc/save", strings.NewReader(`"ok"`))
	rpcReq.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(rpcRec, rpcReq)
	if rpcRec.Code != http.StatusOK {
		t.Fatalf("post-recovery RPC status = %d, want 200 (body: %s)", rpcRec.Code, rpcRec.Body.String())
	}
}

func TestMaintenanceModeFullAndBypassPaths(t *testing.T) {
	var maint atomic.Bool
	maint.Store(true)

	assets := fstest.MapFS{
		"app.js": &fstest.MapFile{Data: []byte("console.log('ok')")},
	}

	a, _ := newMaintenanceTestApp(t)
	handler := a.Handler(
		WithSSRMode(SSRBuffered),
		WithAssets(assets),
		WithHealthChecks("/healthz", "/readyz"),
		WithMaintenanceMode(
			maint.Load,
			WithMaintenanceMessage(`Upgrading database <script>alert(1)</script>`),
			// Default Retry-After should be 300s (5m).
		),
	)

	// HTML Accept receives strict-CSP 503 HTML page with escaped message.
	htmlRec := httptest.NewRecorder()
	htmlReq := httptest.NewRequest(http.MethodGet, "/", nil)
	htmlReq.Header.Set("Accept", "text/html,application/xhtml+xml")
	handler.ServeHTTP(htmlRec, htmlReq)
	if htmlRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("full HTML status = %d, want 503", htmlRec.Code)
	}
	if got := htmlRec.Header().Get("Retry-After"); got != "300" {
		t.Fatalf("default Retry-After = %q, want 300", got)
	}
	csp := htmlRec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'self'") || strings.Contains(csp, "'unsafe-inline'") || strings.Contains(csp, "'unsafe-eval'") {
		t.Fatalf("maintenance HTML CSP not strict: %q", csp)
	}
	htmlBody := htmlRec.Body.String()
	if strings.Contains(htmlBody, "<script>alert(1)</script>") {
		t.Fatalf("maintenance HTML did not escape script tag: %s", htmlBody)
	}
	if !strings.Contains(htmlBody, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Fatalf("maintenance HTML missing escaped message: %s", htmlBody)
	}

	// API/RPC requests receive 503 JSON.
	for _, tc := range []struct {
		method string
		path   string
		accept string
	}{
		{http.MethodPost, "/_fw/rpc/save", "application/json"},
		{http.MethodGet, "/api/items", "text/html"},
		{http.MethodGet, "/", "application/json"},
	} {
		r := httptest.NewRecorder()
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.Header.Set("Accept", tc.accept)
		handler.ServeHTTP(r, req)
		if r.Code != http.StatusServiceUnavailable {
			t.Fatalf("full %s %s status = %d, want 503", tc.method, tc.path, r.Code)
		}
		if got := r.Header().Get("Retry-After"); got != "300" {
			t.Fatalf("full %s %s Retry-After = %q, want 300", tc.method, tc.path, got)
		}
		if ct := r.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Fatalf("full %s %s Content-Type = %q, want JSON", tc.method, tc.path, ct)
		}
		var payload map[string]string
		if err := json.Unmarshal(r.Body.Bytes(), &payload); err != nil {
			t.Fatalf("invalid JSON body %q: %v", r.Body.String(), err)
		}
		if payload["code"] != "FW-APP-MAINTENANCE" {
			t.Fatalf("code = %q, want FW-APP-MAINTENANCE", payload["code"])
		}
	}

	// Healthchecks, metrics, and static assets continue serving 200.
	for _, p := range []string{"/healthz", "/readyz", "/_fw/metrics", "/_fw/assets/app.js"} {
		r := httptest.NewRecorder()
		handler.ServeHTTP(r, httptest.NewRequest(http.MethodGet, p, nil))
		if r.Code != http.StatusOK {
			t.Fatalf("bypass path %s status = %d, want 200", p, r.Code)
		}
	}
}
