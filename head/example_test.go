//go:build !js || !wasm

package head_test

import (
	"context"
	"fmt"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func ExampleTitle() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	hc := head.NewCollector()
	_ = app.RenderNodeSSR(ctx, h.Div(
		head.Title("Pricing"),
		head.Meta("description", "Simple plans"),
	), nil, hc, nil)

	fmt.Println(hc.ResolvedTitle())
	fmt.Println(hc.Snapshot().Meta["description"])
	// Output:
	// Pricing
	// Simple plans
}

func ExampleTitleTemplate() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	hc := head.NewCollector()
	_ = app.RenderNodeSSR(ctx, h.Div(
		head.TitleTemplate("%s | GoWebFrameWerks"),
		h.Main(
			head.Title("Docs"),
		),
	), nil, hc, nil)

	fmt.Println(hc.ResolvedTitle())
	// Output:
	// Docs | GoWebFrameWerks
}
