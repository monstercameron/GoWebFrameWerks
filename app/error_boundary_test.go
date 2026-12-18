//go:build !js || !wasm

package app_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestErrorBoundaryDiscardsPartialSubtreeAndDisposesOwnerOnPanic(t *testing.T) {
	var (
		childDisposed bool
		seenErr       error
	)

	mux := router.New()
	mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
		return h.Div(
			h.T("outer-before"),
			h.ErrorBoundary(
				func(err error, _ func()) h.Node {
					seenErr = err
					return h.P(h.Attr("class", "eb-fallback"), h.T("clean-fallback"))
				},
				func(ctx context.Context) h.Node {
					rx.OnCleanup(ctx, func() {
						childDisposed = true
					})
					return h.Div(
						h.Attr("class", "partial-wrapper"),
						h.P(h.T("partial-child-before-panic")),
						h.BindText(func(_ *rx.Track) string {
							panic("mid-subtree tw.Class boom")
						}),
					)
				},
			),
			h.T("outer-after"),
		)
	})

	a := app.New(mux)
	res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/", nil))
	if err != nil {
		t.Fatalf("RenderToString failed: %v", err)
	}
	if !childDisposed {
		t.Fatalf("expected ErrorBoundary child rx.Owner to be disposed on mid-subtree panic")
	}
	if seenErr == nil || !strings.Contains(seenErr.Error(), "mid-subtree tw.Class boom") {
		t.Fatalf("unexpected fallback error: %v", seenErr)
	}
	if strings.Contains(res.HTML, "partial-wrapper") || strings.Contains(res.HTML, "partial-child-before-panic") {
		t.Fatalf("expected partial subtree DOM to be discarded, got: %s", res.HTML)
	}
	if !strings.Contains(res.HTML, "outer-before") || !strings.Contains(res.HTML, "clean-fallback") || !strings.Contains(res.HTML, "outer-after") {
		t.Fatalf("expected outer siblings and clean fallback in HTML, got: %s", res.HTML)
	}
}
