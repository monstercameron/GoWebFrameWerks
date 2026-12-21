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

func TestWithImagePreviewsCSP(t *testing.T) {
	tests := []struct {
		name string
		opts []HandlerOption
		want bool
	}{
		{name: "default policy has no img-src", want: false},
		{name: "opt-in adds img-src blob", opts: []HandlerOption{WithImagePreviews()}, want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mux := router.New()
			mux.Handle("/", func(context.Context, *router.Context) h.Node { return h.H1(h.T("Home")) })
			rec := httptest.NewRecorder()
			New(mux).Handler(tc.opts...).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
			csp := rec.Header().Get("Content-Security-Policy")
			if got := strings.Contains(csp, "img-src 'self' blob:"); got != tc.want {
				t.Errorf("CSP %q: img-src 'self' blob: = %v, want %v", csp, got, tc.want)
			}
			if !strings.Contains(csp, "default-src 'self'") {
				t.Errorf("CSP %q lost default-src 'self'", csp)
			}
		})
	}
}
