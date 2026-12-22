//go:build !js || !wasm

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

// TestBrowserFaviconRequestGetsNoContent covers the request every browser makes
// for /favicon.ico when the page links no icon. An app with no favicon file
// answers 204 with no body, so the request is not a 404 and the router does not
// log a missing route for it.
func TestBrowserFaviconRequestGetsNoContent(t *testing.T) {
	mux := router.New()
	mux.HandleIndex(func(context.Context, *router.Context) h.Node { return h.Main(h.T("home")) })
	hnd := New(mux).Handler()
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		rec := httptest.NewRecorder()
		hnd.ServeHTTP(rec, httptest.NewRequest(method, "/favicon.ico", nil))
		if rec.Code != http.StatusNoContent {
			t.Errorf("%s /favicon.ico got %d, want 204", method, rec.Code)
		}
		if rec.Body.Len() != 0 {
			t.Errorf("%s /favicon.ico has a %d byte body", method, rec.Body.Len())
		}
	}
}

// TestFaviconRouteStillRenders checks that an application route registered at
// /favicon.ico is not replaced by the empty answer.
func TestFaviconRouteStillRenders(t *testing.T) {
	mux := router.New()
	mux.Handle("/favicon.ico", func(context.Context, *router.Context) h.Node { return h.Main(h.T("own icon route")) })
	rec := httptest.NewRecorder()
	New(mux).Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/favicon.ico", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "own icon route") {
		t.Errorf("the application route got %d, want 200 with its page", rec.Code)
	}
}
