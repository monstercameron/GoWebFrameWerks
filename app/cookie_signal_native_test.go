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
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
)

func TestSSRCookieSignalReadsRequestCookie(t *testing.T) {
	mux := router.New()
	mux.Handle("/theme", func(ctx context.Context, _ *router.Context) h.Node {
		theme := storage.CookieSignal(ctx, "theme", "light", storage.CookieOptions{}).Peek()
		return h.Span(h.T("theme=" + theme))
	})
	a := New(mux, WithBuildHash("cookie-signal"))

	req := httptest.NewRequest(http.MethodGet, "/theme", nil)
	req.AddCookie(&http.Cookie{Name: "theme", Value: "dark"})
	res, err := a.RenderToString(context.Background(), req)
	if err != nil {
		t.Fatalf("RenderToString error: %v", err)
	}
	if !strings.Contains(res.HTML, "theme=dark") {
		t.Fatalf("CookieSignal during SSR did not read the request cookie: %s", res.HTML)
	}

	res, err = a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/theme", nil))
	if err != nil {
		t.Fatalf("RenderToString error: %v", err)
	}
	if !strings.Contains(res.HTML, "theme=light") {
		t.Fatalf("request without the cookie saw another request's value: %s", res.HTML)
	}
}
