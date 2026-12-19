//go:build !js || !wasm

package rpc

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRPCPanicDoesNotLeakStatusError(t *testing.T) {
	t.Run("http handler", func(t *testing.T) {
		reg := NewRegistry()
		proc := Query[string, string](reg, "bugfix.statuspanic")
		Handle(reg, proc, func(context.Context, string) (string, error) {
			panic(Error(http.StatusBadRequest, "SECRET_CODE", "PANIC_SECRET_INTERNAL"))
		})

		h := reg.HTTPHandler()
		req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/bugfix.statuspanic", strings.NewReader(`""`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("got status %d (%s), want %d", rec.Code, rec.Body.String(), http.StatusInternalServerError)
		}
		if strings.Contains(rec.Body.String(), "PANIC_SECRET_INTERNAL") || strings.Contains(rec.Body.String(), "SECRET_CODE") {
			t.Fatalf("panicked StatusError leaked in response body: %s", rec.Body.String())
		}
	})

	t.Run("http handler deadline exceeded panic", func(t *testing.T) {
		reg := NewRegistry()
		proc := Query[string, string](reg, "bugfix.deadlinepanic")
		Handle(reg, proc, func(context.Context, string) (string, error) {
			panic(context.DeadlineExceeded)
		})

		h := reg.HTTPHandler()
		req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/bugfix.deadlinepanic", strings.NewReader(`""`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("got status %d (%s), want %d", rec.Code, rec.Body.String(), http.StatusInternalServerError)
		}
	})

	t.Run("stream handler", func(t *testing.T) {
		reg := NewRegistry()
		proc := Stream[string, string](reg, "bugfix.streamstatuspanic")
		HandleStream(reg, proc, func(context.Context, string, *StreamWriter[string]) error {
			panic(Error(http.StatusBadRequest, "SECRET_CODE", "PANIC_SECRET_STREAM"))
		})

		h := reg.HTTPHandler()
		req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/bugfix.streamstatuspanic", strings.NewReader(`""`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		body := rec.Body.String()
		if strings.Contains(body, "PANIC_SECRET_STREAM") || strings.Contains(body, "SECRET_CODE") {
			t.Fatalf("panicked StatusError leaked in SSE stream: %s", body)
		}
		if !strings.Contains(body, `"code":"internal_error"`) {
			t.Fatalf("got SSE body %q, want internal_error event", body)
		}
	})
}
