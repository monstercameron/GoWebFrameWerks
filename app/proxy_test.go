//go:build !js || !wasm

package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestProxyRedirectSanitizesCRLFAndSkipsNext(t *testing.T) {
	var nextCalls atomic.Int64
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		nextCalls.Add(1)
		w.WriteHeader(http.StatusOK)
	})

	h := NewProxyMiddleware(func(_ *http.Request) ProxyDecision {
		return ProxyRedirect("/login\r\nX-Injected: evil", 0).WithHeader("X-Proxy", "edge")
	}, next)

	req := httptest.NewRequest(http.MethodGet, "/dashboard", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if nextCalls.Load() != 0 {
		t.Fatalf("expected next not to be called on redirect")
	}
	if rec.Code != http.StatusTemporaryRedirect {
		t.Fatalf("expected default 307 status, got %d", rec.Code)
	}
	loc := rec.Header().Get("Location")
	if strings.ContainsAny(loc, "\r\n") {
		t.Fatalf("CRLF was not sanitized from Location: %q", loc)
	}
	if rec.Header().Get("X-Proxy") != "edge" {
		t.Fatalf("expected X-Proxy header, got %q", rec.Header().Get("X-Proxy"))
	}
}

func TestProxyDenyRunsBeforeCacheAndNext(t *testing.T) {
	var nextCalls atomic.Int64
	cache := NewRouteCache(RouteCacheConfig{MaxEntries: 8})
	cached := cache.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		nextCalls.Add(1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<h1>secret cached</h1>"))
	}))

	// Warm the cache first so we prove deny still blocks cached hits.
	warmReq := httptest.NewRequest(http.MethodGet, "/admin", nil)
	warmRec := httptest.NewRecorder()
	cached.ServeHTTP(warmRec, warmReq)
	if nextCalls.Load() != 1 {
		t.Fatalf("expected cache warm to hit next once, got %d", nextCalls.Load())
	}

	wrapped := WithProxy(func(r *http.Request) ProxyDecision {
		if r.Header.Get("X-Auth") != "valid" {
			return ProxyDeny(0, "unauthorized").WithHeader("X-Reason", "missing-auth")
		}
		return ProxyNext()
	})(cached)

	denyReq := httptest.NewRequest(http.MethodGet, "/admin", nil)
	denyRec := httptest.NewRecorder()
	wrapped.ServeHTTP(denyRec, denyReq)

	if denyRec.Code != http.StatusForbidden {
		t.Fatalf("expected default 403 status, got %d", denyRec.Code)
	}
	if denyRec.Header().Get("X-Reason") != "missing-auth" {
		t.Fatalf("expected X-Reason header, got %q", denyRec.Header().Get("X-Reason"))
	}
	if denyRec.Header().Get("X-FW-Cache") != "" {
		t.Fatalf("cache must not run on ProxyDeny, got X-FW-Cache=%q", denyRec.Header().Get("X-FW-Cache"))
	}
	if nextCalls.Load() != 1 {
		t.Fatalf("expected nextCalls to stay 1 on deny, got %d", nextCalls.Load())
	}
}

func TestProxyRewriteClonesRequestAndPreservesQuery(t *testing.T) {
	var seenPath, seenQuery, seenBucket string
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPath = r.URL.Path
		seenQuery = r.URL.RawQuery
		seenBucket = r.Header.Get("X-AB-Bucket")
		w.WriteHeader(http.StatusOK)
	})

	h := WithProxy(func(_ *http.Request) ProxyDecision {
		return ProxyRewrite("/v2/pricing").
			WithRequestHeader("X-AB-Bucket", "treatment").
			WithHeader("X-Variant", "b")
	})(next)

	req := httptest.NewRequest(http.MethodGet, "/pricing?plan=pro", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if seenPath != "/v2/pricing" || seenQuery != "plan=pro" {
		t.Fatalf("unexpected rewritten URL: path=%q query=%q", seenPath, seenQuery)
	}
	if seenBucket != "treatment" {
		t.Fatalf("expected injected request header X-AB-Bucket=treatment, got %q", seenBucket)
	}
	if rec.Header().Get("X-Variant") != "b" {
		t.Fatalf("expected response header X-Variant=b, got %q", rec.Header().Get("X-Variant"))
	}
	// Original request must not have been mutated.
	if req.URL.Path != "/pricing" || req.Header.Get("X-AB-Bucket") != "" {
		t.Fatalf("original request was mutated: path=%q bucket=%q", req.URL.Path, req.Header.Get("X-AB-Bucket"))
	}
}

func TestProxyNextPassthroughWithHeaderInjection(t *testing.T) {
	var seenUser string
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenUser = r.Header.Get("X-Verified-User")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	p := ProxyNext()
	h := NewProxyMiddleware(func(_ *http.Request) ProxyDecision {
		return (&p).WithRequestHeader("X-Verified-User", "u-42")
	}, next)

	req := httptest.NewRequest(http.MethodGet, "/hello", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK || rec.Body.String() != "ok" {
		t.Fatalf("unexpected response: %d %q", rec.Code, rec.Body.String())
	}
	if seenUser != "u-42" {
		t.Fatalf("expected X-Verified-User=u-42, got %q", seenUser)
	}
	if req.Header.Get("X-Verified-User") != "" {
		t.Fatalf("original request header was mutated")
	}
}
