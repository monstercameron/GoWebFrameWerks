//go:build !js || !wasm

package rpc_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestQueryResourceKeyIsReplayed checks that a keyed query resource puts the
// server-rendered value in __fw_boot without a codec option, so that the client
// keeps the server's nodes instead of fetching again (#97).
func TestQueryResourceKeyIsReplayed(t *testing.T) {
	reg := rpc.NewRegistry()
	greet := rpc.Query[string, string](reg, "greet")
	rpc.Handle(reg, greet, func(_ context.Context, name string) (string, error) {
		return "hello " + name, nil
	})
	mux := router.New()
	mux.HandleIndex(func(ctx context.Context, _ *router.Context) h.Node {
		res := greet.Resource(ctx, func(*rx.Track) string { return "world" }, rx.WithKey[string]("greeting"))
		return h.Suspense(h.P(h.T("loading")), func(context.Context) h.Node {
			return h.Await(res, func(_ context.Context, v rx.Read[string]) h.Node { return h.P(h.T(v.Peek())) })
		})
	})
	response := httptest.NewRecorder()
	app.New(mux, app.WithRPC(reg)).Handler(app.WithSSRMode(app.SSRBuffered)).
		ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	body := response.Body.String()
	_, boot, ok := strings.Cut(body, `id="__fw_boot"`)
	if !ok || !strings.Contains(boot, `"resources":{"greeting":`) {
		t.Fatalf("boot data lacks the keyed resource: %s", body)
	}
}
