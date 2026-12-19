//go:build !js || !wasm

package app_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func ExampleNew() {
	mux := router.New()
	mux.Handle("/hello/{name}", func(_ context.Context, rc *router.Context) h.Node {
		name := rc.PeekPathValue("name")
		return h.Main(
			head.Title("Hello "+name),
			h.H1(h.T("Hello, "+name+"!")),
		)
	})

	a := app.New(mux)
	req := httptest.NewRequest(http.MethodGet, "/hello/Gopher", nil)
	res, err := a.RenderToString(context.Background(), req)
	if err != nil {
		panic(err)
	}

	fmt.Println(res.Status)
	fmt.Println(strings.Contains(res.HTML, "<h1>Hello, Gopher!</h1>"))
	fmt.Println(strings.Contains(res.HTML, "<title data-fw-head>Hello Gopher</title>"))
	// Output:
	// 200
	// true
	// true
}

func ExampleRenderNodeSSR() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	sink := css.NewSink()
	hc := head.NewCollector()
	titleStyle := css.Style(css.FontBold())

	html := app.RenderNodeSSR(ctx, h.Article(
		head.Title("Docs"),
		h.H1(titleStyle, h.T("Guide")),
	), sink, hc, nil)

	fmt.Println(hc.ResolvedTitle())
	fmt.Println(strings.Contains(html, "Guide"))
	fmt.Println(strings.Contains(sink.Render(), "font-weight:700"))
	// Output:
	// Docs
	// true
	// true
}

func ExampleGo() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	done := make(chan string, 1)
	app.Go(ctx, func(_ context.Context) {
		done <- "completed"
	})

	fmt.Println(<-done)
	// Output:
	// completed
}
