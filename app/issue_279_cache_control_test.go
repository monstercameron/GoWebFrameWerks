//go:build !js || !wasm

package app_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

func TestIssue279PreservesOuterCacheControl(t *testing.T) {
	m := router.New()
	m.Handle("/{$}", func(context.Context, *router.Context) h.Node {
		return h.P(h.T("secret"))
	})
	a := app.New(m)
	handler := a.Handler(app.WithSSRMode(app.SSRBuffered))

	// Outer middleware sets Cache-Control: private, no-store.
	wrapped := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		handler.ServeHTTP(w, r)
	})
	rec := httptest.NewRecorder()
	wrapped.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if got := rec.Header().Get("Cache-Control"); got != "private, no-store" {
		t.Fatalf("outer Cache-Control overwritten: got %q, want %q", got, "private, no-store")
	}

	// Without outer Cache-Control, handler still defaults to no-cache.
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/", nil))
	if got := rec2.Header().Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("default Cache-Control = %q, want %q", got, "no-cache")
	}
}
