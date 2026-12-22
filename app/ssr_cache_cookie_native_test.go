//go:build !js || !wasm

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
)

// A custom KeyFunc that ignores cookies must not let a render that read one
// through web/storage reach another visitor.
func TestSSRRouteCacheSkipsStorageCookieReads(t *testing.T) {
	reads := map[string]func(ctx context.Context) string{
		"Cookie": func(ctx context.Context) string {
			v, err := storage.Cookie(ctx, "who")
			if err != nil {
				return ""
			}
			return v
		},
		"CookieSignal": func(ctx context.Context) string {
			return storage.CookieSignal(ctx, "who", "", storage.CookieOptions{}).Get(rx.Untracked())
		},
	}
	for name, read := range reads {
		t.Run(name, func(t *testing.T) {
			mux := router.New()
			mux.HandleIndex(func(ctx context.Context, _ *router.Context) h.Node {
				return h.P(h.T("who=" + read(ctx) + ";"))
			})
			cache := NewRouteCache(RouteCacheConfig{
				DefaultTTL: time.Minute,
				KeyFunc:    func(r *http.Request) string { return r.URL.Path },
			})
			handler := cache.Middleware(New(mux).Handler())
			for _, who := range []string{"alice", "bob"} {
				req := httptest.NewRequest(http.MethodGet, "/", nil)
				req.AddCookie(&http.Cookie{Name: "who", Value: who})
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				if !strings.Contains(rec.Body.String(), "who="+who+";") {
					t.Fatalf("visitor %s got another visitor's page (X-FW-Cache %q)", who, rec.Header().Get(headerFWCache))
				}
			}
		})
	}
}
