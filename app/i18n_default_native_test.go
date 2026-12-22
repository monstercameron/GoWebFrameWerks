//go:build !js || !wasm

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

// TestSSRLinksFollowConfiguredDefaultLocale renders an es-default site with an
// es page and an en page. Path inside each route must match the page language
// with no WithDefaultLocale call in the app, on both the buffered and the
// streamed render.
func TestSSRLinksFollowConfiguredDefaultLocale(t *testing.T) {
	mux := router.New()
	link := func(ctx context.Context, _ *router.Context) h.Node {
		return h.A(h.Href(i18n.Path(ctx, "/encores")), h.T("encores"))
	}
	mux.Handle("/", link)
	mux.Handle("/en", link)
	mux.Handle("/en/encores", link)
	mux.Handle("/encores", link)
	cfg := i18n.Config{DefaultLocale: "es", Supported: []string{"es", "en"}, NoAcceptLanguage: true}
	a := New(mux, WithI18n(cfg))

	cases := []struct {
		name string
		path string
		want string
	}{
		{name: "es page at root gets unprefixed link", path: "/", want: `href="/encores"`},
		{name: "es page unprefixed route gets unprefixed link", path: "/encores", want: `href="/encores"`},
		{name: "en page gets prefixed link", path: "/en/encores", want: `href="/en/encores"`},
	}
	modes := []struct {
		name string
		mode SSRMode
	}{
		{name: "buffered", mode: SSRBuffered},
		{name: "streamed", mode: SSRStream},
	}
	for _, m := range modes {
		for _, tc := range cases {
			t.Run(m.name+" "+tc.name, func(t *testing.T) {
				rec := httptest.NewRecorder()
				a.Handler(WithSSRMode(m.mode)).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
				if rec.Code != http.StatusOK {
					t.Fatalf("status got %d, want 200", rec.Code)
				}
				if !strings.Contains(rec.Body.String(), tc.want) {
					t.Errorf("body missing %s; got %.300q", tc.want, rec.Body.String())
				}
			})
		}
	}
}
