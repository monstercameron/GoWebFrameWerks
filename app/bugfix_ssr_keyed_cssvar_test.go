//go:build !js || !wasm

package app_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestSSRKeyedRowCSSVarWithEscapedKey renders a bound CSS variable inside
// keyed rows whose keys need URL escaping. The row scope then carries '%', '+'
// or '~', which used to fail the scope ID check and panic the render.
func TestSSRKeyedRowCSSVarWithEscapedKey(t *testing.T) {
	keys := []string{"plain", "with space", "a/b&c", "tilde~x", "Ünï"}
	list := rx.NewKeyedList(keys, func(k string) string { return k })
	mux := router.New()
	mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
		return h.Ul(h.For(list, func(_ context.Context, item rx.Read[string], _ rx.Read[int]) h.Node {
			return h.Li(css.BindProp("--fw-row", func(*rx.Track) string { return "1px" }), h.Text(item.Get))
		}))
	})
	a := app.New(mux, app.WithBuildHash("ssr-keyed-cssvar"))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	out, err := a.RenderToString(context.Background(), req)
	if err != nil {
		t.Fatalf("RenderToString() error = %v, want nil", err)
	}
	for _, want := range []string{"with+space", "a%2Fb%26c", "tilde~x", "--fw-row:1px"} {
		if !strings.Contains(out.HTML+out.CSS, want) {
			t.Errorf("render output has no %q", want)
		}
	}
}
